package session

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func BuildSessionEnv(cfg Config, noVirpipe bool, extraEnv []string) (map[string]string, []string, error) {
	runtime := RuntimeDir()
	source, err := DisplaySource(cfg)
	if err != nil {
		return nil, nil, err
	}
	env := environMap()
	env["XDG_RUNTIME_DIR"] = runtime
	env["DBUS_SESSION_BUS_ADDRESS"] = UserBusAddress()
	if source == "kmsdrm" {
		delete(env, "WAYLAND_DISPLAY")
		delete(env, "XDG_SESSION_TYPE")
	} else {
		display, err := SwayDisplayName(cfg)
		if err != nil {
			return nil, nil, err
		}
		env["WAYLAND_DISPLAY"] = display
		env["XDG_SESSION_TYPE"] = "wayland"
	}

	useVirpipe := cfg.Virpipe.Enabled && !noVirpipe
	if useVirpipe {
		env["GALLIUM_DRIVER"] = "virpipe"
		env["VTEST_SOCKET_NAME"] = filepath.Join(runtime, derivedVirpipeSock)
	} else {
		delete(env, "GALLIUM_DRIVER")
		delete(env, "VTEST_SOCKET_NAME")
	}

	extraKeys := make([]string, 0, len(extraEnv))
	for _, item := range extraEnv {
		key, value, ok := strings.Cut(item, "=")
		if !ok || key == "" || strings.ContainsRune(key, '\x00') {
			return nil, nil, fmt.Errorf("--env expects KEY=VALUE: %q", item)
		}
		env[key] = value
		if !containsString(extraKeys, key) {
			extraKeys = append(extraKeys, key)
		}
	}
	return env, extraKeys, nil
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func ManagedEnvKeys(extraKeys []string) []string {
	keys := []string{
		"XDG_RUNTIME_DIR",
		"DBUS_SESSION_BUS_ADDRESS",
		"WAYLAND_DISPLAY",
		"XDG_SESSION_TYPE",
		"GALLIUM_DRIVER",
		"VTEST_SOCKET_NAME",
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
	}
	for _, key := range extraKeys {
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	return keys
}

func ShellQuote(value string) string {
	if value == "" {
		return "''"
	}
	safe := true
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || strings.ContainsRune("_@%+=:,./-", r) {
			continue
		}
		safe = false
		break
	}
	if safe {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func ShellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = ShellQuote(arg)
	}
	return strings.Join(quoted, " ")
}

func PrintExports(out io.Writer, env map[string]string, extraKeys []string) {
	for _, key := range ManagedEnvKeys(extraKeys) {
		if value, ok := env[key]; ok {
			fmt.Fprintf(out, "export %s=%s\n", key, ShellQuote(value))
		}
	}
}

func stripLeadingDashDash(args []string) []string {
	if len(args) > 0 && args[0] == "--" {
		return args[1:]
	}
	return args
}

func ResolveExecutable(exe string, env map[string]string) (string, error) {
	workingDir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return ResolveExecutableInDir(exe, env, workingDir)
}

func ResolveExecutableInDir(exe string, env map[string]string, workingDir string) (string, error) {
	if strings.ContainsRune(exe, os.PathSeparator) {
		path := exe
		if !filepath.IsAbs(path) {
			path = filepath.Join(workingDir, path)
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return "", fmt.Errorf("command not found: %s", exe)
		}
		return path, nil
	}
	path := env["PATH"]
	if path == "" {
		path = os.Getenv("PATH")
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(workingDir, dir)
		}
		candidate := filepath.Join(dir, exe)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("command not found: %s", exe)
}
