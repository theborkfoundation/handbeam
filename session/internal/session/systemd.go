package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type unitScope string

const (
	unitScopeUser   unitScope = "user"
	unitScopeSystem unitScope = "system"
)

func scopeLabel(scope unitScope) string {
	if scope == unitScopeSystem {
		return "system"
	}
	return "user"
}

func oppositeScope(scope unitScope) unitScope {
	if scope == unitScopeSystem {
		return unitScopeUser
	}
	return unitScopeSystem
}

func environMap() map[string]string {
	env := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		env[key] = value
	}
	return env
}

func envSlice(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+env[key])
	}
	return out
}

func withEnv(overrides map[string]string) []string {
	env := environMap()
	for key, value := range overrides {
		env[key] = value
	}
	return envSlice(env)
}

func UserBusSocketPath() string {
	if address := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); address != "" {
		for _, entry := range strings.Split(address, ";") {
			if path, ok := strings.CutPrefix(entry, "unix:path="); ok && path != "" {
				return path
			}
		}
	}
	return filepath.Join(RuntimeDir(), "bus")
}

func UserBusAddress() string {
	if address := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); address != "" {
		return address
	}
	return "unix:path=" + filepath.Join(RuntimeDir(), "bus")
}

func UserEnv() []string {
	runtime := RuntimeDir()
	return withEnv(map[string]string{
		"XDG_RUNTIME_DIR":          runtime,
		"DBUS_SESSION_BUS_ADDRESS": UserBusAddress(),
	})
}

func systemctlLabel(scope unitScope, elevate bool) string {
	if scope == unitScopeSystem {
		if elevate {
			return "sudo -n systemctl --system"
		}
		return "systemctl --system"
	}
	return "systemctl --user"
}

func runSystemctl(scope unitScope, elevate bool, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	name := "systemctl"
	argv := []string{}
	if elevate {
		name = "sudo"
		argv = append(argv, "-n", "systemctl")
	}
	if scope == unitScopeSystem {
		argv = append(argv, "--system")
	} else {
		argv = append(argv, "--user")
	}
	argv = append(argv, args...)
	cmd := exec.CommandContext(ctx, name, argv...)
	if scope == unitScopeSystem {
		cmd.Env = os.Environ()
	} else {
		cmd.Env = UserEnv()
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return stdout.String(), stderr.String(), fmt.Errorf("%s %s timed out", systemctlLabel(scope, elevate), strings.Join(args, " "))
	}
	return stdout.String(), stderr.String(), err
}

func Systemctl(args ...string) (string, string, error) {
	return runSystemctl(unitScopeUser, false, args...)
}

func systemctlDo(out io.Writer, scope unitScope, elevate bool, args ...string) error {
	stdout, stderr, err := runSystemctl(scope, elevate, args...)
	if err != nil {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = strings.TrimSpace(stdout)
		}
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("%s %s failed: %s", systemctlLabel(scope, elevate), strings.Join(args, " "), detail)
	}
	if text := strings.TrimSpace(stdout); text != "" {
		fmt.Fprintln(out, text)
	}
	return nil
}

func SystemctlDo(out io.Writer, args ...string) error {
	return systemctlDo(out, unitScopeUser, false, args...)
}

func unitStateInScope(scope unitScope, unit string) (string, error) {
	stdout, _, err := runSystemctl(scope, false, "is-active", unit)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			state := strings.TrimSpace(stdout)
			if state == "" {
				state = "inactive"
			}
			return state, nil
		}
		return "", err
	}
	state := strings.TrimSpace(stdout)
	if state == "" {
		state = "unknown"
	}
	return state, nil
}

func isActiveInScope(scope unitScope, unit string) (bool, error) {
	state, err := unitStateInScope(scope, unit)
	if err != nil {
		return false, err
	}
	switch state {
	case "active", "activating", "reloading":
		return true, nil
	default:
		return false, nil
	}
}

func serviceStateInScope(scope unitScope, unit string) string {
	state, err := unitStateInScope(scope, unit)
	if err != nil {
		return "unknown"
	}
	return state
}

func IsActive(unit string) (bool, error) {
	return isActiveInScope(unitScopeUser, unit)
}

func ServiceState(unit string) string {
	return serviceStateInScope(unitScopeUser, unit)
}

func WaitForPath(path string, timeout time.Duration, label string) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("%s did not appear at %s within %s\ncheck: %s logs", label, path, timeout, ScriptName)
}

