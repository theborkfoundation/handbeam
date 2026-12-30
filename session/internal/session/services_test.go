package session

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeScript(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func setupFakeServicesEnv(t *testing.T) (home, runtime, fakeBin, systemctlLog, systemdRunLog string) {
	t.Helper()
	home, runtime = tempHome(t)
	root := filepath.Dir(home)
	fakeBin = filepath.Join(root, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	systemctlLog = filepath.Join(root, "systemctl.log")
	systemdRunLog = filepath.Join(root, "systemd-run.log")
	systemdRun := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + ShellQuote(systemdRunLog) + "\n" +
		"unit=\"\"\n" +
		"scope=user\n" +
		"for a in \"$@\"; do\n" +
		"  case \"$a\" in\n" +
		"    --system) scope=system ;;\n" +
		"    --user) scope=user ;;\n" +
		"    --unit=*) unit=${a#--unit=} ;;\n" +
		"  esac\n" +
		"done\n" +
		"case \"$unit\" in\n" +
		"  handbeam-session-sway.service)\n" +
		"    mkdir -p \"$XDG_RUNTIME_DIR\"\n" +
		"    : > \"$XDG_RUNTIME_DIR/sway-fake\"\n" +
		"    ln -sf sway-fake \"$XDG_RUNTIME_DIR/sway-kiosk\"\n" +
		"    : > \"$XDG_RUNTIME_DIR/fake-sway-active\" ;;\n" +
		"  handbeam-session-virpipe.service)\n" +
		"    mkdir -p \"$XDG_RUNTIME_DIR/virpipe\"\n" +
		"    : > \"$XDG_RUNTIME_DIR/virpipe/vtest.sock\"\n" +
		"    : > \"$XDG_RUNTIME_DIR/fake-virpipe-active\" ;;\n" +
		"  handbeam-session-agent.service)\n" +
		"    if [ \"$scope\" = system ]; then\n" +
		"      : > \"$XDG_RUNTIME_DIR/fake-agent-system-active\"\n" +
		"    else\n" +
		"      : > \"$XDG_RUNTIME_DIR/fake-agent-active\"\n" +
		"    fi ;;\n" +
		"esac\n" +
		"exit 0\n"
	writeScript(t, filepath.Join(fakeBin, "systemd-run"), systemdRun)

	systemctl := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + ShellQuote(systemctlLog) + "\n" +
		"scope=user\n" +
		"for a in \"$@\"; do [ \"$a\" = \"--system\" ] && scope=system; done\n" +
		"case \" $* \" in\n" +
		"  *\" is-active \"*)\n" +
		"    unit=\"\"\n" +
		"    for a in \"$@\"; do unit=\"$a\"; done\n" +
		"    case \"$unit\" in\n" +
		"      handbeam-session-sway.service)\n" +
		"        [ -e \"$XDG_RUNTIME_DIR/fake-sway-active\" ] && { echo active; exit 0; } || { echo inactive; exit 3; } ;;\n" +
		"      handbeam-session-virpipe.service)\n" +
		"        [ -e \"$XDG_RUNTIME_DIR/fake-virpipe-active\" ] && { echo active; exit 0; } || { echo inactive; exit 3; } ;;\n" +
		"      handbeam-session-agent.service)\n" +
		"        if [ \"$scope\" = system ]; then\n" +
		"          [ -e \"$XDG_RUNTIME_DIR/fake-agent-system-active\" ] && { echo active; exit 0; } || { echo inactive; exit 3; }\n" +
		"        else\n" +
		"          [ -e \"$XDG_RUNTIME_DIR/fake-agent-active\" ] && { echo active; exit 0; } || { echo inactive; exit 3; }\n" +
		"        fi ;;\n" +
		"    esac\n" +
		"    echo inactive; exit 3 ;;\n" +
		"esac\n" +
		"case \"$*\" in\n" +
		"  *\" stop handbeam-session-sway.service\"*)\n" +
		"    rm -f \"$XDG_RUNTIME_DIR/fake-sway-active\" \"$XDG_RUNTIME_DIR/sway-kiosk\" \"$XDG_RUNTIME_DIR/sway-fake\" ;;\n" +
		"  *\" stop handbeam-session-virpipe.service\"*)\n" +
		"    rm -f \"$XDG_RUNTIME_DIR/fake-virpipe-active\" \"$XDG_RUNTIME_DIR/virpipe/vtest.sock\" ;;\n" +
		"  *\" stop handbeam-session-agent.service\"*)\n" +
		"    if [ \"$scope\" = system ]; then\n" +
		"      rm -f \"$XDG_RUNTIME_DIR/fake-agent-system-active\"\n" +
		"    else\n" +
		"      rm -f \"$XDG_RUNTIME_DIR/fake-agent-active\"\n" +
		"    fi ;;\n" +
		"esac\n" +
		"exit 0\n"
	writeScript(t, filepath.Join(fakeBin, "systemctl"), systemctl)
	writeScript(t, filepath.Join(fakeBin, "sudo"), "#!/bin/sh\nif [ \"$1\" = \"-n\" ]; then shift; fi\nexec \"$@\"\n")

	writeScript(t, filepath.Join(fakeBin, "sway"), "#!/bin/sh\nexit 0\n")
	writeScript(t, filepath.Join(fakeBin, "virgl_test_server"), "#!/bin/sh\nexit 0\n")
	writeScript(t, filepath.Join(fakeBin, "ffmpeg"), "#!/bin/sh\nexit 0\n")
	writeScript(t, filepath.Join(fakeBin, "pactl"), "#!/bin/sh\necho handbeam_sink\n")
	writeScript(t, filepath.Join(home, "handbeam-agent"), "fake-agent-binary")

	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return home, runtime, fakeBin, systemctlLog, systemdRunLog
}

func testHealthServer(t *testing.T) (listen string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"agent":"handbeam","version":"0.1.0"}`))
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://")
}

func sessionConfig(listen string, virpipe bool) string {
	return fmt.Sprintf(`
[display]
source = "managed-sway"
sway_display = "sway-kiosk"

[display.managed_sway]
width = 640
height = 480
renderer = "gles2"
backends = "headless,libinput"
libseat_backend = "auto"

[virpipe]
enabled = %t

[agent]
enabled = true
binary = "~/handbeam-agent"
listen = %q
psk_file = "~/.config/handbeam/psk"
fps = 20
audio_source = "auto"
`, virpipe, listen)
}

func kmsSessionConfig(listen, device, privilege string) string {
	return fmt.Sprintf(`
[display]
source = "kmsdrm"

[display.kmsdrm]
device = %q

[virpipe]
enabled = false

[agent]
enabled = true
privilege = %q
binary = "~/handbeam-agent"
listen = %q
psk_file = "~/.config/handbeam/psk"
fps = 20
audio_source = "pulse"
audio_device = "rk817_sink.monitor"
`, device, privilege, listen)
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUpStartsTransientServicesValidateAndDown(t *testing.T) {
	home, runtime, _, systemctlLog, systemdRunLog := setupFakeServicesEnv(t)
	listen := testHealthServer(t)
	writeTestConfig(t, home, sessionConfig(listen, true))
	cfg, _, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	if err := Up(out); err != nil {
		t.Fatalf("up: %v\n%s", err, out.String())
	}
	for _, want := range []string{
		"starting " + SwayUnit,
		"starting " + VirpipeUnit,
		"starting " + AgentUnit,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
	runLog := readFileString(t, systemdRunLog)
	for _, want := range []string{
		"--unit=" + SwayUnit,
		"serve-sway",
		"--unit=" + VirpipeUnit,
		"--socket-path=" + filepath.Join(runtime, "virpipe", "vtest.sock"),
		"--unit=" + AgentUnit,
		"--listen " + listen,
		"--psk-file " + filepath.Join(home, ".config", "handbeam", "psk"),
		"--audio-source auto",
	} {
		if !strings.Contains(runLog, want) {
			t.Errorf("systemd-run log missing %q:\n%s", want, runLog)
		}
	}
	for _, sig := range []string{swaySignatureFile, virpipeSignatureFile, agentSignatureFile} {
		if _, err := os.Stat(signaturePath(sig)); err != nil {
			t.Fatalf("signature %s missing: %v", sig, err)
		}
	}
	if err := ValidateSession(cfg); err != nil {
		t.Fatalf("validate after up: %v", err)
	}

	// Second up is a no-op and does not start services again.
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Up(out); err != nil {
		t.Fatalf("second up: %v\n%s", err, out.String())
	}
	secondRunLog := readFileString(t, systemdRunLog)
	if strings.TrimSpace(secondRunLog) != "" {
		t.Fatalf("second Up unexpectedly started services:\n%s\noutput:\n%s", secondRunLog, out.String())
	}

	// Down stops all services and removes signatures and runtime files.
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Down(out); err != nil {
		t.Fatalf("down: %v\n%s", err, out.String())
	}
	for _, want := range []string{
		"stopped " + AgentUnit,
		"stopped " + VirpipeUnit,
		"stopped " + SwayUnit,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("down output missing %q:\n%s", want, out.String())
		}
	}
	stopLog := readFileString(t, systemctlLog)
	for _, want := range []string{
		"stop " + AgentUnit,
		"stop " + VirpipeUnit,
		"stop " + SwayUnit,
	} {
		if !strings.Contains(stopLog, want) {
			t.Errorf("systemctl log missing %q:\n%s", want, stopLog)
		}
	}
	if _, err := os.Stat(stateDir()); !os.IsNotExist(err) {
		t.Fatalf("state dir not removed after down: %v", err)
	}

	// run must tell the user to run up first; it must not start services.
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = Run(out, RunOptions{}, []string{"/bin/true"})
	if err == nil {
		t.Fatal("expected run to fail while session is stopped")
	}
	if !strings.Contains(err.Error(), "not running") || !strings.Contains(err.Error(), "handbeam-session up") {
		t.Fatalf("unexpected run error: %v", err)
	}
	if got := readFileString(t, systemdRunLog); strings.TrimSpace(got) != "" {
		t.Fatalf("run should not start services:\n%s", got)
	}
}

func TestUpReconcilesConfigChangesAndDisabledServices(t *testing.T) {
	home, runtime, _, systemctlLog, systemdRunLog := setupFakeServicesEnv(t)
	listen := testHealthServer(t)
	writeTestConfig(t, home, sessionConfig(listen, true))
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatal(err)
	}

	// Change agent FPS: only the agent should restart.
	changed := strings.Replace(sessionConfig(listen, true), "fps = 20", "fps = 10", 1)
	writeTestConfig(t, home, changed)
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out := &strings.Builder{}
	if err := Up(out); err != nil {
		t.Fatalf("up after config change: %v\n%s", err, out.String())
	}
	runLog := readFileString(t, systemdRunLog)
	if !strings.Contains(runLog, "--unit="+AgentUnit) || !strings.Contains(runLog, "--fps 10") {
		t.Fatalf("expected agent restart with new fps:\n%s", runLog)
	}
	if strings.Contains(runLog, SwayUnit) || strings.Contains(runLog, VirpipeUnit) {
		t.Fatalf("unrelated services should not restart:\n%s", runLog)
	}
	cfg, _, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateSession(cfg); err != nil {
		t.Fatalf("validate after agent reconcile: %v", err)
	}

	// Change agent binary: agent restarts again.
	if err := os.WriteFile(filepath.Join(home, "handbeam-agent"), []byte("fake-agent-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	runLog = readFileString(t, systemdRunLog)
	if !strings.Contains(runLog, AgentUnit) || strings.Contains(runLog, SwayUnit) {
		t.Fatalf("expected only agent restart after binary update:\n%s", runLog)
	}

	// Disable virpipe: up should stop it and validation must pass.
	writeTestConfig(t, home, sessionConfig(listen, false))
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Up(out); err != nil {
		t.Fatalf("up with virpipe disabled: %v\n%s", err, out.String())
	}
	sysLog := readFileString(t, systemctlLog)
	if !strings.Contains(sysLog, "stop "+VirpipeUnit) {
		t.Fatalf("expected virpipe stop when disabled:\n%s", sysLog)
	}
	if strings.Contains(readFileString(t, systemdRunLog), VirpipeUnit) {
		t.Fatal("virpipe should not start when disabled")
	}
	cfg, _, err = LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateSession(cfg); err != nil {
		t.Fatalf("validate with virpipe disabled: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "virpipe", "vtest.sock")); !os.IsNotExist(err) {
		t.Fatalf("virpipe socket should be removed after disable: %v", err)
	}
}

func TestValidateSessionDetectsConfigAndBinaryChanges(t *testing.T) {
	home, _, _, _, systemdRunLog := setupFakeServicesEnv(t)
	listen := testHealthServer(t)
	writeTestConfig(t, home, sessionConfig(listen, true))
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}

	// Config change without up must fail validation.
	writeTestConfig(t, home, strings.Replace(sessionConfig(listen, true), "fps = 20", "fps = 10", 1))
	changedCfg, _, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	err = ValidateSession(changedCfg)
	if err == nil || !strings.Contains(err.Error(), "out of date") || !strings.Contains(err.Error(), "handbeam-session up") {
		t.Fatalf("expected out-of-date error, got %v", err)
	}
	// Validation must not start/restart anything.
	if got := readFileString(t, systemdRunLog); strings.Contains(got, "fps 10") {
		t.Fatalf("validation mutated services:\n%s", got)
	}

	// Restore config, then change agent binary; validation should fail.
	writeTestConfig(t, home, sessionConfig(listen, true))
	if err := ValidateSession(cfg); err != nil {
		t.Fatalf("restored config should validate: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "handbeam-agent"), []byte("fake-agent-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	err = ValidateSession(cfg)
	if err == nil || !strings.Contains(err.Error(), "agent") || !strings.Contains(err.Error(), "up") {
		t.Fatalf("expected agent out-of-date error, got %v", err)
	}
}

func TestDoctorFailsWhenAgentBinaryIsMissing(t *testing.T) {
	home, _, _, _, _ := setupFakeServicesEnv(t)
	if err := os.Remove(filepath.Join(home, "handbeam-agent")); err != nil {
		t.Fatal(err)
	}
	writeTestConfig(t, home, sessionConfig("127.0.0.1:18480", false))
	out := &strings.Builder{}
	err := Doctor(out)
	if err == nil {
		t.Fatalf("expected doctor failure for missing agent binary:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "FAIL agent binary") {
		t.Fatalf("doctor output should report missing agent binary:\n%s", out.String())
	}
}

func TestRestartSessionUsesTransientUnits(t *testing.T) {
	home, _, _, systemctlLog, systemdRunLog := setupFakeServicesEnv(t)
	listen := testHealthServer(t)
	writeTestConfig(t, home, sessionConfig(listen, false))
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out := &strings.Builder{}
	if err := RestartSession(out, ""); err != nil {
		t.Fatalf("restart: %v\n%s", err, out.String())
	}
	stopLog := readFileString(t, systemctlLog)
	runLog := readFileString(t, systemdRunLog)
	if !strings.Contains(stopLog, "stop "+SwayUnit) ||
		!strings.Contains(stopLog, "stop "+AgentUnit) {
		t.Fatalf("expected stop calls:\n%s", stopLog)
	}
	if !strings.Contains(runLog, "--unit="+SwayUnit) ||
		!strings.Contains(runLog, "--unit="+AgentUnit) {
		t.Fatalf("expected fresh starts:\n%s", runLog)
	}
	if strings.Contains(runLog, VirpipeUnit) {
		t.Fatalf("disabled virpipe should not be restarted:\n%s", runLog)
	}
	cfg, _, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateSession(cfg); err != nil {
		t.Fatalf("validate after restart: %v", err)
	}
	if err := RestartSession(&strings.Builder{}, "virpipe"); err == nil ||
		!strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled virpipe error, got %v", err)
	}
}

func TestUpCapabilityAgentUsesSystemUnitAndStopsUserUnit(t *testing.T) {
	home, runtime, _, systemctlLog, systemdRunLog := setupFakeServicesEnv(t)
	listen := testHealthServer(t)
	device := filepath.Join(t.TempDir(), "card0")
	if err := os.WriteFile(device, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writeTestConfig(t, home, kmsSessionConfig(listen, device, AgentPrivilegeCapSysAdmin))
	if err := os.WriteFile(filepath.Join(runtime, "fake-agent-active"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	out := &strings.Builder{}
	if err := Up(out); err != nil {
		t.Fatalf("up capability agent: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "starting "+AgentUnit) {
		t.Fatalf("up output missing agent start:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "stopped "+AgentUnit+" (user scope; agent privilege changed)") {
		t.Fatalf("up output missing old user unit stop:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-active")); !os.IsNotExist(err) {
		t.Fatalf("old user agent marker still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-system-active")); err != nil {
		t.Fatalf("system agent marker missing: %v", err)
	}

	runLog := readFileString(t, systemdRunLog)
	for _, want := range []string{
		"--system",
		"--unit=" + AgentUnit,
		"--property=Restart=on-failure",
		"--property=User=",
		"--property=Group=",
		"--property=AmbientCapabilities=CAP_SYS_ADMIN",
		"--property=CapabilityBoundingSet=CAP_SYS_ADMIN",
		"--setenv=XDG_RUNTIME_DIR=" + runtime,
		"--setenv=DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(runtime, "bus"),
		"--setenv=HOME=" + home,
		"--listen " + listen,
		"--psk-file " + filepath.Join(home, ".config", "handbeam", "psk"),
		"--source kmsdrm",
		"--kms-device " + device,
		"--audio-source pulse",
		"--audio-device rk817_sink.monitor",
	} {
		if !strings.Contains(runLog, want) {
			t.Errorf("systemd-run log missing %q:\n%s", want, runLog)
		}
	}
	if strings.Contains(runLog, "--user") {
		t.Fatalf("capability agent must start under system manager:\n%s", runLog)
	}
	if sysLog := readFileString(t, systemctlLog); !strings.Contains(sysLog, "--user stop "+AgentUnit) {
		t.Fatalf("expected old user agent stop in systemctl log:\n%s", sysLog)
	}

	cfg, _, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateSession(cfg); err != nil {
		t.Fatalf("validate capability agent after up: %v", err)
	}
	status := &strings.Builder{}
	if err := Status(status); err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(status.String(), "privilege cap_sys_admin") ||
		!strings.Contains(status.String(), AgentUnit+" active") {
		t.Fatalf("unexpected status output:\n%s", status.String())
	}

	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatalf("second up: %v", err)
	}
	if got := strings.TrimSpace(readFileString(t, systemdRunLog)); got != "" {
		t.Fatalf("second up should not restart capability agent:\n%s", got)
	}

	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Down(out); err != nil {
		t.Fatalf("down: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-system-active")); !os.IsNotExist(err) {
		t.Fatalf("system agent marker still present after down: %v", err)
	}
	if sysLog := readFileString(t, systemctlLog); !strings.Contains(sysLog, "--system stop "+AgentUnit) {
		t.Fatalf("expected system agent stop via sudo systemctl:\n%s", sysLog)
	}
}

func TestUpSwitchesAgentPrivilegeScopes(t *testing.T) {
	home, runtime, _, systemctlLog, systemdRunLog := setupFakeServicesEnv(t)
	listen := testHealthServer(t)
	device := filepath.Join(t.TempDir(), "card0")
	if err := os.WriteFile(device, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	writeTestConfig(t, home, kmsSessionConfig(listen, device, AgentPrivilegeUser))
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatalf("up user agent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-active")); err != nil {
		t.Fatalf("user agent marker missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-system-active")); !os.IsNotExist(err) {
		t.Fatalf("system agent marker unexpectedly present: %v", err)
	}

	writeTestConfig(t, home, kmsSessionConfig(listen, device, AgentPrivilegeCapSysAdmin))
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatalf("up switch to capability agent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-active")); !os.IsNotExist(err) {
		t.Fatalf("user agent marker still present after switch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-system-active")); err != nil {
		t.Fatalf("system agent marker missing after switch: %v", err)
	}
	if got := readFileString(t, systemdRunLog); !strings.Contains(got, "--system") || !strings.Contains(got, "--unit="+AgentUnit) {
		t.Fatalf("expected systemd-run --system on switch:\n%s", got)
	}
	if got := readFileString(t, systemctlLog); !strings.Contains(got, "--user stop "+AgentUnit) {
		t.Fatalf("expected user agent stop on switch:\n%s", got)
	}

	writeTestConfig(t, home, kmsSessionConfig(listen, device, AgentPrivilegeUser))
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemdRunLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatalf("up switch back to user agent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-active")); err != nil {
		t.Fatalf("user agent marker missing after switch back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-system-active")); !os.IsNotExist(err) {
		t.Fatalf("system agent marker still present after switch back: %v", err)
	}
	if got := readFileString(t, systemctlLog); !strings.Contains(got, "--system stop "+AgentUnit) {
		t.Fatalf("expected system agent stop via sudo on switch back:\n%s", got)
	}
	if got := readFileString(t, systemdRunLog); strings.Contains(got, "--system") {
		t.Fatalf("user mode must not start a system unit:\n%s", got)
	}
}

func TestValidateSessionRejectsWrongAgentScopeAndDoctorChecksCapability(t *testing.T) {
	home, runtime, _, _, _ := setupFakeServicesEnv(t)
	listen := testHealthServer(t)
	device := filepath.Join(t.TempDir(), "card0")
	if err := os.WriteFile(device, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writeTestConfig(t, home, kmsSessionConfig(listen, device, AgentPrivilegeCapSysAdmin))
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "fake-agent-active"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err = ValidateSession(cfg)
	if err == nil || !strings.Contains(err.Error(), "out of date") ||
		!strings.Contains(err.Error(), "active as a user unit") {
		t.Fatalf("expected stale opposite-scope error, got %v", err)
	}
	if err := Up(&strings.Builder{}); err != nil {
		t.Fatalf("up should remove stale user unit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-agent-active")); !os.IsNotExist(err) {
		t.Fatalf("stale user agent marker still present: %v", err)
	}
	if err := ValidateSession(cfg); err != nil {
		t.Fatalf("validate after reconcile: %v", err)
	}

	if err := os.WriteFile(filepath.Join(runtime, "bus"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out := &strings.Builder{}
	if err := Doctor(out); err != nil {
		t.Fatalf("doctor: %v\n%s", err, out.String())
	}
	for _, want := range []string{
		"OK   agent privilege - cap_sys_admin",
		"OK   sudo - ",
		"OK   passwordless sudo - ",
		"OK   " + AgentUnit + " - active (system scope)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output missing %q:\n%s", want, out.String())
		}
	}
}

func TestUpExternalSwayAndKMSDRM(t *testing.T) {
	t.Run("external-sway", func(t *testing.T) {
		home, runtime, _, _, systemdRunLog := setupFakeServicesEnv(t)
		listen := testHealthServer(t)
		display := "external-sway-test"
		if err := os.WriteFile(filepath.Join(runtime, display), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		writeTestConfig(t, home, fmt.Sprintf(`
[display]
source = "external-sway"
sway_display = %q

[virpipe]
enabled = false

[agent]
enabled = true
binary = "~/handbeam-agent"
listen = %q
psk_file = "~/.config/handbeam/psk"
fps = 20
audio_source = "auto"
`, display, listen))
		cfg, _, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		out := &strings.Builder{}
		if err := Up(out); err != nil {
			t.Fatalf("up external-sway: %v\n%s", err, out.String())
		}
		if err := ValidateSession(cfg); err != nil {
			t.Fatalf("validate external-sway: %v", err)
		}
		runLog := readFileString(t, systemdRunLog)
		if strings.Contains(runLog, SwayUnit) {
			t.Fatalf("external-sway must not start Sway unit:\n%s", runLog)
		}
		if !strings.Contains(runLog, AgentUnit) {
			t.Fatalf("expected agent start:\n%s", runLog)
		}
		if got, _, err := BuildSessionEnv(cfg, false, nil); err != nil || got["WAYLAND_DISPLAY"] != display {
			t.Fatalf("env display=%q err=%v", got["WAYLAND_DISPLAY"], err)
		}
	})

	t.Run("kmsdrm", func(t *testing.T) {
		home, _, _, _, systemdRunLog := setupFakeServicesEnv(t)
		listen := testHealthServer(t)
		device := filepath.Join(t.TempDir(), "card0")
		if err := os.WriteFile(device, nil, 0o666); err != nil {
			t.Fatal(err)
		}
		writeTestConfig(t, home, fmt.Sprintf(`
[display]
source = "kmsdrm"

[display.kmsdrm]
device = %q

[virpipe]
enabled = false

[agent]
enabled = true
binary = "~/handbeam-agent"
listen = %q
psk_file = "~/.config/handbeam/psk"
fps = 20
audio_source = "auto"
`, device, listen))
		cfg, _, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		out := &strings.Builder{}
		if err := Up(out); err != nil {
			t.Fatalf("up kmsdrm: %v\n%s", err, out.String())
		}
		if err := ValidateSession(cfg); err != nil {
			t.Fatalf("validate kmsdrm: %v", err)
		}
		runLog := readFileString(t, systemdRunLog)
		if strings.Contains(runLog, SwayUnit) {
			t.Fatalf("kmsdrm must not start Sway unit:\n%s", runLog)
		}
		if !strings.Contains(runLog, "--source kmsdrm") || !strings.Contains(runLog, "--kms-device "+device) {
			t.Fatalf("expected kmsdrm agent args:\n%s", runLog)
		}
	})
}
