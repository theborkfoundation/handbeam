package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tempHome(t *testing.T) (home, runtime string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "home")
	runtime = filepath.Join(root, "runtime")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(runtime, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	return home, runtime
}

func TestLoadConfigPartialPreservesDefaults(t *testing.T) {
	home, _ := tempHome(t)
	dir := filepath.Join(home, ".config", "handbeam")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	partial := "[virpipe]\nenabled = true\n"
	if err := os.WriteFile(filepath.Join(dir, "session.toml"), []byte(partial), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, existed, err := LoadConfig(true)
	if err != nil {
		t.Fatal(err)
	}
	if !existed {
		t.Fatal("expected existed=true")
	}
	if !cfg.Virpipe.Enabled {
		t.Fatal("expected virpipe enabled from file")
	}
	if cfg.Session.WaylandDisplay != "wayland-kiosk" {
		t.Fatalf("expected default wayland display, got %q", cfg.Session.WaylandDisplay)
	}
	if cfg.Session.Width != 640 || cfg.Session.Height != 480 {
		t.Fatalf("expected default 640x480, got %dx%d", cfg.Session.Width, cfg.Session.Height)
	}
	if !cfg.Agent.Enabled || cfg.Agent.FPS != 20 || cfg.Agent.Listen != "[::]:8480" {
		t.Fatalf("expected default agent config, got %+v", cfg.Agent)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	_, _ = tempHome(t)
	cfg := DefaultConfig()
	cfg.Virpipe.Enabled = true
	cfg.Session.WaylandDisplay = "wayland-test"
	cfg.Agent.AudioSource = "pulse"
	cfg.Agent.AudioDevice = "sink.monitor"
	changed, err := WriteConfigFile(&strings.Builder{}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected config file to be written")
	}
	loaded, existed, err := LoadConfig(true)
	if err != nil {
		t.Fatal(err)
	}
	if !existed {
		t.Fatal("expected config file to exist")
	}
	if loaded != cfg {
		t.Fatalf("round-trip mismatch:\nwant %+v\ngot  %+v", cfg, loaded)
	}
	changed, err = WriteConfigFile(&strings.Builder{}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected second write to be unchanged")
	}
}

func TestExpandPath(t *testing.T) {
	home, _ := tempHome(t)
	got, err := ExpandPath("~/foo/bar")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "foo", "bar")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
