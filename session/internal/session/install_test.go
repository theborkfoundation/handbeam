package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func setupFakeInstallEnv(t *testing.T) (home, runtime, systemctlLog string) {
	t.Helper()
	home, runtime = tempHome(t)
	fakeBin := filepath.Join(filepath.Dir(home), "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	systemctlLog = filepath.Join(filepath.Dir(home), "systemctl.log")
	systemctl := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + ShellQuote(systemctlLog) + "\n" +
		"case \" $* \" in\n" +
		"  *\" is-active \"*)\n" +
		"    unit=\"\"\n" +
		"    for a in \"$@\"; do unit=\"$a\"; done\n" +
		"    case \"$unit\" in\n" +
		"      wayland-kiosk.service)\n" +
		"        if [ -e \"$XDG_RUNTIME_DIR/wayland-kiosk\" ]; then echo active; exit 0; else echo inactive; exit 3; fi ;;\n" +
		"      virpipe.service)\n" +
		"        if [ -e \"$XDG_RUNTIME_DIR/virpipe/vtest.sock\" ]; then echo active; exit 0; else echo inactive; exit 3; fi ;;\n" +
		"      handbeam-agent.service)\n" +
		"        if [ -e \"$XDG_RUNTIME_DIR/fake-agent-active\" ]; then echo active; exit 0; else echo inactive; exit 3; fi ;;\n" +
		"    esac\n" +
		"    echo active; exit 0 ;;\n" +
		"esac\n" +
		"case \"$*\" in\n" +
		"  *\"restart wayland-kiosk.service\"*|*\"start wayland-kiosk.service\"*)\n" +
		"    mkdir -p \"$XDG_RUNTIME_DIR\"; : > \"$XDG_RUNTIME_DIR/wayland-kiosk\" ;;\n" +
		"  *\"stop wayland-kiosk.service\"*)\n" +
		"    rm -f \"$XDG_RUNTIME_DIR/wayland-kiosk\" ;;\n" +
		"  *\"restart virpipe.service\"*|*\"start virpipe.service\"*)\n" +
		"    mkdir -p \"$XDG_RUNTIME_DIR/virpipe\"; : > \"$XDG_RUNTIME_DIR/virpipe/vtest.sock\" ;;\n" +
		"  *\"stop virpipe.service\"*)\n" +
		"    rm -f \"$XDG_RUNTIME_DIR/virpipe/vtest.sock\" ;;\n" +
		"  *\"restart handbeam-agent.service\"*|*\"start handbeam-agent.service\"*)\n" +
		"    : > \"$XDG_RUNTIME_DIR/fake-agent-active\" ;;\n" +
		"  *\"stop handbeam-agent.service\"*)\n" +
		"    rm -f \"$XDG_RUNTIME_DIR/fake-agent-active\" ;;\n" +
		"esac\n" +
		"exit 0\n"
	writeExecutable(t, filepath.Join(fakeBin, "systemctl"), systemctl)
	loginctl := "#!/bin/sh\n" +
		"case \"$1\" in\n" +
		"  show-user) echo yes ;;\n" +
		"esac\n" +
		"exit 0\n"
	writeExecutable(t, filepath.Join(fakeBin, "loginctl"), loginctl)
	writeExecutable(t, filepath.Join(fakeBin, "sway"), "#!/bin/sh\nexit 0\n")
	writeExecutable(t, filepath.Join(fakeBin, "virgl_test_server"), "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeExecutable(t, filepath.Join(home, "handbeam-agent"), "fake-agent-binary")
	return home, runtime, systemctlLog
}

func TestInstallIdempotentAndFeatureToggle(t *testing.T) {
	home, runtime, systemctlLog := setupFakeInstallEnv(t)
	out := &strings.Builder{}
	virpipeOn := true
	agentOn := true
	if err := Install(out, InstallOptions{Virpipe: &virpipeOn, Agent: &agentOn}); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out.String())
	}
	cfg, existed, err := LoadConfig(true)
	if err != nil || !existed {
		t.Fatalf("load config: existed=%v err=%v", existed, err)
	}
	if !cfg.Virpipe.Enabled || !cfg.Agent.Enabled {
		t.Fatalf("expected virpipe and agent enabled, got %+v", cfg)
	}
	for _, unit := range []string{WaylandUnit, VirpipeUnit, AgentUnit} {
		path, _ := UnitPath(unit)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing unit %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "handbeam", "sway.conf")); err != nil {
		t.Fatalf("missing sway config: %v", err)
	}
	installed := filepath.Join(home, ".local", "bin", ScriptName)
	if info, err := os.Stat(installed); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("installed binary issue: info=%v err=%v", info, err)
	}
	psk, _ := ExpandPath(cfg.Agent.PSKFile)
	if info, err := os.Stat(psk); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("PSK issue: info=%v err=%v", info, err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "wayland-kiosk")); err != nil {
		t.Fatalf("wayland socket placeholder missing: %v", err)
	}
	firstLog, _ := os.ReadFile(systemctlLog)
	firstText := string(firstLog)
	for _, want := range []string{
		"--user daemon-reload",
		"--user enable wayland-kiosk.service",
		"--user restart wayland-kiosk.service",
		"--user restart virpipe.service",
		"--user restart handbeam-agent.service",
	} {
		if !strings.Contains(firstText, want) {
			t.Errorf("first install log missing %q:\n%s", want, firstText)
		}
	}

	// Second identical install should not restart services.
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Install(out, InstallOptions{Virpipe: &virpipeOn, Agent: &agentOn}); err != nil {
		t.Fatalf("second install failed: %v\n%s", err, out.String())
	}
	secondLog, _ := os.ReadFile(systemctlLog)
	if strings.Contains(string(secondLog), "restart ") {
		t.Fatalf("second identical install restarted a service:\n%s\noutput:\n%s", secondLog, out.String())
	}

	// Updating the agent binary should restart only the agent.
	if err := os.WriteFile(filepath.Join(home, "handbeam-agent"), []byte("fake-agent-binary-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Install(out, InstallOptions{Virpipe: &virpipeOn, Agent: &agentOn}); err != nil {
		t.Fatalf("agent update install failed: %v\n%s", err, out.String())
	}
	thirdLog, _ := os.ReadFile(systemctlLog)
	if !strings.Contains(string(thirdLog), "restart handbeam-agent.service") {
		t.Fatalf("expected agent restart after binary update:\n%s", thirdLog)
	}
	if strings.Contains(string(thirdLog), "restart wayland-kiosk.service") ||
		strings.Contains(string(thirdLog), "restart virpipe.service") {
		t.Fatalf("unexpected extra restart after binary update:\n%s", thirdLog)
	}

	// Disabling virpipe should stop/disable it and remove it from command env.
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	virpipeOff := false
	if err := Install(out, InstallOptions{Virpipe: &virpipeOff, Agent: &agentOn}); err != nil {
		t.Fatalf("disable virpipe install failed: %v\n%s", err, out.String())
	}
	cfg, _, err = LoadConfig(true)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Virpipe.Enabled {
		t.Fatal("expected virpipe disabled in config")
	}
	disableLog, _ := os.ReadFile(systemctlLog)
	if !strings.Contains(string(disableLog), "--user stop virpipe.service") ||
		!strings.Contains(string(disableLog), "--user disable virpipe.service") {
		t.Fatalf("expected stop/disable virpipe:\n%s", disableLog)
	}
	env, _, err := BuildSessionEnv(cfg, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := env["GALLIUM_DRIVER"]; ok {
		t.Fatal("expected no virpipe env after disabling")
	}
}

func TestInstallWithoutAgentOrVirpipe(t *testing.T) {
	home, _, _ := setupFakeInstallEnv(t)
	if err := os.Remove(filepath.Join(home, "handbeam-agent")); err != nil {
		t.Fatal(err)
	}
	out := &strings.Builder{}
	agentOff := false
	virpipeOff := false
	if err := Install(out, InstallOptions{Agent: &agentOff, Virpipe: &virpipeOff}); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out.String())
	}
	cfg, _, err := LoadConfig(true)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Agent.Enabled || cfg.Virpipe.Enabled {
		t.Fatalf("expected both disabled: %+v", cfg)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", ScriptName)); err != nil {
		t.Fatalf("session binary missing: %v", err)
	}
	waylandPath, _ := UnitPath(WaylandUnit)
	if _, err := os.Stat(waylandPath); err != nil {
		t.Fatalf("wayland unit missing: %v", err)
	}
	agentPath, _ := UnitPath(AgentUnit)
	if _, err := os.Stat(agentPath); err == nil {
		t.Fatal("agent unit should not be generated when disabled")
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "handbeam", "psk")); err == nil {
		t.Fatal("PSK should not be generated when agent disabled")
	}
}

