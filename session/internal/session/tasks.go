package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/sys/unix"
)

const (
	TaskUnitPrefix = "handbeam-task-"
	TaskSlice      = "handbeam-session-tasks.slice"
)

var taskNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

type TaskInfo struct {
	Name    string
	Mode    string
	Unit    string
	State   string
	PID     string
	Command string
}

func ValidateTaskName(name string) error {
	if !taskNamePattern.MatchString(name) {
		return fmt.Errorf("invalid task name %q: use letters, digits, '_' and '-'", name)
	}
	if strings.HasPrefix(name, "anon-") {
		return fmt.Errorf("task name %q is reserved for anonymous tasks", name)
	}
	return nil
}

func resolveWorkingDirectory(requested string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get current directory: %w", err)
	}
	value := strings.TrimSpace(os.ExpandEnv(requested))
	var target string
	if value == "" {
		target = cwd
	} else {
		if value == "~" || strings.HasPrefix(value, "~/") {
			home, err := HomeDir()
			if err != nil {
				return "", err
			}
			if value == "~" {
				value = home
			} else {
				value = filepath.Join(home, strings.TrimPrefix(value, "~/"))
			}
		}
		if !filepath.IsAbs(value) {
			value = filepath.Join(cwd, value)
		}
		target = filepath.Clean(value)
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("working directory not found or not a directory: %s", target)
	}
	if err := unix.Access(target, unix.R_OK|unix.X_OK); err != nil {
		return "", fmt.Errorf("working directory is not accessible: %s", target)
	}
	return target, nil
}

func taskUnitName(name string, background bool) string {
	suffix := ".scope"
	if background {
		suffix = ".service"
	}
	return TaskUnitPrefix + name + suffix
}

func findActiveTaskUnit(name string) (string, error) {
	for _, background := range []bool{false, true} {
		unit := taskUnitName(name, background)
		active, err := IsActive(unit)
		if err != nil {
			return "", err
		}
		if active {
			return unit, nil
		}
	}
	return "", nil
}

func anonymousTaskNameCandidate() (string, error) {
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate anonymous task id: %w", err)
	}
	return "anon-" + hex.EncodeToString(raw), nil
}

func generateAnonymousTaskName() (string, error) {
	for attempt := 0; attempt < 20; attempt++ {
		name, err := anonymousTaskNameCandidate()
		if err != nil {
			return "", err
		}
		unit, err := findActiveTaskUnit(name)
		if err != nil {
			return "", err
		}
		if unit == "" {
			return name, nil
		}
	}
	return "", errors.New("could not allocate a unique anonymous task name")
}

func resolveTaskName(requested string, checkDuplicate bool) (string, error) {
	name := strings.TrimSpace(requested)
	if name == "" {
		if checkDuplicate {
			return generateAnonymousTaskName()
		}
		return anonymousTaskNameCandidate()
	}
	if err := ValidateTaskName(name); err != nil {
		return "", err
	}
	if checkDuplicate {
		unit, err := findActiveTaskUnit(name)
		if err != nil {
			return "", err
		}
		if unit != "" {
			return "", fmt.Errorf("task %q is already running (%s)\nhint: %s kill %s", name, unit, ScriptName, name)
		}
	}
	return name, nil
}

func taskProperties(cfg Config) []string {
	props := []string{}
	if value := strings.TrimSpace(cfg.Tasks.MemoryMax); value != "" {
		props = append(props, "MemoryMax="+value)
	}
	if value := strings.TrimSpace(cfg.Tasks.CPUQuota); value != "" {
		props = append(props, "CPUQuota="+value)
	}
	if cfg.Tasks.TasksMax > 0 {
		props = append(props, "TasksMax="+strconv.Itoa(cfg.Tasks.TasksMax))
	}
	return props
}

func buildTaskRunArgs(cfg Config, name string, background bool, command []string, env map[string]string, workingDir string) (string, []string, error) {
	if len(command) == 0 {
		return "", nil, errors.New("task command is empty")
	}
	unit := taskUnitName(name, background)
	args := []string{
		"--user",
		"--quiet",
		"--collect",
		"--unit=" + unit,
		"--slice=" + TaskSlice,
	}
	if background {
		for _, entry := range envSlice(env) {
			args = append(args, "--setenv="+entry)
		}
		args = append(args, "--working-directory="+workingDir)
	} else {
		args = append(args, "--scope")
	}
	for _, property := range taskProperties(cfg) {
		args = append(args, "--property="+property)
	}
	args = append(args, "--")
	args = append(args, command...)
	return unit, args, nil
}

func StartForegroundTask(cfg Config, name string, command []string, env map[string]string, workingDir string) error {
	_, args, err := buildTaskRunArgs(cfg, name, false, command, env, workingDir)
	if err != nil {
		return err
	}
	systemdRun, err := exec.LookPath("systemd-run")
	if err != nil {
		return errors.New("systemd-run not found")
	}
	if err := unix.Chdir(workingDir); err != nil {
		return fmt.Errorf("change to working directory %s: %w", workingDir, err)
	}
	argv := append([]string{"systemd-run"}, args...)
	if err := unix.Exec(systemdRun, argv, envSlice(env)); err != nil {
		return fmt.Errorf("start foreground task: %w", err)
	}
	return nil
}

