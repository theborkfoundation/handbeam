package session

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentHealthURL(t *testing.T) {
	cases := map[string]string{
		"[::]:8480":      "http://127.0.0.1:8480/healthz",
		"0.0.0.0:8480":   "http://127.0.0.1:8480/healthz",
		"127.0.0.1:8480": "http://127.0.0.1:8480/healthz",
		"127.0.0.1:9000": "http://127.0.0.1:9000/healthz",
		"":               "",
		"not-a-listen":   "",
	}
	for listen, want := range cases {
		if got := agentHealthURL(listen); got != want {
			t.Errorf("agentHealthURL(%q) = %q, want %q", listen, got, want)
		}
	}
}

func TestFormatSocketMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	if got := formatSocket(path); !strings.HasSuffix(got, "(missing)") {
		t.Fatalf("unexpected format for missing socket: %q", got)
	}
}

func writeTestConfig(t *testing.T, home string, content string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "handbeam")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCLIDryRunAndEnv(t *testing.T) {
	home, runtime := tempHome(t)
	writeTestConfig(t, home, "[virpipe]\nenabled = true\n")
	var out bytes.Buffer
	root := NewRootCommand()
	root.SetOut(&out)
	root.SetArgs([]string{"run", "--dry-run", "--no-virpipe", "--env", "FOO=bar baz", "--", "./game", "--flag"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"export XDG_RUNTIME_DIR=" + runtime,
		"export WAYLAND_DISPLAY=wayland-kiosk",
		"export XDG_SESSION_TYPE=wayland",
		"export FOO='bar baz'",
		"./game --flag",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in dry-run output:\n%s", want, text)
		}
	}
	if strings.Contains(text, "GALLIUM_DRIVER") {
		t.Fatalf("--no-virpipe should not export GALLIUM_DRIVER:\n%s", text)
	}

	out.Reset()
	root = NewRootCommand()
	root.SetOut(&out)
	root.SetArgs([]string{"env"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "export GALLIUM_DRIVER=virpipe") {
		t.Fatalf("expected virpipe export:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "export VTEST_SOCKET_NAME="+filepath.Join(runtime, "virpipe", "vtest.sock")) {
		t.Fatalf("expected virpipe socket export:\n%s", out.String())
	}
}

func TestCLIHasNoInstallAndHasUpDown(t *testing.T) {
	root := NewRootCommand()
	for _, sub := range root.Commands() {
		if sub.Name() == "install" {
			t.Fatal("install command should be removed")
		}
	}
	for _, want := range []string{"run", "shell", "up", "down", "env", "status", "doctor", "logs", "restart"} {
		cmd, _, err := root.Find([]string{want})
		if err != nil || cmd.Name() != want {
			t.Errorf("missing command %q", want)
		}
	}
	runCmd, _, _ := root.Find([]string{"run"})
	if runCmd.Flags().Lookup("no-start") != nil {
		t.Fatal("--no-start flag should be removed: run never starts services")
	}
	upCmd, _, _ := root.Find([]string{"up"})
	if upCmd.Flags().NFlag() != 0 {
		t.Fatal("up should not take flags")
	}
}

func TestRunRejectsMissingCommand(t *testing.T) {
	_, _ = tempHome(t)
	var out bytes.Buffer
	root := NewRootCommand()
	root.SetOut(&out)
	root.SetArgs([]string{"run", "--dry-run"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected missing command error")
	}
}

func TestServeWaylandRejectsInvalidDisplay(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("test must run as non-root")
	}
	home, _ := tempHome(t)
	writeTestConfig(t, home, "[session]\nwayland_display = \"../bad\"\n")
	if err := ServeWayland(&bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "invalid [session] wayland_display") {
		t.Fatalf("expected invalid display error, got %v", err)
	}
}
