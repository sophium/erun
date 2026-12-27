package sshknownhosts

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	"golang.org/x/crypto/ssh"
)

var userHomeDir = os.UserHomeDir

func DefaultKnownHostsPath() (string, error) {
	homeDir, err := userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(homeDir, ".ssh", "known_hosts"), nil
}

func UpsertDefaultKnownHost(alias, host string, port int) (string, error) {
	path, err := DefaultKnownHostsPath()
	if err != nil {
		return "", err
	}
	return path, UpsertKnownHost(path, alias, host, port)
}

func UpsertKnownHost(path, alias, host string, port int) error {
	path = filepath.Clean(strings.TrimSpace(path))
	alias = strings.TrimSpace(alias)
	host = strings.TrimSpace(host)
	if path == "" {
		return fmt.Errorf("known_hosts path is required")
	}
	if alias == "" {
		return fmt.Errorf("known_hosts alias is required")
	}
	if host == "" {
		return fmt.Errorf("known_hosts host is required")
	}
	if port <= 0 {
		return fmt.Errorf("known_hosts port is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	scannedLines, err := scanHostKeys(host, port)
	if err != nil {
		return err
	}
	updated := upsertKnownHostsContent(string(data), alias, hostPortToken(host, port), scannedLines)
	return os.WriteFile(path, []byte(updated), 0o600)
}

func scanHostKeys(host string, port int) ([]string, error) {
	if core.HasBinaryOverride("ssh-keyscan") {
		cmd := core.Command("ssh-keyscan", "-p", fmt.Sprintf("%d", port), host)
		stdout := new(bytes.Buffer)
		stderr := new(bytes.Buffer)
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		err := cmd.Run()
		return parseHostKeyScanOutput(stdout.String(), stderr.String(), err)
	}

	address := net.JoinHostPort(host, strconv.Itoa(port))
	var lines []string
	var failures []error
	// Stop at the server key callback, before attempting authentication.
	for _, group := range [][]string{{ssh.KeyAlgoED25519}, {ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521}, {ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}} {
		conn, err := net.DialTimeout("tcp", address, 5*time.Second)
		if err != nil {
			failures = append(failures, err)
			break
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		var key ssh.PublicKey
		cfg := ssh.ClientConfig{HostKeyAlgorithms: group, HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error { key = k; return errors.New("host key collected") }}
		_, _, _, err = ssh.NewClientConn(conn, address, &cfg)
		_ = conn.Close()
		if key != nil {
			lines = append(lines, hostPortToken(host, port)+" "+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))))
		} else {
			failures = append(failures, err)
		}
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("scan ssh host key: %w", errors.Join(failures...))
	}
	return lines, nil
}

// parseHostKeyScanOutput extracts host key lines from ssh-keyscan stdout only, keeping
// lines with a known key type; diagnostics would otherwise pass as keys.
func parseHostKeyScanOutput(stdout, stderr string, cmdErr error) ([]string, error) {
	lines := make([]string, 0, 3)
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !isHostKeyLine(line) {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = strings.TrimSpace(stdout)
		}
		if cmdErr != nil {
			return nil, fmt.Errorf("scan ssh host key: %w: %s", cmdErr, detail)
		}
		if detail != "" {
			return nil, fmt.Errorf("scan ssh host key: no host keys returned: %s", detail)
		}
		return nil, fmt.Errorf("scan ssh host key: no host keys returned")
	}
	return lines, nil
}

// isHostKeyLine reports whether line is a "host keytype key" entry.
func isHostKeyLine(line string) bool {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return false
	}
	return isKnownHostKeyType(fields[1])
}

func isKnownHostKeyType(keyType string) bool {
	switch keyType {
	case "ssh-rsa", "ssh-dss", "ssh-ed25519":
		return true
	}
	return strings.HasPrefix(keyType, "ecdsa-sha2-") || strings.HasPrefix(keyType, "sk-")
}

func upsertKnownHostsContent(existing, alias, hostToken string, scannedLines []string) string {
	lines := splitKnownHostsLines(existing)
	filtered := make([]string, 0, len(lines)+(len(scannedLines)*2))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		first, _, _ := strings.Cut(trimmed, " ")
		if first == alias || first == hostToken {
			continue
		}
		filtered = append(filtered, line)
	}

	for _, line := range scannedLines {
		_, rest, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		filtered = append(filtered, hostToken+" "+rest)
		filtered = append(filtered, alias+" "+rest)
	}

	return strings.TrimRight(strings.Join(filtered, "\n"), "\n") + "\n"
}

func splitKnownHostsLines(content string) []string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.TrimRight(content, "\n")
	if content == "" {
		return nil
	}
	return strings.Split(content, "\n")
}

func hostPortToken(host string, port int) string {
	return fmt.Sprintf("[%s]:%d", strings.TrimSpace(host), port)
}
