package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskNameValidation(t *testing.T) {
	for _, valid := range []string{"game", "my-task", "task_1", "A1"} {
		if err := ValidateTaskName(valid); err != nil {
			t.Errorf("ValidateTaskName(%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "-bad", "has space", "bad/name", "anon-test"} {
		if err := ValidateTaskName(invalid); err == nil {
			t.Errorf("ValidateTaskName(%q) expected error", invalid)
		}
	}
	if taskUnitName("game", false) != "handbeam-task-game.scope" {
		t.Fatalf("unexpected scope name: %q", taskUnitName("game", false))
	}
	if taskUnitName("game", true) != "handbeam-task-game.service" {
		t.Fatalf("unexpected service name: %q", taskUnitName("game", true))
	}
}

func TestTaskPropertiesAndRunArgs(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Tasks.MemoryMax = "2G"
	cfg.Tasks.CPUQuota = "200%"
	cfg.Tasks.TasksMax = 256
	props := taskProperties(cfg)
	if strings.Join(props, ",") != "MemoryMax=2G,CPUQuota=200%,TasksMax=256" {
		t.Fatalf("unexpected properties: %v", props)
	}
	env := map[string]string{"PATH": "/bin", "WAYLAND_DISPLAY": "sway-kiosk"}
	unit, args, err := buildTaskRunArgs(cfg, "game", false, []string{"/bin/true"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if unit != "handbeam-task-game.scope" {
		t.Fatalf("unit = %q", unit)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--user",
		"--quiet",
		"--collect",
		"--unit=handbeam-task-game.scope",
		"--slice=handbeam-session-tasks.slice",
		"--scope",
		"--property=MemoryMax=2G",
		"--property=CPUQuota=200%",
		"--property=TasksMax=256",
		"-- /bin/true",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("foreground args missing %q:\n%s", want, joined)
		}
	}

	unit, args, err = buildTaskRunArgs(cfg, "bg", true, []string{"/bin/true"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if unit != "handbeam-task-bg.service" {
		t.Fatalf("unit = %q", unit)
	}
	joined = strings.Join(args, " ")
	if strings.Contains(joined, " --scope ") {
		t.Fatalf("background args must not use --scope:\n%s", joined)
	}
	for _, want := range []string{
		"--unit=handbeam-task-bg.service",
		"--setenv=PATH=/bin",
		"--setenv=WAYLAND_DISPLAY=sway-kiosk",
		"-- /bin/true",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("background args missing %q:\n%s", want, joined)
		}
	}
}

func TestParseTaskList(t *testing.T) {
	stdout := `
handbeam-task-game.scope loaded active running ./game --level 1
handbeam-task-bg.service loaded active running /bin/sleep 30
handbeam-task-anon-deadbeef.scope loaded active running /bin/tool
handbeam-task-dead.scope loaded inactive dead /bin/old
other-unit.scope loaded active running nope
`
	infos := parseTaskList(stdout)
	if len(infos) != 3 {
		t.Fatalf("got %d tasks: %+v", len(infos), infos)
	}
	if infos[0].Name != "anon-deadbeef" || infos[0].Mode != "foreground" {
		t.Fatalf("unexpected anonymous task: %+v", infos[0])
	}
	if infos[1].Name != "bg" || infos[1].Mode != "background" || infos[1].Command != "/bin/sleep 30" {
		t.Fatalf("unexpected background task: %+v", infos[1])
	}
	if infos[2].Name != "game" || infos[2].Command != "./game --level 1" {
		t.Fatalf("unexpected named task: %+v", infos[2])
	}
}

func setupFakeTaskEnv(t *testing.T) (home, runtime, systemdRunLog string) {
	t.Helper()
	home, runtime = tempHome(t)
	root := filepath.Dir(home)
	fakeBin := filepath.Join(root, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	systemdRunLog = filepath.Join(root, "systemd-run.log")
	systemdRun := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + ShellQuote(systemdRunLog) + "\n" +
		"unit=\"\"\n" +
		"for a in \"$@\"; do case \"$a\" in --unit=*) unit=${a#--unit=} ;; esac; done\n" +
		"case \"$unit\" in\n" +
		"  handbeam-task-*)\n" +
		"    mkdir -p \"$XDG_RUNTIME_DIR/fake-tasks\"\n" +
		"    last=\"\"\n" +
		"    for a in \"$@\"; do last=\"$a\"; done\n" +
		"    printf '%s\\n' \"$last\" > \"$XDG_RUNTIME_DIR/fake-tasks/$unit\" ;;\n" +
		"esac\n" +
		"exit 0\n"
	writeScript(t, filepath.Join(fakeBin, "systemd-run"), systemdRun)
	systemctl := "#!/bin/sh\n" +
		"case \"$1\" in --user) shift ;; esac\n" +
		"cmd=\"$1\"; shift\n" +
		"case \"$cmd\" in\n" +
		"  is-active)\n" +
		"    unit=\"$1\"\n" +
		"    if [ -e \"$XDG_RUNTIME_DIR/fake-tasks/$unit\" ]; then echo active; exit 0; fi\n" +
		"    echo inactive; exit 3 ;;\n" +
		"  list-units)\n" +
		"    if [ -d \"$XDG_RUNTIME_DIR/fake-tasks\" ]; then\n" +
		"      for f in \"$XDG_RUNTIME_DIR/fake-tasks\"/*; do\n" +
		"        [ -e \"$f\" ] || continue\n" +
		"        unit=$(basename \"$f\")\n" +
		"        printf '%s loaded active running %s\\n' \"$unit\" \"$(cat \"$f\")\"\n" +
		"      done\n" +
		"    fi\n" +
		"    exit 0 ;;\n" +
		"  show) echo 4242; exit 0 ;;\n" +
		"  stop) unit=\"$1\"; rm -f \"$XDG_RUNTIME_DIR/fake-tasks/$unit\"; exit 0 ;;\n" +
		"esac\n" +
		"exit 0\n"
	writeScript(t, filepath.Join(fakeBin, "systemctl"), systemctl)
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return home, runtime, systemdRunLog
}

func writeFakeTask(t *testing.T, runtime, unit, command string) {
	t.Helper()
	dir := filepath.Join(runtime, "fake-tasks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, unit), []byte(command+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTasksKillAndDownWithFakeSystemd(t *testing.T) {
	_, runtime, systemdRunLog := setupFakeTaskEnv(t)
	writeFakeTask(t, runtime, "handbeam-task-game.scope", "./game")
	writeFakeTask(t, runtime, "handbeam-task-anon-deadbeef.scope", "./tool")

	var out strings.Builder
	if err := Tasks(&out); err != nil {
		t.Fatalf("tasks: %v", err)
	}
	for _, want := range []string{"game", "anon-deadbeef", "handbeam-task-game.scope", "./tool", "4242"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("tasks output missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	if err := KillTask(&out, "game"); err != nil {
		t.Fatalf("kill game: %v", err)
	}
	if !strings.Contains(out.String(), "stopped task game") {
		t.Fatalf("unexpected kill output:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-tasks", "handbeam-task-game.scope")); !os.IsNotExist(err) {
		t.Fatalf("game task marker still exists: %v", err)
	}
	if err := KillTask(&strings.Builder{}, "missing"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("expected missing task error, got %v", err)
	}
	out.Reset()
	if err := KillAllTasks(&out); err != nil {
		t.Fatalf("kill all: %v", err)
	}
	if !strings.Contains(out.String(), "stopped task anon-deadbeef") {
		t.Fatalf("unexpected kill all output:\n%s", out.String())
	}

	// Down warns about active tasks and stops them before services.
	writeFakeTask(t, runtime, "handbeam-task-leftover.scope", "./leftover")
	out.Reset()
	if err := Down(&out); err != nil {
		t.Fatalf("down: %v", err)
	}
	if !strings.Contains(out.String(), "warning: stopping 1 active task(s):") ||
		!strings.Contains(out.String(), "leftover (handbeam-task-leftover.scope)") {
		t.Fatalf("expected down task warning:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(runtime, "fake-tasks", "handbeam-task-leftover.scope")); !os.IsNotExist(err) {
		t.Fatalf("leftover task marker still exists: %v", err)
	}

	cfg := DefaultConfig()
	env := map[string]string{"PATH": "/bin", "WAYLAND_DISPLAY": "sway-kiosk"}
	out.Reset()
	if err := StartBackgroundTask(&out, cfg, "bgtask", []string{"/bin/true"}, env); err != nil {
		t.Fatalf("start background task: %v", err)
	}
	if !strings.Contains(out.String(), "started task bgtask (handbeam-task-bgtask.service)") {
		t.Fatalf("unexpected background output:\n%s", out.String())
	}
	logData, err := os.ReadFile(systemdRunLog)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--unit=handbeam-task-bgtask.service",
		"--setenv=WAYLAND_DISPLAY=sway-kiosk",
		"-- /bin/true",
	} {
		if !strings.Contains(string(logData), want) {
			t.Errorf("systemd-run log missing %q:\n%s", want, logData)
		}
	}
}
