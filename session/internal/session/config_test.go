package session

import (
	"os"
	"path/filepath"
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

func TestLoadConfigMissingUsesDefaults(t *testing.T) {
	_, _ = tempHome(t)
	cfg, existed, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if existed {
		t.Fatal("expected no config file")
	}
	defaults := DefaultConfig()
	if cfg != defaults {
		t.Fatalf("expected defaults:\nwant %+v\ngot  %+v", defaults, cfg)
	}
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
	cfg, existed, err := LoadConfig()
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

func TestLoadConfigInvalidTOML(t *testing.T) {
	home, _ := tempHome(t)
	dir := filepath.Join(home, ".config", "handbeam")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.toml"), []byte("not = [valid"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadConfig(); err == nil {
		t.Fatal("expected parse error")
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
