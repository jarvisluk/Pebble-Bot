//go:build darwin

package intranet

import (
	"bytes"
	"context"
	"net"
	"os/exec"
	"strings"
	"time"
)

func listOSListeningPorts(ctx context.Context) []rawListeningPort {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cctx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn")
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	return parseLsofListenOutput(out)
}
func parseLsofListenOutput(out []byte) []rawListeningPort {
	res := make([]rawListeningPort, 0, 16)
	var curProc string
	var curPID int
	for len(out) > 0 {
		var rawLine []byte
		if idx := bytes.IndexByte(out, '\n'); idx >= 0 {
			rawLine, out = out[:idx], out[idx+1:]
		} else {
			rawLine, out = out, nil
		}
		line := bytes.TrimSpace(rawLine)
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curProc = ""
			curPID = 0
			for _, c := range line[1:] {
				if c < '0' || c > '9' {
					curPID = 0
					break
				}
				curPID = curPID*10 + int(c-'0')
			}
		case 'c':
			cmdBytes := line[1:]
			if bytes.Contains(cmdBytes, []byte("\\x20")) {
				curProc = strings.ReplaceAll(string(cmdBytes), "\\x20", " ")
			} else {
				curProc = string(cmdBytes)
			}
		case 'n':
			addr := line[1:]
			if idx := bytes.LastIndex(addr, []byte("->")); idx >= 0 {
				addr = addr[:idx]
			}
			colon := bytes.LastIndexByte(addr, ':')
			if colon < 0 || colon+1 >= len(addr) {
				continue
			}
			portBytes := addr[colon+1:]
			port := 0
			validPort := true
			for _, c := range portBytes {
				if c < '0' || c > '9' {
					validPort = false
					break
				}
				port = port*10 + int(c-'0')
			}
			if !validPort || !IsValidPort(port) {
				continue
			}
			hostBytes := addr[:colon]
			if !isLocalReachableBindHostBytes(hostBytes) {
				continue
			}
			res = append(res, rawListeningPort{Port: port, Process: curProc, PID: curPID})
		}
	}
	return res
}
func isLocalReachableBindHostBytes(host []byte) bool {
	h := bytes.Trim(bytes.TrimSpace(host), "[]")
	if len(h) == 0 || (len(h) == 1 && h[0] == '*') {
		return true
	}
	if bytes.Equal(h, []byte("127.0.0.1")) || bytes.Equal(h, []byte("::1")) || bytes.Equal(h, []byte("0.0.0.0")) || bytes.Equal(h, []byte("::")) || bytes.EqualFold(h, []byte("localhost")) {
		return true
	}
	ip := net.ParseIP(string(h))
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
func unescapeLsofCommand(s string) string { return strings.ReplaceAll(s, "\\x20", " ") }
func splitHostPortLoose(addr string) (string, string, error) {
	if idx := strings.LastIndex(addr, "->"); idx >= 0 {
		addr = addr[:idx]
	}
	if addr != "" && addr[0] == '*' && strings.HasPrefix(addr, "*:") {
		return "*", addr[2:], nil
	}
	return net.SplitHostPort(addr)
}
func isLocalReachableBindHost(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if h == "" || h == "*" || h == "0.0.0.0" || h == "::" || strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
