package intranet

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"io"
	"net"
	"strconv"
	"strings"
)

func parseWindowsNetstatOutput(out []byte) []rawListeningPort {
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
		var pid int
		if len(fields) >= 5 {
			if p, err := strconv.Atoi(strings.TrimSpace(fields[4])); err == nil && p > 0 {
				pid = p
			}
		}
		res = append(res, rawListeningPort{Port: port, PID: pid})
	}
	return res
}

func parseWindowsTasklistCSV(out []byte) map[int]string {
	res := make(map[int]string)
	r := csv.NewReader(bytes.NewReader(out))
	r.FieldsPerRecord = -1
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(rec) < 2 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(rec[1]))
		if err != nil || pid <= 0 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		if name == "" {
			continue
		}
		if len(name) > 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
			name = name[:len(name)-4]
		}
		res[pid] = name
	}
	return res
}
