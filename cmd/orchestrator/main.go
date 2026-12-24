// Command orchestrator is the only process allowed to provision Docker
// containers for hosted nodes. It polls node_operations (written only by
// cmd/apiserver, never called directly - see internal/store's doc
// comment on that table) and, for each pending job, fetches whatever
// secrets it needs transiently from apiserver's internal endpoints,
// renders a per-node docker-compose.yml + env files under --compose-dir,
// and runs `docker compose`. Runs as a user in the "docker" group, not
// root - see the design discussion this arrangement grew out of for why
// that's still root-equivalent host access, and why it's confined to this
// one process rather than also being apiserver's problem.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/common/version"

	"github.com/ashokhin/am4bot/internal/store"
)

const appName = "orchestrator"

// defaultVPNImage is --vpn-image's default: gluetun's v3 tag follows the
// latest v3.x release, unlike "latest", which tracks its development
// branch.
const defaultVPNImage = "qmcgaw/gluetun:v3"

// defaultAmbotMemoryLimit is --ambot-memory-limit's default, about three
// times what a node was seen to use at its peak.
const defaultAmbotMemoryLimit = "2g"

// releaseTimeout bounds the database update that hands interrupted
// operations back to the queue during shutdown, when the process's own
// context is already cancelled.
const releaseTimeout = 10 * time.Second

var (
	databaseURL = kingpin.Flag("database-url", "Postgres connection string.").
			Envar("DATABASE_URL").Required().String()
	apiBaseURL = kingpin.Flag("api-base-url", "Base URL of apiserver's internal endpoints (e.g. http://apiserver:8080).").
			Envar("API_BASE_URL").Required().String()
	orchestratorToken = kingpin.Flag("orchestrator-token", "Shared secret authenticating this process to apiserver's internal endpoints -- must match apiserver's --orchestrator-token.").
				Envar("ORCHESTRATOR_TOKEN").Required().String()
	composeDir = kingpin.Flag("compose-dir", "Directory to render each node's docker-compose.yml and env files under (one subdirectory per node).").
			Envar("COMPOSE_DIR").Required().String()
	ambotImage = kingpin.Flag("ambot-image", "Docker image to run for each node's ambot container.").
			Envar("AMBOT_IMAGE").Default("ashokhin/am4bot:latest").String()
	ambotPullPolicy = kingpin.Flag("ambot-pull-policy", "docker compose pull_policy for the ambot/vpn services -- \"always\" in production; use \"missing\" or \"never\" when --ambot-image is a local-only image (e.g. during development).").
			Envar("AMBOT_PULL_POLICY").Default("always").Enum("always", "missing", "never", "build")
	ambotMemoryLimit = kingpin.Flag("ambot-memory-limit", "Memory each node's ambot container may use, in docker compose's format (e.g. 1536m). If Chrome grows past it, the kernel ends Chrome in that container and the run fails, instead of the whole host running out of memory. Empty means no limit.").
				Envar("AMBOT_MEMORY_LIMIT").Default(defaultAmbotMemoryLimit).String()
	ambotConfigAPIURL = kingpin.Flag("ambot-config-api-url", "URL ambot containers use to reach apiserver's internal config endpoint -- may differ from --api-base-url if the container reaches apiserver over a different network path than this process does.").
				Envar("AMBOT_CONFIG_API_URL").Required().String()
	pollInterval = kingpin.Flag("poll-interval", "How long to wait between queue polls when there was nothing to do.").
			Default("10s").Duration()
	batchSize = kingpin.Flag("batch-size", "Maximum number of operations to claim per poll.").
			Default("5").Int()
	vpnImage = kingpin.Flag("vpn-image", "Docker image to run for each node's VPN (gluetun) container, when the node's owner has a VPN region. Pinned to a major version tag by default so a breaking upstream release can't reach running nodes unannounced.").
			Envar("VPN_IMAGE").Default(defaultVPNImage).String()
	operationTimeout = kingpin.Flag("operation-timeout", "Upper bound on how long one queued operation (a docker compose run, image pull included) may take before it is aborted and recorded as failed. Operations left running for twice this long, e.g. by an orchestrator process that crashed, are put back in the queue.").
				Envar("OPERATION_TIMEOUT").Default("10m").Duration()
	healthyTimeout = kingpin.Flag("healthy-timeout", "How long an update of all nodes waits for a node to become healthy before it stops there and leaves the remaining nodes as they are. Has to fit into --operation-timeout together with pulling the image.").
			Envar("HEALTHY_TIMEOUT").Default("3m").Duration()
	prometheusSDFile = kingpin.Flag("prometheus-sd-file", "Path to regenerate a Prometheus file_sd_config targets file at after every processed operation, labelling each node's scrape target with its owning user_uuid (see apiserver's /api/metrics endpoint). Unset disables this.").
				Envar("PROMETHEUS_SD_FILE").String()
	aliveFile = kingpin.Flag("alive-file", "File touched every 15 seconds while the process works and reaches the database, for a container health check that looks at its age. Empty means none.").
			Envar("ALIVE_FILE").Default("/tmp/orchestrator-alive").String()
)

