//go:build chain

package main

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ashokhin/am4bot/internal/api"
	"github.com/ashokhin/am4bot/internal/auth"
	"github.com/ashokhin/am4bot/internal/secrets"
	"github.com/ashokhin/am4bot/internal/store"
	"github.com/ashokhin/am4bot/internal/store/storetest"
)

const (
	// chainImageEnvVar names the ambot image to test, built beforehand.
	chainImageEnvVar = "AM4BOT_TEST_IMAGE"
	// chainImage is what the test's nodes run; its tag moves like "latest".
	chainImage = "am4bot-chain-test:current"
	// chainFirstNodeID keeps the test's containers and compose projects apart
	// from those of a real deployment on the same machine.
	chainFirstNodeID = 900001
)

// chain is a control plane whose nodes are real containers.
type chain struct {
	t  *testing.T
	st *store.Store
	r  *reconciler
	n  *store.Node
}

// docker runs a docker command that has to work.
func (c *chain) docker(args ...string) string {
	c.t.Helper()

	out, err := dockerOutput(context.Background(), args...)
	if err != nil {
		c.t.Fatal(err)
	}

	return out
}

// newChain starts apiserver, reachable from containers, and creates an enabled
// node that plays the fake game page. Nothing runs yet.
func newChain(t *testing.T, image string) *chain {
	t.Helper()

	ctx := context.Background()
	c := &chain{t: t}
	dsn := storetest.FreshDSN(t)

	var err error
	if c.st, err = store.Open(ctx, dsn); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { c.st.Close() })

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec(`SELECT setval('nodes_id_seq', $1, false)`, chainFirstNodeID); err != nil {
		t.Fatal(err)
	}

	enc, err := secrets.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}

	tokens, err := auth.NewTokenManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}

	_, internal, err := api.NewServer(c.st, tokens, enc, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}, api.ServerOptions{
		OrchestratorToken: "chain-test-token", TargetHosts: []string{"localhost"},
		PrometheusPortRangeStart: 19200, PrometheusPortRangeEnd: 19299,
	})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/internal/", internal)
	mux.Handle("/", http.FileServer(http.Dir("../../internal/bot/testdata")))

	// The address containers reach the host at, not open to the network.
	gateway := c.docker("network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}")

	listener, err := net.Listen("tcp", net.JoinHostPort(gateway, "0"))
	if err != nil {
		t.Fatal(err)
	}

	srv := &httptest.Server{Listener: listener, Config: &http.Server{Handler: mux}}
	srv.Start()
	t.Cleanup(srv.Close)

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	fromContainer := "http://host.docker.internal:" + port

	owner, err := c.st.CreateUser(ctx, "owner", "hash", false)
	if err != nil {
		t.Fatal(err)
	}

	password, err := enc.Encrypt("right")
	if err != nil {
		t.Fatal(err)
	}

	c.n, err = c.st.CreateNode(ctx, store.NewNodeParams{
		UserID: owner.ID, Name: "chain", GameURL: fromContainer + "/signin.html", GameUsername: "player@example.com",
		GamePasswordEnc: password, Services: []string{}, CronSchedules: []string{"0 0 1 1 *"},
		TimeoutSeconds: 90, Timezone: "UTC", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	c.docker("tag", image, chainImage)

	c.r = &reconciler{
		store: c.st, apiBaseURL: srv.URL, orchestratorToken: "chain-test-token", composeDir: t.TempDir(),
		ambotImage: chainImage, ambotPullPolicy: "never", ambotMemoryLimit: defaultAmbotMemoryLimit,
		ambotConfigAPIURL: fromContainer, operationTimeout: 3 * time.Minute, healthyTimeout: time.Minute,
		httpClient: defaultHTTPClient(),
	}

	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", "--tail", "40", c.container()).CombinedOutput()
			t.Logf("the node's log:\n%s", out)
		}

		// Whatever is left after a failure; nothing after a success.
		_ = exec.Command("docker", "compose", "-p", projectName(c.n.ID), "down", "--volumes").Run()
		_ = exec.Command("docker", "image", "rm", "--force", chainImage, previousImageTag(c.n.ID, ambotServiceName)).Run()
	})

	return c
}

// container returns the name of the node's container.
func (c *chain) container() string {
	n, err := c.st.GetNodeByID(context.Background(), c.n.ID)
	if err != nil || n.ContainerName == nil {
		return "none"
	}

	return *n.ContainerName
}

// containerImage returns the id of the image the node's container runs.
func (c *chain) containerImage() string {
	return c.docker("container", "inspect", "--format", "{{.Image}}", c.container())
}

// operate queues an operation on the node, carries it out and returns its error.
func (c *chain) operate(opType string, payload []byte) error {
	c.t.Helper()

	op, err := c.st.EnqueueOperation(context.Background(), c.n.ID, opType, payload)
	if err != nil {
		c.t.Fatal(err)
	}

	opErr := c.r.runOperation(context.Background(), *op)

	// off the queue, or the next poll does it again
	if err := c.r.recordOutcome(context.Background(), *op, true, nil); err != nil {
		c.t.Fatal(err)
	}

	return opErr
}

