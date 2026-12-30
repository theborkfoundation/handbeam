package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSessionEnv(t *testing.T) {
	home, runtime := tempHome(t)
	t.Setenv("GALLIUM_DRIVER", "stale")
	t.Setenv("VTEST_SOCKET_NAME", "/stale")

	cfg := DefaultConfig()
	cfg.Virpipe.Enabled = true
	env, keys, err := BuildSessionEnv(cfg, false, []string{"EXTRA=one=two"})
	if err != nil {
		t.Fatal(err)
	}
	if env["XDG_RUNTIME_DIR"] != runtime {
		t.Fatalf("runtime = %q", env["XDG_RUNTIME_DIR"])
	}
	if env["WAYLAND_DISPLAY"] != "sway-kiosk" {
		t.Fatalf("display = %q", env["WAYLAND_DISPLAY"])
	}
	if env["GALLIUM_DRIVER"] != "virpipe" {
		t.Fatalf("gallium = %q", env["GALLIUM_DRIVER"])
	}
	wantSock := filepath.Join(runtime, "virpipe", "vtest.sock")
	if env["VTEST_SOCKET_NAME"] != wantSock {
		t.Fatalf("vtest = %q, want %q", env["VTEST_SOCKET_NAME"], wantSock)
	}
	if env["EXTRA"] != "one=two" {
		t.Fatalf("extra = %q", env["EXTRA"])
	}
	if !containsString(keys, "EXTRA") || !containsString(ManagedEnvKeys(keys), "EXTRA") {
		t.Fatalf("extra key missing: %v", keys)
	}

	env, _, err = BuildSessionEnv(cfg, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := env["GALLIUM_DRIVER"]; ok {
		t.Fatal("expected GALLIUM_DRIVER removed with --no-virpipe")
	}
	if _, ok := env["VTEST_SOCKET_NAME"]; ok {
		t.Fatal("expected VTEST_SOCKET_NAME removed with --no-virpipe")
	}

	if _, _, err := BuildSessionEnv(cfg, false, []string{"BAD"}); err == nil {
		t.Fatal("expected invalid --env error")
	}
	_ = home
}

func TestPrintExports(t *testing.T) {
	var out strings.Builder
	PrintExports(&out, map[string]string{
		"XDG_RUNTIME_DIR":          "/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
		"WAYLAND_DISPLAY":          "sway-kiosk",
		"XDG_SESSION_TYPE":         "wayland",
		"GALLIUM_DRIVER":           "virpipe",
		"VTEST_SOCKET_NAME":        "/run/user/1000/virpipe/vtest.sock",
		"CUSTOM":                   "a b",
	}, []string{"CUSTOM"})
	text := out.String()
	for _, want := range []string{
		"export XDG_RUNTIME_DIR=/run/user/1000\n",
		"export WAYLAND_DISPLAY=sway-kiosk\n",
		"export GALLIUM_DRIVER=virpipe\n",
		"export CUSTOM='a b'\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestResolveExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tool")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"PATH": dir}
	got, err := ResolveExecutable("tool", env)
	if err != nil {
		t.Fatal(err)
	}
	if got != exe {
		t.Fatalf("got %q want %q", got, exe)
	}
	if _, err := ResolveExecutable("missing-tool", env); err == nil {
		t.Fatal("expected missing tool error")
	}
}

func TestBuildSessionEnvKMSDRM(t *testing.T) {
	_, _ = tempHome(t)
	t.Setenv("WAYLAND_DISPLAY", "stale-display")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	cfg := DefaultConfig()
	cfg.Display.Source = "kmsdrm"
	cfg.Display.KMSDRM.Device = "/dev/dri/card0"
	env, _, err := BuildSessionEnv(cfg, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := env["WAYLAND_DISPLAY"]; ok {
		t.Fatal("kmsdrm should not expose WAYLAND_DISPLAY")
	}
	if _, ok := env["XDG_SESSION_TYPE"]; ok {
		t.Fatal("kmsdrm should not expose XDG_SESSION_TYPE=wayland")
	}
}