func StartTransientUnit(unit, description, restart string, command []string) error {
	if len(command) == 0 {
		return fmt.Errorf("no command for %s", unit)
	}
	runtime := RuntimeDir()
	attempt := func() (string, error) {
		args := []string{
			"--user",
			"--quiet",
			"--collect",
			"--unit=" + unit,
			"--description=" + description,
		}
		if restart != "" {
			args = append(args,
				"--property=Restart="+restart,
				"--property=RestartSec=2",
			)
		}
		args = append(args,
			"--setenv=XDG_RUNTIME_DIR="+runtime,
			"--setenv=DBUS_SESSION_BUS_ADDRESS="+UserBusAddress(),
		)
		if home, homeErr := HomeDir(); homeErr == nil {
			args = append(args, "--setenv=HOME="+home)
		}
		if configHome := os.Getenv("XDG_CONFIG_HOME"); configHome != "" {
			args = append(args, "--setenv=XDG_CONFIG_HOME="+configHome)
		}
		args = append(args, "--")
		args = append(args, command...)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "systemd-run", args...)
		cmd.Env = UserEnv()
		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("systemd-run --user --unit=%s timed out", unit)
		}
		if err != nil {
			detail := strings.TrimSpace(stderr.String())
			if detail == "" {
				detail = strings.TrimSpace(stdout.String())
			}
			if detail == "" {
				detail = err.Error()
			}
			return detail, err
		}
		return "", nil
	}
	detail, err := attempt()
	if err == nil {
		return nil
	}
	if active, activeErr := IsActive(unit); activeErr == nil && active {
		return nil
	}
	// A failed or inactive transient unit may still be loaded briefly (for
	// example after a restart). Clear it and retry once.
	_, _, _ = Systemctl("reset-failed", unit)
	_, _, _ = Systemctl("stop", unit)
	time.Sleep(100 * time.Millisecond)
	detail, err = attempt()
	if err == nil {
		return nil
	}
	if active, activeErr := IsActive(unit); activeErr == nil && active {
		return nil
	}
	return fmt.Errorf("systemd-run --user --unit=%s failed: %s", unit, detail)
}

type SystemTransientUnitOptions struct {
	Unit                 string
	Description          string
	Restart              string
	Command              []string
	User                 string
	Group                string
	AmbientCapabilities  []string
	BoundingCapabilities []string
	Environment          map[string]string
}

func buildSystemTransientArgs(opts SystemTransientUnitOptions) ([]string, error) {
	if strings.TrimSpace(opts.Unit) == "" {
		return nil, errors.New("system transient unit name is empty")
	}
	if len(opts.Command) == 0 {
		return nil, fmt.Errorf("no command for %s", opts.Unit)
	}
	args := []string{
		"--system",
		"--quiet",
		"--collect",
		"--unit=" + opts.Unit,
		"--description=" + opts.Description,
	}
	if opts.Restart != "" {
		args = append(args,
			"--property=Restart="+opts.Restart,
			"--property=RestartSec=2",
		)
	}
	if opts.User != "" {
		args = append(args, "--property=User="+opts.User)
	}
	if opts.Group != "" {
		args = append(args, "--property=Group="+opts.Group)
	}
	if len(opts.AmbientCapabilities) > 0 {
		args = append(args, "--property=AmbientCapabilities="+strings.Join(opts.AmbientCapabilities, " "))
	}
	if len(opts.BoundingCapabilities) > 0 {
		args = append(args, "--property=CapabilityBoundingSet="+strings.Join(opts.BoundingCapabilities, " "))
	}
	envKeys := make([]string, 0, len(opts.Environment))
	for key := range opts.Environment {
		envKeys = append(envKeys, key)
	}
	sort.Strings(envKeys)
	for _, key := range envKeys {
		args = append(args, "--setenv="+key+"="+opts.Environment[key])
	}
	args = append(args, "--")
	args = append(args, opts.Command...)
	return args, nil
}

func StartSystemTransientUnit(opts SystemTransientUnitOptions) error {
	args, err := buildSystemTransientArgs(opts)
	if err != nil {
		return err
	}
	sudo, err := exec.LookPath("sudo")
	if err != nil {
		return errors.New("sudo not found; agent.privilege = cap_sys_admin requires passwordless sudo")
	}
	attempt := func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		argv := append([]string{"-n", "systemd-run"}, args...)
		cmd := exec.CommandContext(ctx, sudo, argv...)
		cmd.Env = os.Environ()
		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Sprintf("sudo -n systemd-run --system --unit=%s timed out", opts.Unit), context.DeadlineExceeded
		}
		if runErr != nil {
			detail := strings.TrimSpace(stderr.String())
			if detail == "" {
				detail = strings.TrimSpace(stdout.String())
			}
			if detail == "" {
				detail = runErr.Error()
			}
			return detail, runErr
		}
		return "", nil
	}
	detail, err := attempt()
	if err == nil {
		return nil
	}
	if active, activeErr := isActiveInScope(unitScopeSystem, opts.Unit); activeErr == nil && active {
		return nil
	}
	// A failed or inactive transient unit may still be loaded briefly (for
	// example after a restart). Clear it and retry once.
	_, _, _ = runSystemctl(unitScopeSystem, true, "reset-failed", opts.Unit)
	_, _, _ = runSystemctl(unitScopeSystem, true, "stop", opts.Unit)
	time.Sleep(100 * time.Millisecond)
	detail, err = attempt()
	if err == nil {
		return nil
	}
	if active, activeErr := isActiveInScope(unitScopeSystem, opts.Unit); activeErr == nil && active {
		return nil
	}
	return fmt.Errorf("sudo -n systemd-run --system --unit=%s failed: %s", opts.Unit, detail)
}

func stopUnitInScope(out io.Writer, scope unitScope, unit string) (bool, error) {
	active, err := isActiveInScope(scope, unit)
	if err != nil {
		return false, err
	}
	if !active {
		return false, nil
	}
	elevate := scope == unitScopeSystem
	if err := systemctlDo(out, scope, elevate, "stop", unit); err != nil {
		return false, err
	}
	_, _, _ = runSystemctl(scope, elevate, "reset-failed", unit)
	return true, nil
}

func StopUnit(out io.Writer, unit string) (bool, error) {
	return stopUnitInScope(out, unitScopeUser, unit)
}
