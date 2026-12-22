//go:build windows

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

	"github.com/jarvisluk/pebble-kit/procutil"
)

func listOSListeningPorts(ctx context.Context) []rawListeningPort {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cctx, "netstat", "-ano", "-p", "tcp")
	procutil.HideWindowNoConsole(cmd)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	var res []rawListeningPort
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		if !strings.EqualFold(fields[0], "TCP") || !strings.EqualFold(fields[3], "LISTENING") {
			continue
		}
		host, portStr, err := net.SplitHostPort(fields[1])
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || !IsValidPort(port) {
			continue
		}
		if h := strings.Trim(strings.TrimSpace(host), "[]"); h != "0.0.0.0" && h != "::" && h != "127.0.0.1" && h != "::1" {
			if ip := net.ParseIP(h); ip == nil || (!ip.IsLoopback() && !ip.IsUnspecified()) {
				continue
			}
		}
		res = append(res, rawListeningPort{Port: port})
	}
	return res
}