func main() {
	kingpin.Version(version.Print(appName))
	kingpin.Parse()

	if *operationTimeout <= 0 {
		kingpin.Fatalf("--operation-timeout must be positive, got %s", *operationTimeout)
	}

	if *healthyTimeout <= 0 || *healthyTimeout >= *operationTimeout {
		kingpin.Fatalf("--healthy-timeout must be positive and shorter than --operation-timeout, got %s", *healthyTimeout)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	if err := run(); err != nil {
		slog.Error("fatal error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, *databaseURL)
	if err != nil {
		return err
	}
	defer st.Close()

	r := &reconciler{
		store:             st,
		apiBaseURL:        *apiBaseURL,
		orchestratorToken: *orchestratorToken,
		composeDir:        *composeDir,
		ambotImage:        *ambotImage,
		ambotMemoryLimit:  *ambotMemoryLimit,
		ambotConfigAPIURL: *ambotConfigAPIURL,
		ambotPullPolicy:   *ambotPullPolicy,
		vpnImage:          *vpnImage,
		operationTimeout:  *operationTimeout,
		healthyTimeout:    *healthyTimeout,
		httpClient:        defaultHTTPClient(),
		prometheusSDFile:  *prometheusSDFile,
		heartbeat: &heartbeat{
			record:     func(ctx context.Context) error { return st.RecordOrchestratorHeartbeat(ctx, version.Version) },
			file:       *aliveFile,
			stuckAfter: max(*operationTimeout, *pollInterval) + stuckGrace,
		},
	}

	slog.Info(appName+" starting", "version", version.Version, "poll_interval", *pollInterval, "batch_size", *batchSize, "operation_timeout", *operationTimeout)

	go r.heartbeat.run(ctx)

	for {
		select {
		case <-ctx.Done():
			slog.Info("shutdown signal received, stopping")

			return nil
		default:
		}

		n := r.pollOnce(ctx, *batchSize)

		if n == 0 {
			select {
			case <-ctx.Done():
				slog.Info("shutdown signal received, stopping")

				return nil
			case <-time.After(*pollInterval):
			}
		}
	}
}

// pollOnce requeues operations orphaned by a dead orchestrator process,
// then claims and processes one batch of pending operations, returning
// how many it claimed (0 tells run() it's fine to sleep before polling
// again). If ctx is cancelled partway through the batch, the operations
// not started yet go back to the queue instead of being failed.
func (r *reconciler) pollOnce(ctx context.Context, limit int) int {
	r.heartbeat.progress()

	requeued, abandoned, err := r.store.RequeueStaleOperations(ctx, r.staleOperationAge())
	if err != nil {
		slog.Error("requeueing stale operations", "error", err)
	}

	if requeued > 0 {
		slog.Warn("requeued operations left running by a previous orchestrator process", "count", requeued)
	}

	if abandoned > 0 {
		slog.Error("gave up on operations that kept stopping their orchestrator process", "count", abandoned, "max_attempts", store.MaxOperationAttempts)
	}

	ops, err := r.store.ClaimPendingOperations(ctx, limit)
	if err != nil {
		slog.Error("claiming pending operations", "error", err)

		return 0
	}

	for i, op := range ops {
		if ctx.Err() != nil {
			r.releaseOperations(ctx, ops[i:])

			break
		}

		r.processOperation(ctx, op)
		r.heartbeat.progress()
	}

	return len(ops)
}

// staleOperationAge is how long an operation may stay running before
// pollOnce assumes its orchestrator process died and requeues it. Twice
// operationTimeout, so a live process always gets to finish or abort an
// operation first.
func (r *reconciler) staleOperationAge() time.Duration {
	return 2 * r.operationTimeout
}

// releaseOperations hands ops back to the queue. ctx may already be
// cancelled (this runs during shutdown), so the update gets its own short
// deadline instead of inheriting ctx's cancellation.
func (r *reconciler) releaseOperations(ctx context.Context, ops []store.NodeOperation) {
	ids := make([]int64, len(ops))
	for i, op := range ops {
		ids[i] = op.ID
	}

	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()

	if err := r.store.ReleaseOperations(releaseCtx, ids); err != nil {
		slog.Error("releasing interrupted operations back to the queue", "op_ids", ids, "error", err)

		return
	}

	slog.Info("released interrupted operations back to the queue", "op_ids", ids)
}

// processOperation runs one claimed operation to completion and records
// its outcome. A panic inside an op_type handler is recovered by
// runOperation and recorded as that operation's failure, so one bad
// operation can't take down the poll loop for every other node.
func (r *reconciler) processOperation(ctx context.Context, op store.NodeOperation) {
	// NodeID is a *int64 (NULL once a node row is deleted); slog would
	// print the pointer's address, so log the id itself, or nothing.
	attrs := []any{"op_id", op.ID, "op_type", op.OpType}
	if op.NodeID != nil {
		attrs = append(attrs, "node_id", *op.NodeID)
	}

	slog.Info("processing operation", attrs...)

	runErr := r.runOperation(ctx, op)

	if runErr != nil && ctx.Err() != nil {
		// Shutdown interrupted it: it didn't fail, so let the next
		// process retry it instead of recording a failure.
		slog.Warn("operation interrupted by shutdown", "op_id", op.ID, "op_type", op.OpType, "error", runErr)
		r.releaseOperations(ctx, []store.NodeOperation{op})

		return
	}

	var errMsg *string
	if runErr != nil {
		msg := runErr.Error()
		errMsg = &msg

		slog.Error("operation failed", "op_id", op.ID, "op_type", op.OpType, "error", runErr)
	} else {
		slog.Info("operation succeeded", "op_id", op.ID, "op_type", op.OpType)
	}

	// Detached from ctx: an operation that succeeded just as a shutdown
	// signal arrived must still be recorded as succeeded.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()

	if err := r.recordOutcome(finishCtx, op, runErr == nil, errMsg); err != nil {
		slog.Error("recording operation outcome", "op_id", op.ID, "error", err)
	}

	// Placement (target host, prometheus_port) only ever changes as a
	// side effect of reconcileNode's EnsureNodeProvisioned call, and a
	// delete removes a node from the scrape list entirely - regenerate
	// after every operation rather than trying to track which ones
	// actually changed placement.
	r.writePrometheusSDFile(ctx)
}

// recordOutcome stores op's result. A successful step of an update of all
// nodes also queues the next one; a failed one ends the update there.
func (r *reconciler) recordOutcome(ctx context.Context, op store.NodeOperation, succeeded bool, errMsg *string) error {
	if op.OpType != store.OpUpdate || !succeeded {
		return r.store.FinishOperation(ctx, op.ID, succeeded, errMsg)
	}

	var step store.UpdateOperationPayload
	if err := json.Unmarshal(op.Payload, &step); err != nil {
		return fmt.Errorf("parsing update step: %w", err)
	}

	return r.store.FinishUpdateStep(ctx, op.ID, step)
}

// runOperation dispatches op to its op_type handler under
// operationTimeout, so a hung docker daemon fails one operation instead
// of stalling the whole queue. A panic in the handler is returned as an
// error; the stack goes to the log only, never into the stored
// error_message.
func (r *reconciler) runOperation(ctx context.Context, op store.NodeOperation) (err error) {
	opCtx, cancel := context.WithTimeout(ctx, r.operationTimeout)
	defer cancel()

	defer func() {
		if p := recover(); p != nil {
			slog.Error("operation handler panicked", "op_id", op.ID, "op_type", op.OpType, "panic", p, "stack", string(debug.Stack()))
			err = errors.New("internal error: operation handler panicked")
		}
	}()

	switch op.OpType {
	case store.OpReconcile:
		return r.reconcileNode(opCtx, op)
	case store.OpDelete:
		return r.deleteNode(opCtx, op)
	case store.OpUpdate:
		return r.updateNode(opCtx, op)
	case store.OpRun:
		return r.startRun(opCtx, op)
	default:
		return fmt.Errorf("unknown op_type %q", op.OpType)
	}
}
