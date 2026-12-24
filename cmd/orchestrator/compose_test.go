package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/ashokhin/am4bot/internal/api"
)

func renderCompose(t *testing.T, bundle *api.ProvisionResponse) composeFile {
	t.Helper()

	return renderComposeWithImages(t, bundle, nil)
}

func renderComposeWithImages(t *testing.T, bundle *api.ProvisionResponse, images map[string]string) composeFile {
	t.Helper()

	dir := t.TempDir()
	r := &reconciler{ambotImage: "example/ambot:latest", vpnImage: "example/gluetun:v3", ambotPullPolicy: "always", ambotMemoryLimit: "2g", ambotConfigAPIURL: "http://host.docker.internal:8081"}

	if err := r.writeComposeFiles(dir, bundle, images); err != nil {
		t.Fatalf("writeComposeFiles: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}

	var c composeFile
	if err := yaml.Unmarshal(data, &c); err != nil {
		t.Fatalf("rendered compose isn't valid YAML: %v", err)
	}

	return c
}

// After a failed update a node keeps to local images, which must not be pulled.
// The VPN may be gone since they were remembered.
func TestComposeWithPreviousImages(t *testing.T) {
	c := renderComposeWithImages(t, &api.ProvisionResponse{
		NodeID: 1, ContainerName: "ambot-node-1", PrometheusPort: 9201, Timezone: "UTC",
	}, map[string]string{"ambot": "previous/ambot:node-1", "vpn": "previous/vpn:node-1"})

	if len(c.Services) != 1 || c.Services["ambot"].Image != "previous/ambot:node-1" || c.Services["ambot"].PullPolicy != "never" {
		t.Errorf("services = %+v, want only ambot with its previous image", c.Services)
	}
}

// A node with a VPN region: ambot joins the vpn service's network. That has
// to reference a service that actually exists, and Docker forbids
// extra_hosts on a container using another's network.
func TestComposeVPNNodeIsValid(t *testing.T) {
	c := renderCompose(t, &api.ProvisionResponse{
		NodeID: 1, ContainerName: "ambot-node-1", VPNContainerName: "vpn-node-1", PrometheusPort: 9201, Timezone: "UTC",
		VPN: &api.VPNEnv{Provider: "custom", OVPNConfig: "client", Username: "u", Password: "p"},
	})

	ambot, ok := c.Services["ambot"]
	if !ok {
		t.Fatal("no ambot service")
	}

	target, found := strings.CutPrefix(ambot.NetworkMode, "service:")
	if !found {
		t.Fatalf("ambot network_mode = %q, want service:<vpn service>", ambot.NetworkMode)
	}

	vpn, ok := c.Services[target]
	if !ok {
		t.Fatalf("ambot network_mode references service %q, which is not defined (services: %v)", target, c.Services)
	}

	if len(ambot.ExtraHosts) != 0 {
		t.Fatalf("ambot must not set extra_hosts with network_mode service:, got %v", ambot.ExtraHosts)
	}

	if len(vpn.ExtraHosts) == 0 {
		t.Fatal("the vpn service should carry the host.docker.internal mapping ambot relies on")
	}

	if len(ambot.Ports) != 0 {
		t.Fatalf("ambot must not publish ports when it shares the vpn network, got %v", ambot.Ports)
	}

	if vpn.Image != "example/gluetun:v3" {
		t.Fatalf("vpn image = %q, want the configured example/gluetun:v3", vpn.Image)
	}

	if vpn.ContainerName != "vpn-node-1" {
		t.Fatalf("vpn container_name = %q, want vpn-node-1", vpn.ContainerName)
	}
}

func TestComposeNoVPNNode(t *testing.T) {
	c := renderCompose(t, &api.ProvisionResponse{NodeID: 2, ContainerName: "ambot-node-2", PrometheusPort: 9200, Timezone: "UTC"})

	if _, ok := c.Services[vpnServiceName]; ok {
		t.Fatal("no vpn service expected without a VPN region")
	}

	ambot := c.Services["ambot"]
	if ambot.NetworkMode != "" || len(ambot.Ports) != 1 || len(ambot.ExtraHosts) == 0 {
		t.Fatalf("unexpected ambot service without VPN: %+v", ambot)
	}
}

// The profile must be in a named volume: it has to survive a re-created
// container, and start out owned by the image's user.
func TestComposeKeepsTheChromeProfileInANamedVolume(t *testing.T) {
	c := renderCompose(t, &api.ProvisionResponse{NodeID: 2, ContainerName: "ambot-node-2", PrometheusPort: 9200, Timezone: "UTC"})

	if got, want := c.Services["ambot"].Volumes, "chrome-profile:/home/ambot/.cache"; len(got) != 1 || got[0] != want {
		t.Errorf("ambot volumes = %v, want [%s]", got, want)
	}

	if _, ok := c.Volumes["chrome-profile"]; !ok {
		t.Errorf("top-level volumes = %v, want chrome-profile declared", c.Volumes)
	}
}

// Every container of a node rotates its log, and ambot, which runs a browser
// on somebody else's pages, gets no privileges and a share of the host only.
func TestComposeLimitsContainers(t *testing.T) {
	c := renderCompose(t, &api.ProvisionResponse{
		NodeID: 1, ContainerName: "ambot-node-1", VPNContainerName: "vpn-node-1", PrometheusPort: 9201, Timezone: "UTC",
		VPN: &api.VPNEnv{Provider: "custom", OVPNConfig: "client", Username: "u", Password: "p"},
	})

	for name, service := range c.Services {
		if service.Logging == nil || service.Logging.Driver != "json-file" || service.Logging.Options["max-size"] == "" || service.Logging.Options["max-file"] == "" {
			t.Errorf("%s logging = %+v, want rotated json-file logs", name, service.Logging)
		}
	}

	ambot := c.Services["ambot"]
	if !slices.Equal(ambot.CapDrop, []string{"ALL"}) || !slices.Contains(ambot.SecurityOpt, "no-new-privileges:true") {
		t.Errorf("ambot cap_drop = %v, security_opt = %v; want no privileges", ambot.CapDrop, ambot.SecurityOpt)
	}

	if ambot.MemLimit != "2g" || ambot.PidsLimit <= 0 {
		t.Errorf("ambot mem_limit = %q, pids_limit = %d; want the configured 2g and a limit", ambot.MemLimit, ambot.PidsLimit)
	}
}
