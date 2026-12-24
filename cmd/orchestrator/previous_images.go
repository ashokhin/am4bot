package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ashokhin/am4bot/internal/api"
)

// previousImagesFile is the file in a node's directory that previousImages
// are kept in, so that they outlive this process.
const previousImagesFile = "previous-images.json"

// previousImages are the images a node's containers were healthy with before
// an update.
type previousImages struct {
	// IDs holds the image of each compose service.
	IDs map[string]string `json:"ids"`
	// InUse is true once the update has failed: the node keeps to these
	// images until an update succeeds, whatever else about it changes.
	InUse bool `json:"in_use"`
}

// previousImageTag names the image kept for a node's service. The tag stops a
// clean-up of unused images from removing it.
func previousImageTag(nodeID int64, service string) string {
	return "am4bot-previous/" + service + ":node-" + strconv.FormatInt(nodeID, 10)
}

// tags returns the tag of every image, by compose service.
func (p *previousImages) tags(nodeID int64) map[string]string {
	tags := make(map[string]string, len(p.IDs))
	for service := range p.IDs {
		tags[service] = previousImageTag(nodeID, service)
	}

	return tags
}

// containerNames returns the names of a node's containers, by compose service.
func containerNames(bundle *api.ProvisionResponse) map[string]string {
	names := map[string]string{ambotServiceName: bundle.ContainerName}
	if bundle.VPN != nil {
		names[vpnServiceName] = bundle.VPNContainerName
	}

	return names
}

// healthyImages returns the image ids of a node's containers, by compose
// service, or false unless all of them are running and healthy.
func healthyImages(ctx context.Context, bundle *api.ProvisionResponse) (map[string]string, bool) {
	ids := make(map[string]string)

	for service, container := range containerNames(bundle) {
		out, err := dockerOutput(ctx, "container", "inspect", "--format",
			"{{.Image}} {{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}", container)
		if err != nil {
			return nil, false
		}

		id, state, _ := strings.Cut(out, " ")
		if state != "healthy" && state != "running" {
			return nil, false
		}

		ids[service] = id
	}

	return ids, true
}

// rememberImages keeps the images the node is healthy with now, for going back
// to them. If it isn't healthy, those of an earlier interrupted or failed
// update stay, if there are any. It returns nil when there is nothing to go
// back to.
func (r *reconciler) rememberImages(ctx context.Context, bundle *api.ProvisionResponse) (*previousImages, error) {
	previous, err := r.loadPreviousImages(bundle.NodeID)
	if err != nil {
		return nil, err
	}

	ids, ok := healthyImages(ctx, bundle)
	if !ok {
		return previous, nil
	}

	for service, id := range ids {
		if _, err := dockerOutput(ctx, "tag", id, previousImageTag(bundle.NodeID, service)); err != nil {
			return nil, err
		}
	}

	inUse := previous != nil && previous.InUse
	previous = &previousImages{IDs: ids, InUse: inUse}

	return previous, r.savePreviousImages(bundle.NodeID, previous)
}

// imagesInUse returns the image tags a node has to keep to since an update of
// it failed, by compose service, or nil. An image somebody has removed can't
// be kept to, so then the node goes on to the current ones.
func (r *reconciler) imagesInUse(ctx context.Context, nodeID int64) (map[string]string, error) {
	previous, err := r.loadPreviousImages(nodeID)
	if err != nil || previous == nil || !previous.InUse {
		return nil, err
	}

	tags := previous.tags(nodeID)

	for _, tag := range tags {
		_, err := dockerOutput(ctx, "image", "inspect", "--format", "{{.Id}}", tag)
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "no such image") {
			slog.Warn("previous image of a node is gone, using the current one", "node_id", nodeID, "image", tag)

			return nil, nil
		}

		if err != nil {
			return nil, err
		}
	}

	return tags, nil
}

// forgetImages lets go of what rememberImages kept.
func (r *reconciler) forgetImages(ctx context.Context, nodeID int64) {
	previous, err := r.loadPreviousImages(nodeID)
	if err != nil {
		slog.Warn("reading a node's previous images", "node_id", nodeID, "error", err)
	}

	if previous == nil {
		return
	}

	if err := os.Remove(r.previousImagesPath(nodeID)); err != nil {
		slog.Warn("forgetting a node's previous images", "node_id", nodeID, "error", err)

		return
	}

	for _, tag := range previous.tags(nodeID) {
		// By force, because other nodes may still run the image: it loses
		// this name then, and nothing else.
		if _, err := dockerOutput(ctx, "image", "rm", "--force", tag); err != nil {
			slog.Warn("removing a node's previous image", "node_id", nodeID, "error", err)
		}
	}
}

// goBack puts a node whose update failed back on its previous images. It
// returns whether they had to be put back: a new image that could not even be
// pulled leaves the old containers running.
func (r *reconciler) goBack(ctx context.Context, bundle *api.ProvisionResponse, previous *previousImages) (bool, error) {
	if ids, ok := healthyImages(ctx, bundle); ok && maps.Equal(ids, previous.IDs) {
		if !previous.InUse {
			r.forgetImages(ctx, bundle.NodeID)
		}

		return false, nil
	}

	previous.InUse = true
	if err := r.savePreviousImages(bundle.NodeID, previous); err != nil {
		return true, err
	}

	return true, r.applyBundle(ctx, bundle, previous.tags(bundle.NodeID), r.waitArgs()...)
}

// previousImagesPath returns where a node's previousImages are kept.
func (r *reconciler) previousImagesPath(nodeID int64) string {
	return filepath.Join(r.nodeDir(nodeID), previousImagesFile)
}

// loadPreviousImages reads a node's previousImages, nil if there are none.
func (r *reconciler) loadPreviousImages(nodeID int64) (*previousImages, error) {
	data, err := os.ReadFile(r.previousImagesPath(nodeID))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading previous images: %w", err)
	}

	var p previousImages
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("decoding previous images: %w", err)
	}

	return &p, nil
}

// savePreviousImages writes a node's previousImages.
func (r *reconciler) savePreviousImages(nodeID int64, p *previousImages) error {
	data, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encoding previous images: %w", err)
	}

	if err := os.MkdirAll(r.nodeDir(nodeID), 0o700); err != nil {
		return fmt.Errorf("creating node directory: %w", err)
	}

	if err := os.WriteFile(r.previousImagesPath(nodeID), data, 0o600); err != nil {
		return fmt.Errorf("writing previous images: %w", err)
	}

	return nil
}

// dockerOutput runs docker and returns what it printed. Only for commands that
// have nothing to do with secrets: a failure's text goes into the error.
func dockerOutput(ctx context.Context, args ...string) (string, error) {
	var stderr strings.Builder

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}

	return strings.TrimSpace(string(out)), nil
}
