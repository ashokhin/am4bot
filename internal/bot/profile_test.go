package bot

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUserDataDirFallsBackWhenTheVolumeIsNotWritable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}

	cache, tmp := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("TMPDIR", tmp)

	profile := filepath.Join(cache, "am4bot", "chromedp-user-data")

	if got := getChromedpUserDataDir("am4bot"); got != profile {
		t.Fatalf("profile directory = %q, want %q", got, profile)
	}

	lock := filepath.Join(profile, "SingletonLock")
	if err := os.Symlink("gone-host-1", lock); err != nil {
		t.Fatal(err)
	}

	getChromedpUserDataDir("am4bot")

	if _, err := os.Lstat(lock); !os.IsNotExist(err) {
		t.Errorf("the stale Chrome lock is still there (%v)", err)
	}

	// an existing directory another uid owns can't be written to either
	if err := os.Chmod(profile, 0o500); err != nil {
		t.Fatal(err)
	}

	if got, want := getChromedpUserDataDir("am4bot"), filepath.Join(tmp, "am4bot", "chromedp-user-data"); got != want {
		t.Errorf("profile directory = %q, want the fallback %q", got, want)
	}
}