func TestInstallRestartsWhenSwayConfigChanges(t *testing.T) {
	home, _, systemctlLog := setupFakeInstallEnv(t)
	out := &strings.Builder{}
	agentOff := false
	virpipeOff := false
	if err := Install(out, InstallOptions{Agent: &agentOff, Virpipe: &virpipeOff}); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out.String())
	}
	swayConf := filepath.Join(home, ".config", "handbeam", "sway.conf")
	if err := os.WriteFile(swayConf, []byte("# custom\noutput * resolution 1280x720\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(out, InstallOptions{Agent: &agentOff, Virpipe: &virpipeOff}); err != nil {
		t.Fatalf("reinstall failed: %v\n%s", err, out.String())
	}
	logData, _ := os.ReadFile(systemctlLog)
	if !strings.Contains(string(logData), "--user restart wayland-kiosk.service") {
		t.Fatalf("expected wayland restart after sway config change:\n%s", logData)
	}
	got, _ := os.ReadFile(swayConf)
	if !strings.Contains(string(got), "# custom") {
		t.Fatalf("custom sway config was overwritten:\n%s", got)
	}
}

func TestPrepareSessionAutoStartAndNoStart(t *testing.T) {
	_, runtime, systemctlLog := setupFakeInstallEnv(t)
	out := &strings.Builder{}
	agentOff := false
	virpipeOn := true
	if err := Install(out, InstallOptions{Agent: &agentOff, Virpipe: &virpipeOn}); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out.String())
	}
	// Simulate stopped services.
	if err := os.Remove(filepath.Join(runtime, "wayland-kiosk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(runtime, "virpipe", "vtest.sock")); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadConfig(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemctlLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := PrepareSession(out, cfg, false, true); err == nil {
		t.Fatal("expected --no-start to fail for stopped services")
	}
	if err := PrepareSession(out, cfg, false, false); err != nil {
		t.Fatalf("auto-start failed: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "starting wayland-kiosk.service") ||
		!strings.Contains(out.String(), "starting virpipe.service") {
		t.Fatalf("expected start messages:\n%s", out.String())
	}
	logData, _ := os.ReadFile(systemctlLog)
	if !strings.Contains(string(logData), "--user start wayland-kiosk.service") ||
		!strings.Contains(string(logData), "--user start virpipe.service") {
		t.Fatalf("expected systemctl start calls:\n%s", logData)
	}
}

func TestRenderAgentUnitFromConfig(t *testing.T) {
	_, _ = tempHome(t)
	cfg := DefaultConfig()
	cfg.Agent.AudioSource = "auto"
	cfg.Agent.AudioDevice = "handbeam_sink.monitor"
	cfg.Agent.Bitrate = "2000k"
	unit, err := RenderAgentUnit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ExecStart=",
		"--listen [::]:8480",
		"--fps 20",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}
	if !strings.Contains(unit, "--audio-device handbeam_sink.monitor") {
		t.Errorf("unit missing audio device:\n%s", unit)
	}
	if !strings.Contains(unit, "--bitrate 2000k") {
		t.Errorf("unit missing bitrate:\n%s", unit)
	}
}
