package mesh

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultListenPort    = 4433
	defaultPortStateFile = "mesh-port"
)

func ListenPersistentUDP(stateDir, explicitAddr string) (net.PacketConn, error) {
	return ListenPersistentUDPPreferred(stateDir, explicitAddr, 0)
}

func ListenPersistentUDPPreferred(stateDir, explicitAddr string, preferredPort int) (net.PacketConn, error) {
	addr := strings.TrimSpace(explicitAddr)
	if addr != "" {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return nil, fmt.Errorf("listen mesh udp %q: %w", addr, err)
		}
		return pc, nil
	}
	dir := strings.TrimSpace(stateDir)
	if dir == "" {
		pc, err := net.ListenPacket("udp", ":0")
		if err != nil {
			return nil, fmt.Errorf("listen mesh udp %q: %w", ":0", err)
		}
		return pc, nil
	}
	portPath := filepath.Join(dir, defaultPortStateFile)
	savedPort := readSavedMeshPort(portPath)
	candidates := make([]int, 0, 4)
	addCandidate := func(p int) {
		if p < 0 || p > 65535 || p == 3789 {
			return
		}
		for _, c := range candidates {
			if c == p {
				return
			}
		}
		candidates = append(candidates, p)
	}
	if preferredPort >= 1024 {
		addCandidate(preferredPort)
	}
	if savedPort > 0 {
		addCandidate(savedPort)
	}
	addCandidate(DefaultListenPort)
	addCandidate(0)
	var lastErr error
	for _, port := range candidates {
		bindAddr := fmt.Sprintf(":%d", port)
		pc, err := net.ListenPacket("udp", bindAddr)
		if err != nil {
			lastErr = err
			continue
		}
		if ua, ok := pc.LocalAddr().(*net.UDPAddr); ok && ua != nil && ua.Port > 0 && ua.Port != savedPort {
			writeSavedMeshPort(portPath, ua.Port)
		}
		return pc, nil
	}
	return nil, fmt.Errorf("listen mesh udp: %w", lastErr)
}

func readSavedMeshPort(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}

func writeSavedMeshPort(path string, port int) {
	if port <= 0 || port > 65535 {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".mesh-port-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(strconv.Itoa(port) + "\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
	}
}
