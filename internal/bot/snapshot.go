package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/ashokhin/am4bot/internal/runreport"
)

const (
	// maxFailureSnapshots is how many snapshots are kept, the newest ones.
	maxFailureSnapshots = 10
	// maxCapturedPages is how many pages wait in memory to be saved.
	maxCapturedPages = 3
	// snapshotTimeout bounds taking one, so that a page that doesn't answer
	// can't use up the time the remaining services need.
	snapshotTimeout = 10 * time.Second
	// snapshotTimeFormat makes the names of snapshots sort by age.
	snapshotTimeFormat = "20060102T150405.000Z"
	// screenshotQuality keeps small text readable in a reported screenshot.
	screenshotQuality = 75
)

// snapshotHTML returns the page as it is now, not as it was loaded, without
// the value of password fields.
const snapshotHTML = `(() => {
	const page = document.documentElement.cloneNode(true);
	page.querySelectorAll('input[type=password]').forEach((input) => input.removeAttribute('value'));
	return '<!DOCTYPE html>\n' + page.outerHTML;
})()`

// failureSnapshots saves what the browser showed when a service failed, for
// finding out why. The files stay on the machine the bot runs on: they show
// the player's account. Only the screenshot also goes to the control plane, if
// there is one, for the node's owner and the admin.
type failureSnapshots struct {
	// dir holds one directory per failure.
	dir string
	// browserCtx is the context of the browser, not of the run, so that a
	// run which timed out can be looked at too.
	browserCtx context.Context
	// pages are the latest ones captured by a failed step. A service closes
	// its pop-up on the way out, so by the time its failure is known the page
	// says nothing about it any more. Not every one of them made its service
	// fail.
	pages []capturedPage
}

// capturedPage is a page as it was when a step failed with err.
type capturedPage struct {
	err        error
	time       time.Time
	url        string
	html       string
	screenshot []byte
	// captureErr says what is missing from the page, if anything.
	captureErr error
}

// failureSnapshotsDir is next to the Chrome profile, on the volume that
// outlives the container.
func failureSnapshotsDir() string {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		cacheDir = os.TempDir()
	}

	return filepath.Join(cacheDir, "am4bot", "failures")
}

// capture reads the current page, noting that err led to it.
func (s *failureSnapshots) capture(err error) capturedPage {
	ctx, cancel := context.WithTimeout(s.browserCtx, snapshotTimeout)
	defer cancel()

	page := capturedPage{err: err, time: time.Now()}

	var urlErr, htmlErr, screenshotErr error
	page.url, urlErr = chromedp.Run(ctx, chromedp.Location())
	page.html, htmlErr = chromedp.Run(ctx, chromedp.Evaluate[string](snapshotHTML))
	page.screenshot, screenshotErr = chromedp.Run(ctx, chromedp.CaptureScreenshot())
	page.captureErr = errors.Join(urlErr, htmlErr, screenshotErr)

	return page
}

// stepFailed captures the page a step has just failed on with err.
func (s *failureSnapshots) stepFailed(err error) {
	// The browser is gone, e.g. because the bot is shutting down.
	if s.browserCtx.Err() != nil {
		return
	}

	s.pages = append(s.pages, s.capture(err))
	if len(s.pages) > maxCapturedPages {
		s.pages = s.pages[1:]
	}
}

// serviceFailed saves the page the service failed on with err. A snapshot
// that can't be saved is only logged: it must not get in the way of the
// services that follow. It returns the page's screenshot, a PNG, or nil if
// there is none.
func (s *failureSnapshots) serviceFailed(service string, err error) []byte {
	if s.browserCtx.Err() != nil {
		return nil
	}

	// The failed step's own page, or the current one if it wasn't a step
	// that failed.
	i := slices.IndexFunc(s.pages, func(page capturedPage) bool { return errors.Is(err, page.err) })

	var page capturedPage
	if i >= 0 {
		page = s.pages[i]
	} else {
		page = s.capture(err)
	}

	s.pages = nil

	dir, saveErr := s.save(service, err, page)
	if err := errors.Join(page.captureErr, saveErr); err != nil {
		slog.Warn("the snapshot of the failure is incomplete", "service", service, "dir", dir, "error", err)
	} else {
		slog.Info("saved a snapshot of the failure", "service", service, "dir", dir)
	}

	if err := s.prune(); err != nil {
		slog.Warn("can't delete old snapshots of failures", "error", err)
	}

	return page.screenshot
}

// smallScreenshot turns a PNG into a JPEG, several times smaller, that is
// within what a run report may contain.
func smallScreenshot(page []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("decoding the screenshot: %w", err)
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: screenshotQuality}); err != nil {
		return nil, fmt.Errorf("encoding the screenshot: %w", err)
	}

	if out.Len() > runreport.MaxScreenshotBytes {
		return nil, fmt.Errorf("the screenshot is too large: %d bytes", out.Len())
	}

	return out.Bytes(), nil
}

// save writes the parts of the page that could be captured to a directory of
// their own and returns it.
func (s *failureSnapshots) save(service string, failure error, page capturedPage) (string, error) {
	at := page.time.UTC().Format(snapshotTimeFormat)
	dir := filepath.Join(s.dir, at+"-"+service)

	// Only for the bot's own user, see failureSnapshots.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return dir, err
	}

	var failures []error

	for name, content := range map[string][]byte{
		"error.txt": fmt.Appendf(nil, "time: %s\nservice: %s\nurl: %s\nerror: %v\n", at, service, page.url, failure),
		"page.html": []byte(page.html),
		"page.png":  page.screenshot,
	} {
		if len(content) > 0 {
			failures = append(failures, os.WriteFile(filepath.Join(dir, name), content, 0o600))
		}
	}

	return dir, errors.Join(failures...)
}

// prune deletes all but the newest maxFailureSnapshots snapshots.
func (s *failureSnapshots) prune() error {
	// ReadDir sorts by name, which is by age.
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}

	var failures []error

	for i := 0; i < len(entries)-maxFailureSnapshots; i++ {
		failures = append(failures, os.RemoveAll(filepath.Join(s.dir, entries[i].Name())))
	}

	return errors.Join(failures...)
}
