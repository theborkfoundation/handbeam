package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	swaySignatureFile    = "sway.sig"
	virpipeSignatureFile = "virpipe.sig"
	agentSignatureFile   = "agent.sig"
)

func stateDir() string {
	return filepath.Join(RuntimeDir(), "handbeam-session")
}

func signaturePath(name string) string {
	return filepath.Join(stateDir(), name)
}

func readSignature(name string) string {
	data, err := os.ReadFile(signaturePath(name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeSignature(name, signature string) error {
	dir := stateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	path := signaturePath(name)
	if err := os.WriteFile(path, []byte(signature+"\n"), 0o644); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o644)
	return nil
}

func removeSignature(name string) {
	_ = os.Remove(signaturePath(name))
}

func hashParts(parts ...string) string {
	hasher := sha256.New()
	for _, part := range parts {
		_, _ = hasher.Write([]byte(part))
		_, _ = hasher.Write([]byte{0})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func fileIdentity(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return path + ":" + hex.EncodeToString(sum[:]), nil
}

// swaySpec returns the desired signature and transient command for the
// managed Sway service.
func swaySpec(cfg Config) (string, []string, error) {
	source, err := DisplaySource(cfg)
	if err != nil {
		return "", nil, err
	}
	if source != "managed-sway" {
		return "", nil, fmt.Errorf("sway service is only used with display.source = managed-sway")
	}
	swayPath, err := exec.LookPath("sway")
	if err != nil {
		return "", nil, fmt.Errorf("sway not found; install sway first")
	}
	swayIdentity, err := fileIdentity(swayPath)
	if err != nil {
		return "", nil, fmt.Errorf("read sway binary: %w", err)
	}
	swayConfPath := SwayConfigPath()
	swayConf, err := RenderSwayConfig(cfg)
	if err != nil {
		return "", nil, err
	}
	libseat, err := ResolveLibseat(cfg)
	if err != nil {
		return "", nil, err
	}
	sessionExe, err := currentExecutablePath()
	if err != nil {
		return "", nil, err
	}
	sessionIdentity, err := fileIdentity(sessionExe)
	if err != nil {
		return "", nil, fmt.Errorf("read session binary: %w", err)
	}
	display, err := SwayDisplayName(cfg)
	if err != nil {
		return "", nil, err
	}
	displayJSON, err := json.Marshal(cfg.Display)
	if err != nil {
		return "", nil, err
	}
	signature := hashParts(
		string(displayJSON),
		swayConfPath,
		swayConf,
		libseat,
		swayIdentity,
		sessionExe,
		sessionIdentity,
		display,
	)
	return signature, []string{sessionExe, "serve-sway"}, nil
}

func virpipeSpec(cfg Config) (string, []string, error) {
	server, err := exec.LookPath("virgl_test_server")
	if err != nil {
		return "", nil, fmt.Errorf("virgl_test_server not found; install mesa-utils-extra or disable virpipe")
	}
	identity, err := fileIdentity(server)
	if err != nil {
		return "", nil, fmt.Errorf("read virgl_test_server: %w", err)
	}
	socketPath := filepath.Join(RuntimeDir(), derivedVirpipeSock)
	command := []string{server, "--use-egl-surfaceless", "--socket-path=" + socketPath}
	signature := hashParts(identity, socketPath)
	return signature, command, nil
}

func agentSpec(cfg Config) (string, []string, error) {
	binary, err := ResolveAgentBinary(cfg)
	if err != nil {
		return "", nil, err
	}
	binaryIdentity, err := fileIdentity(binary)
	if err != nil {
		return "", nil, fmt.Errorf("read agent binary: %w", err)
	}
	pskPath, err := ExpandPath(cfg.Agent.PSKFile)
	if err != nil {
		return "", nil, fmt.Errorf("resolve PSK path: %w", err)
	}
	pskData, err := os.ReadFile(pskPath)
	if err != nil {
		return "", nil, fmt.Errorf("read agent PSK %s: %w", pskPath, err)
	}
	command, err := AgentCommand(cfg, binary)
	if err != nil {
		return "", nil, err
	}
	privilege, err := AgentPrivilege(cfg)
	if err != nil {
		return "", nil, err
	}
	signature := hashParts(
		strings.Join(command, "\x00"),
		binaryIdentity,
		pskPath,
		string(pskData),
		privilege,
	)
	return signature, command, nil
}

func pathReady(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}
