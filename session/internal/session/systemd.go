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

func Systemctl(args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	full := append([]string{"--user"}, args...)
	cmd := exec.CommandContext(ctx, "systemctl", full...)
	cmd.Env = UserEnv()
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return stdout.String(), stderr.String(), fmt.Errorf("systemctl --user %s timed out", strings.Join(args, " "))
	}
	return stdout.String(), stderr.String(), err
}

func SystemctlDo(out io.Writer, args ...string) error {
	stdout, stderr, err := Systemctl(args...)
	if err != nil {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = strings.TrimSpace(stdout)
		}
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("systemctl --user %s failed: %s", strings.Join(args, " "), detail)
	}
	if text := strings.TrimSpace(stdout); text != "" {
		fmt.Fprintln(out, text)
	}
	return nil
}

func unitState(unit string) (string, error) {
	stdout, _, err := Systemctl("is-active", unit)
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

func IsActive(unit string) (bool, error) {
	state, err := unitState(unit)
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

func ServiceState(unit string) string {
	state, err := unitState(unit)
	if err != nil {
		return "unknown"
	}
	return state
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

func StopUnit(out io.Writer, unit string) (bool, error) {
	active, err := IsActive(unit)
	if err != nil {
		return false, err
	}
	if !active {
		return false, nil
	}
	if err := SystemctlDo(out, "stop", unit); err != nil {
		return false, err
	}
	_, _, _ = Systemctl("reset-failed", unit)
	return true, nil
}