func StartBackgroundTask(out io.Writer, cfg Config, name string, command []string, env map[string]string, workingDir string) error {
	unit, args, err := buildTaskRunArgs(cfg, name, true, command, env, workingDir)
	if err != nil {
		return err
	}
	systemdRun, err := exec.LookPath("systemd-run")
	if err != nil {
		return errors.New("systemd-run not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, systemdRun, args...)
	cmd.Env = UserEnv()
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("start background task %s: systemd-run timed out", name)
	}
	if err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail == "" {
			detail = err.Error()
		}
		lower := strings.ToLower(detail)
		if strings.Contains(lower, "already exists") || strings.Contains(lower, "already loaded") {
			return fmt.Errorf("task %q is already running (%s)", name, unit)
		}
		return fmt.Errorf("start background task %s: %s", name, detail)
	}
	fmt.Fprintf(out, "started task %s (%s)\n", name, unit)
	return nil
}

func parseTaskList(stdout string) []TaskInfo {
	infos := []TaskInfo{}
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		unit := fields[0]
		if !strings.HasPrefix(unit, TaskUnitPrefix) {
			continue
		}
		state := fields[2]
		switch state {
		case "active", "activating", "reloading":
		default:
			continue
		}
		var name, mode string
		switch {
		case strings.HasSuffix(unit, ".scope"):
			name = strings.TrimSuffix(strings.TrimPrefix(unit, TaskUnitPrefix), ".scope")
			mode = "foreground"
		case strings.HasSuffix(unit, ".service"):
			name = strings.TrimSuffix(strings.TrimPrefix(unit, TaskUnitPrefix), ".service")
			mode = "background"
		default:
			continue
		}
		if name == "" {
			continue
		}
		command := strings.Join(fields[4:], " ")
		infos = append(infos, TaskInfo{
			Name:    name,
			Mode:    mode,
			Unit:    unit,
			State:   state,
			Command: command,
		})
	}
	sort.Slice(infos, func(i, j int) bool {
		if infos[i].Name == infos[j].Name {
			return infos[i].Unit < infos[j].Unit
		}
		return infos[i].Name < infos[j].Name
	})
	return infos
}

func activeTaskInfos() ([]TaskInfo, error) {
	stdout, _, err := Systemctl("list-units", "--all", "--plain", "--no-legend", "--no-pager", TaskUnitPrefix+"*")
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || strings.TrimSpace(stdout) == "" {
			return nil, err
		}
	}
	infos := parseTaskList(stdout)
	for i := range infos {
		pid, _, err := Systemctl("show", infos[i].Unit, "-p", "MainPID", "--value")
		if err == nil {
			infos[i].PID = strings.TrimSpace(pid)
		}
	}
	return infos, nil
}

func Tasks(out io.Writer) error {
	infos, err := activeTaskInfos()
	if err != nil {
		return err
	}
	if len(infos) == 0 {
		fmt.Fprintln(out, "no active tasks")
		return nil
	}
	writer := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(writer, "NAME\tMODE\tUNIT\tSTATE\tPID\tCOMMAND"); err != nil {
		return err
	}
	for _, info := range infos {
		pid := info.PID
		if pid == "" || pid == "0" {
			pid = "-"
		}
		command := info.Command
		if command == "" {
			command = "-"
		}
		if _, err := fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\n",
			info.Name, info.Mode, info.Unit, info.State, pid, command); err != nil {
			return err
		}
	}
	return writer.Flush()
}

func stopTaskInfos(out io.Writer, infos []TaskInfo) error {
	for _, info := range infos {
		if err := SystemctlDo(out, "stop", info.Unit); err != nil {
			return err
		}
		fmt.Fprintf(out, "stopped task %s (%s)\n", info.Name, info.Unit)
	}
	if len(infos) > 0 {
		_, _, _ = Systemctl("stop", TaskSlice)
	}
	return nil
}

func KillTask(out io.Writer, name string) error {
	if !taskNamePattern.MatchString(name) {
		return fmt.Errorf("invalid task name %q", name)
	}
	infos, err := activeTaskInfos()
	if err != nil {
		return err
	}
	matches := []TaskInfo{}
	for _, info := range infos {
		if info.Name == name {
			matches = append(matches, info)
		}
	}
	if len(matches) == 0 {
		return fmt.Errorf("task %q is not running", name)
	}
	return stopTaskInfos(out, matches)
}

func KillAllTasks(out io.Writer) error {
	infos, err := activeTaskInfos()
	if err != nil {
		return err
	}
	if len(infos) == 0 {
		fmt.Fprintln(out, "no active tasks")
		return nil
	}
	return stopTaskInfos(out, infos)
}
