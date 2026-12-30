package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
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

func UserEnv() []string {
	runtime := RuntimeDir()
	return withEnv(map[string]string{
		"XDG_RUNTIME_DIR":          runtime,
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + runtime + "/bus",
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

func IsActive(unit string) (bool, error) {
	stdout, _, err := Systemctl("is-active", unit)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return strings.TrimSpace(stdout) == "active", nil
		}
		return false, err
	}
	return strings.TrimSpace(stdout) == "active", nil
}

func ServiceState(unit string) string {
	stdout, _, err := Systemctl("is-active", unit)
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return "unknown"
		}
	}
	state := strings.TrimSpace(stdout)
	if state == "" {
		return "unknown"
	}
	return state
}

func UnitExists(unit string) bool {
	path, err := UnitPath(unit)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

func StopDisable(out io.Writer, unit string) {
	if !UnitExists(unit) {
		active, err := IsActive(unit)
		if err != nil || !active {
			return
		}
	}
	_, _, _ = Systemctl("stop", unit)
	_, _, _ = Systemctl("disable", unit)
	fmt.Fprintf(out, "stopped and disabled %s\n", unit)
}

func EnsureLinger(out io.Writer) {
	current, err := user.Current()
	if err != nil {
		fmt.Fprintln(out, "warning: cannot determine current user for linger check")
		return
	}
	username := current.Username
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	probe := exec.CommandContext(ctx, "loginctl", "show-user", username, "-p", "Linger", "--value")
	probe.Env = os.Environ()
	output, err := probe.Output()
	if err == nil && strings.TrimSpace(string(output)) == "yes" {
		fmt.Fprintf(out, "linger already enabled for %s\n", username)
		return
	}
	fmt.Fprintf(out, "enabling linger for %s\n", username)
	enableCtx, enableCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer enableCancel()
	enable := exec.CommandContext(enableCtx, "loginctl", "enable-linger", username)
	enable.Env = os.Environ()
	if err := enable.Run(); err != nil {
		fmt.Fprintf(out, "warning: could not enable linger; run: sudo loginctl enable-linger %s\n", username)
	}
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

func DaemonReload(out io.Writer) error {
	return SystemctlDo(out, "daemon-reload")
}

func EnableUnit(out io.Writer, unit string) error {
	return SystemctlDo(out, "enable", unit)
}

func RestartUnit(out io.Writer, unit string) error {
	return SystemctlDo(out, "restart", unit)
}

func StartUnit(out io.Writer, unit string) error {
	return SystemctlDo(out, "start", unit)
}
