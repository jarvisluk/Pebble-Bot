//go:build linux

package intranet

import (
	"bufio"
	"context"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func listOSListeningPorts(_ context.Context) []rawListeningPort {
	inodes := make(map[string]int)
	var entries []struct {
		port  int
		inode string
	}
	for _, procFile := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(procFile)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		first := true
		for sc.Scan() {
			if first {
				first = false
				continue
			}
			fields := strings.Fields(sc.Text())
			if len(fields) < 10 {
				continue
			}
			if fields[3] != "0A" {
				continue
			}
			port, ok := parseProcNetLocalAddr(fields[1])
			if !ok {
				continue
			}
			inode := fields[9]
			entries = append(entries, struct {
				port  int
				inode string
			}{port: port, inode: inode})
			if inode != "0" && inode != "" {
				inodes[inode] = port
			}
		}
		_ = f.Close()
	}
	if len(entries) == 0 {
		return nil
	}
	inodeProc := resolveLinuxInodeProcesses(inodes)
	out := make([]rawListeningPort, 0, len(entries))
	for _, e := range entries {
		out = append(out, rawListeningPort{
			Port:    e.port,
			Process: inodeProc[e.inode],
		})
	}
	return out
}

func parseProcNetLocalAddr(raw string) (int, bool) {
	parts := strings.Split(raw, ":")
	if len(parts) != 2 {
		return 0, false
	}
	port64, err := strconv.ParseUint(parts[1], 16, 16)
	if err != nil || port64 == 0 {
		return 0, false
	}
	ipHex := parts[0]
	if len(ipHex) == 8 {
		b, err := hex.DecodeString(ipHex)
		if err != nil || len(b) != 4 {
			return 0, false
		}
		ip := net.IPv4(b[3], b[2], b[1], b[0])
		if !ip.IsLoopback() && !ip.IsUnspecified() {
			return 0, false
		}
	} else if len(ipHex) == 32 {
		b, err := hex.DecodeString(ipHex)
		if err != nil || len(b) != 16 {
			return 0, false
		}
		ip := make(net.IP, 16)
		for word := 0; word < 4; word++ {
			base := word * 4
			ip[base+0] = b[base+3]
			ip[base+1] = b[base+2]
			ip[base+2] = b[base+1]
			ip[base+3] = b[base+0]
		}
		if !ip.IsLoopback() && !ip.IsUnspecified() {
			return 0, false
		}
	}
	return int(port64), true
}

func resolveLinuxInodeProcesses(wanted map[string]int) map[string]string {
	out := make(map[string]string)
	if len(wanted) == 0 {
		return out
	}
	procEntries, err := os.ReadDir("/proc")
	if err != nil {
		return out
	}
	for _, pe := range procEntries {
		if !pe.IsDir() {
			continue
		}
		name := pe.Name()
		if name[0] < '0' || name[0] > '9' {
			continue
		}
		fdDir := filepath.Join("/proc", name, "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		var comm string
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil || !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			inode := target[len("socket:[") : len(target)-1]
			if _, ok := wanted[inode]; !ok {
				continue
			}
			if comm == "" {
				b, _ := os.ReadFile(filepath.Join("/proc", name, "comm"))
				comm = strings.TrimSpace(string(b))
			}
			out[inode] = comm
			if len(out) >= len(wanted) {
				return out
			}
		}
	}
	return out
}
