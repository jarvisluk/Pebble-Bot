//go:build darwin

package intranet

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os/exec"
	"strconv"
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
	var res []rawListeningPort
	var curProc string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curProc = ""
		case 'c':
			curProc = unescapeLsofCommand(line[1:])
		case 'n':
			addr := line[1:]
			host, portStr, err := splitHostPortLoose(addr)
			if err != nil {
				continue
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || !IsValidPort(port) {
				continue
			}
			if !isLocalReachableBindHost(host) {
				continue
			}
			res = append(res, rawListeningPort{
				Port:    port,
				Process: curProc,
			})
		}
	}
	return res
}

func unescapeLsofCommand(s string) string {
	return strings.ReplaceAll(s, "\\x20", " ")
}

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
