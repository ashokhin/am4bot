package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/ashokhin/am4bot/internal/utils"
)

// readSnapshot returns the files of the only snapshot in dir.
func readSnapshot(t *testing.T, dir, service string) map[string][]byte {
	t.Helper()

	snapshots, err := filepath.Glob(filepath.Join(dir, "*-"+service))
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("snapshots of %s = %v (error %v), want one", service, snapshots, err)
	}

	files := make(map[string][]byte)

	for _, name := range []string{"error.txt", "page.html", "page.png"} {
		path := filepath.Join(snapshots[0], name)

		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}

		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", name, info.Mode().Perm())
		}

		if files[name], err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	}

	return files
}

// The pop-up the service failed in must be on the snapshot, although the
// service has closed it since, and a typed password must not.
func TestSnapshotShowsThePageOfTheFailedStep(t *testing.T) {
	t.Parallel()

	browserCtx := browserAt(t, "snapshot.html")
	s := &failureSnapshots{dir: t.TempDir(), browserCtx: browserCtx}

	// Like a run whose time is up: its context has ended, the browser's not.
	runCtx, cancelRun := context.WithCancel(utils.OnFailure(browserCtx, s.stepFailed))
	defer cancelRun()

	// Without a deadline of its own, this step would wait for 30 seconds.
	go func() {
		time.Sleep(time.Second)
		cancelRun()
	}()

	err := utils.Do(runCtx, chromedp.WaitVisible(chromedp.CSS("#never")))
	if err == nil {
		t.Fatal("the step succeeded")
	}

	if err := chromedp.Do(browserCtx, chromedp.Click(chromedp.CSS("#close"))); err != nil {
		t.Fatal(err)
	}

	shot := s.serviceFailed("hubs", fmt.Errorf("repairing: %w", err))

	files := readSnapshot(t, s.dir, "hubs")

	if html := string(files["page.html"]); !strings.Contains(html, "Lounges are closed") || strings.Contains(html, "s3cret") {
		t.Errorf("page.html = %s\nwant the pop-up, and no password", html)
	}

	if !bytes.HasPrefix(files["page.png"], []byte("\x89PNG")) {
		t.Error("page.png is not a PNG image")
	}

	small, err := smallScreenshot(shot)
	if err != nil {
		t.Fatal(err)
	}

	page, err := png.DecodeConfig(bytes.NewReader(shot))
	if err != nil {
		t.Fatal(err)
	}

	reported, err := jpeg.DecodeConfig(bytes.NewReader(small))
	if err != nil || reported.Width != page.Width || reported.Height != page.Height {
		t.Errorf("reported screenshot is %dx%d (error %v), want %dx%d", reported.Width, reported.Height, err, page.Width, page.Height)
	}

	if report := string(files["error.txt"]); !strings.Contains(report, "error: repairing: ") || !strings.Contains(report, "/snapshot.html") {
		t.Errorf("error.txt = %s\nwant the error and the URL", report)
	}
}

// A failure that no step reported (a panic, a check of a value) still gets
// the page as it is, and not one left over from a step that didn't matter.
func TestSnapshotWithoutAFailedStep(t *testing.T) {
	t.Parallel()

	browserCtx := browserAt(t, "snapshot.html")
	s := &failureSnapshots{dir: t.TempDir(), browserCtx: browserCtx}
	s.stepFailed(errors.New("a step the service could do without"))

	if err := chromedp.Do(browserCtx, chromedp.Click(chromedp.CSS("#close"))); err != nil {
		t.Fatal(err)
	}

	s.serviceFailed("depart", errors.New("panic: unexpected page"))

	if html := string(readSnapshot(t, s.dir, "depart")["page.html"]); strings.Contains(html, "Lounges are closed") {
		t.Error("the snapshot shows the page of an unrelated step")
	}
}

func TestSnapshotsKeepOnlyTheNewest(t *testing.T) {
	s := &failureSnapshots{dir: t.TempDir()}
	start := time.Date(2026, 1, 31, 23, 59, 55, 0, time.UTC)

	var want []string

	for i := range maxFailureSnapshots + 3 {
		dir, err := s.save("hubs", errors.New("no hubs"), capturedPage{time: start.Add(time.Duration(i) * time.Second)})
		if err != nil {
			t.Fatal(err)
		}

		if i >= 3 {
			want = append(want, filepath.Base(dir))
		}
	}

	if err := s.prune(); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}

	if !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}