// update runs an update of all nodes and returns how it ended.
func (c *chain) update() *store.UpdateStatus {
	c.t.Helper()

	if _, err := c.st.StartUpdate(context.Background()); err != nil {
		c.t.Fatal(err)
	}

	for c.r.pollOnce(context.Background(), 1) > 0 {
	}

	status, err := c.st.LatestUpdate(context.Background())
	if err != nil {
		c.t.Fatal(err)
	}

	return status
}

// waitForRuns waits until the node has reported count runs, newest first.
func (c *chain) waitForRuns(count int) []store.NodeRun {
	c.t.Helper()

	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
		runs, err := c.st.ListNodeRuns(context.Background(), c.n.ID, 0, 10)
		if err != nil {
			c.t.Fatal(err)
		}

		if len(runs) >= count {
			return runs
		}
	}

	c.t.Fatalf("the node hasn't reported %d runs", count)

	return nil
}

// rebuild moves the test's image tag to a new image based on the tested one.
func (c *chain) rebuild(image, instruction string) string {
	c.t.Helper()

	cmd := exec.Command("docker", "build", "-q", "-t", chainImage, "-")
	cmd.Stdin = strings.NewReader("FROM " + image + "\n" + instruction + "\n")

	if out, err := cmd.CombinedOutput(); err != nil {
		c.t.Fatalf("building an image: %v: %s", err, out)
	}

	return c.docker("image", "inspect", "--format", "{{.Id}}", chainImage)
}

// TestChain takes one node through its life, with everything but the game
// being real: containers, the bot, its reports and updates.
func TestChain(t *testing.T) {
	image := os.Getenv(chainImageEnvVar)
	if image == "" {
		t.Skip(chainImageEnvVar + " not set")
	}

	c := newChain(t, image)

	if err := c.operate(store.OpReconcile, nil); err != nil {
		t.Fatalf("starting the node: %v", err)
	}

	if run := c.waitForRuns(1)[0]; len(run.Failures) != 0 || len(run.NotRun) != 0 {
		t.Fatalf("the first run = %+v, want a success", run)
	}

	if err := c.operate(store.OpRun, nil); err != nil {
		t.Fatalf("asking for a run: %v", err)
	}

	if run := c.waitForRuns(2)[0]; len(run.Failures) != 0 {
		t.Errorf("the requested run = %+v, want a success", run)
	}

	original := c.containerImage()

	c.r.ambotImage = "127.0.0.1:1/no/registry:here"
	c.r.ambotPullPolicy = "always"

	if status := c.update(); status.Status != store.StatusFailed || !strings.Contains(*status.Error, "still runs its previous image") ||
		c.containerImage() != original {
		t.Errorf("update to an image that can't be pulled = %+v, want the node left alone", status)
	}

	c.r.ambotImage = chainImage
	c.r.ambotPullPolicy = "never"

	broken := c.rebuild(image, "HEALTHCHECK --interval=1s --timeout=1s --retries=2 CMD false")

	status := c.update()
	if status.Status != store.StatusFailed || status.Error == nil || !strings.Contains(*status.Error, "back on its previous image") {
		t.Fatalf("update to a broken image = %+v, want a failure that names the way back", status)
	}

	t.Logf("the admin sees: %s", *status.Error)

	if got := c.containerImage(); got != original {
		t.Errorf("after it the node runs %s, want %s (the broken one is %s)", got, original, broken)
	}

	// Any other change to the node must not bring the broken image back.
	if err := c.operate(store.OpReconcile, nil); err != nil {
		t.Fatalf("reconciling after a failed update: %v", err)
	}

	if got := c.containerImage(); got != original {
		t.Errorf("after a reconcile the node runs %s, want still %s", got, original)
	}

	if status := c.update(); status.Status != store.StatusFailed || c.containerImage() != original {
		t.Errorf("the second try = %+v, want the same as the first", status)
	}

	fixed := c.rebuild(image, "LABEL fixed=true")

	if status := c.update(); status.Status != store.StatusSucceeded {
		t.Fatalf("update to a working image = %+v, want a success", status)
	}

	if got := c.containerImage(); got != fixed {
		t.Errorf("after it the node runs %s, want %s", got, fixed)
	}

	if out := c.docker("image", "ls", "-q", previousImageTag(c.n.ID, ambotServiceName)); out != "" {
		t.Error("the previous image is still kept after a successful update")
	}

	if err := c.operate(store.OpReconcile, nil); err != nil || c.containerImage() != fixed {
		t.Errorf("a reconcile after it: %v, want the node on the same image", err)
	}

	container := c.container()

	if err := c.operate(store.OpDelete, []byte(`{"container_name":"`+container+`"}`)); err != nil {
		t.Fatalf("deleting the node: %v", err)
	}

	if out := c.docker("container", "ls", "-aq", "--filter", "name="+container); out != "" {
		t.Error("the deleted node's container is still there")
	}
}
