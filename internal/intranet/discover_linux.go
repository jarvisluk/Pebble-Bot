//go:build linux

package intranet

import (
	"bufio"
	"context"
	"os"
	"strconv"
	"strings"
)

type linuxProcInfo struct {
	pid  int
	comm string
}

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
		sc, first := bufio.NewScanner(f), true
		for sc.Scan() {
			if first {
				first = false
				continue
			}
			rem := sc.Bytes()
			var localAddr, state, inode []byte
			for idx := 0; idx <= 9; idx++ {
				var tok []byte
				tok, rem = nextProcField(rem)
				if len(tok) == 0 {
					state = nil
					break
				}
				switch idx {
				case 1:
					localAddr = tok
				case 3:
					state = tok
				case 9:
					inode = tok
				}
			}
			if len(state) != 2 || state[0] != '0' || state[1] != 'A' || len(inode) == 0 {
				continue
			}
			port, ok := parseProcNetLocalAddrBytes(localAddr)
			if !ok {
				continue
			}
			inodeStr := string(inode)
			entries = append(entries, struct {
				port  int
				inode string
			}{port: port, inode: inodeStr})
			if inodeStr != "0" {
				inodes[inodeStr] = port
			}
		}
		_ = f.Close()
	}
	if len(entries) == 0 {
		return nil
	}
	inodeProc, out := resolveLinuxInodeProcesses(inodes), make([]rawListeningPort, 0, len(entries))
	for _, e := range entries {
		info := inodeProc[e.inode]
		out = append(out, rawListeningPort{Port: e.port, Process: info.comm, PID: info.pid})
	}
	return out
}

func nextProcField(b []byte) (field, rest []byte) {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
		i++
	}
	start := i
	for i < len(b) && b[i] != ' ' && b[i] != '\t' {
		i++
	}
	return b[start:i], b[i:]
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func parseHexPort(raw []byte) (int, bool) {
	if len(raw) == 0 || len(raw) > 4 {
		return 0, false
	}
	var port uint32
	for i := 0; i < len(raw); i++ {
		n, ok := hexNibble(raw[i])
		if !ok {
			return 0, false
		}
		port = (port << 4) | uint32(n)
	}
	if port == 0 || port > 65535 {
		return 0, false
	}
	return int(port), true
}

func isAllowedProcNetIP(ipHexLen int, ipHex []byte) bool {
	if ipHexLen == 8 {
		var b [4]byte
		for i := 0; i < 4; i++ {
			hi, ok1 := hexNibble(ipHex[i*2])
			lo, ok2 := hexNibble(ipHex[i*2+1])
			if !ok1 || !ok2 {
				return false
			}
			b[i] = (hi << 4) | lo
		}
		// Little-endian IPv4: b[3].b[2].b[1].b[0]
		return b[3] == 127 || (b[0] == 0 && b[1] == 0 && b[2] == 0 && b[3] == 0)
	}
	if ipHexLen == 32 {
		var b [16]byte
		for i := 0; i < 16; i++ {
			hi, ok1 := hexNibble(ipHex[i*2])
			lo, ok2 := hexNibble(ipHex[i*2+1])
			if !ok1 || !ok2 {
				return false
			}
			b[i] = (hi << 4) | lo
		}
		var ip [16]byte
		for word := 0; word < 4; word++ {
			base := word * 4
			ip[base+0], ip[base+1], ip[base+2], ip[base+3] = b[base+3], b[base+2], b[base+1], b[base+0]
		}
		allZeroPrefix := true
		for i := 0; i < 10; i++ {
			if ip[i] != 0 {
				allZeroPrefix = false
				break
			}
		}
		if !allZeroPrefix {
			return false
		}
		// Unspecified (::) or loopback (::1)
		if ip[10] == 0 && ip[11] == 0 && ip[12] == 0 && ip[13] == 0 && ip[14] == 0 {
			return ip[15] == 0 || ip[15] == 1
		}
		// IPv4-mapped (::ffff:127.0.0.0/8 or ::ffff:0.0.0.0)
		if ip[10] == 0xff && ip[11] == 0xff {
			return ip[12] == 127 || (ip[12] == 0 && ip[13] == 0 && ip[14] == 0 && ip[15] == 0)
		}
		return false
	}
	return true
}

func parseProcNetLocalAddrBytes(raw []byte) (int, bool) {
	colon := -1
	for i := 0; i < len(raw); i++ {
		if raw[i] == ':' {
			if colon >= 0 {
				return 0, false
			}
			colon = i
		}
	}
	if colon < 0 {
		return 0, false
	}
	port, ok := parseHexPort(raw[colon+1:])
	if !ok {
		return 0, false
	}
	if !isAllowedProcNetIP(colon, raw[:colon]) {
		return 0, false
	}
	return port, true
}

func parseProcNetLocalAddr(raw string) (int, bool) {
	colon := strings.IndexByte(raw, ':')
	if colon < 0 || strings.IndexByte(raw[colon+1:], ':') >= 0 {
		return 0, false
	}
	portPart := raw[colon+1:]
	if len(portPart) == 0 || len(portPart) > 4 {
		return 0, false
	}
	var port uint32
	for i := 0; i < len(portPart); i++ {
		n, ok := hexNibble(portPart[i])
		if !ok {
			return 0, false
		}
		port = (port << 4) | uint32(n)
	}
	if port == 0 || port > 65535 {
		return 0, false
	}
	if ipLen := colon; ipLen == 8 {
		var b [4]byte
		for i := 0; i < 4; i++ {
			hi, ok1 := hexNibble(raw[i*2])
			lo, ok2 := hexNibble(raw[i*2+1])
			if !ok1 || !ok2 {
				return 0, false
			}
			b[i] = (hi << 4) | lo
		}
		if b[3] != 127 && (b[0] != 0 || b[1] != 0 || b[2] != 0 || b[3] != 0) {
			return 0, false
		}
	} else if ipLen == 32 {
		var b [16]byte
		for i := 0; i < 16; i++ {
			hi, ok1 := hexNibble(raw[i*2])
			lo, ok2 := hexNibble(raw[i*2+1])
			if !ok1 || !ok2 {
				return 0, false
			}
			b[i] = (hi << 4) | lo
		}
		var ip [16]byte
		for word := 0; word < 4; word++ {
			base := word * 4
			ip[base+0], ip[base+1], ip[base+2], ip[base+3] = b[base+3], b[base+2], b[base+1], b[base+0]
		}
		ok := true
		for i := 0; i < 10; i++ {
			if ip[i] != 0 {
				ok = false
				break
			}
		}
		if !ok {
			return 0, false
		}
		if ip[10] == 0 && ip[11] == 0 && ip[12] == 0 && ip[13] == 0 && ip[14] == 0 {
			if ip[15] != 0 && ip[15] != 1 {
				return 0, false
			}
		} else if ip[10] == 0xff && ip[11] == 0xff {
			if ip[12] != 127 && (ip[12] != 0 || ip[13] != 0 || ip[14] != 0 || ip[15] != 0) {
				return 0, false
			}
		} else {
			return 0, false
		}
	}
	return int(port), true
}

func resolveLinuxInodeProcesses(wanted map[string]int) map[string]linuxProcInfo {
	out := make(map[string]linuxProcInfo, len(wanted))
	if len(wanted) == 0 {
		return out
	}
	procFile, err := os.Open("/proc")
	if err != nil {
		return out
	}
	names, err := procFile.Readdirnames(-1)
	_ = procFile.Close()
	if err != nil {
		return out
	}
	var pathBuf [128]byte
	for _, name := range names {
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		fdDirLen := copy(pathBuf[:], "/proc/")
		fdDirLen += copy(pathBuf[fdDirLen:], name)
		fdDirLen += copy(pathBuf[fdDirLen:], "/fd")
		f, err := os.Open(string(pathBuf[:fdDirLen]))
		if err != nil {
			continue
		}
		fdNames, err := f.Readdirnames(-1)
		_ = f.Close()
		if err != nil {
			continue
		}
		pathBuf[fdDirLen] = '/'
		fdPrefixLen := fdDirLen + 1
		var comm string
		for _, fdName := range fdNames {
			n := fdPrefixLen + copy(pathBuf[fdPrefixLen:], fdName)
			target, err := os.Readlink(string(pathBuf[:n]))
			if err != nil || !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			inode := target[len("socket:[") : len(target)-1]
			if _, ok := wanted[inode]; !ok {
				continue
			}
			if comm == "" {
				commLen := copy(pathBuf[:], "/proc/")
				commLen += copy(pathBuf[commLen:], name)
				commLen += copy(pathBuf[commLen:], "/comm")
				b, _ := os.ReadFile(string(pathBuf[:commLen]))
				comm = strings.TrimSpace(string(b))
				// Restore fd prefix in pathBuf in case this PID has another matching socket.
				fdDirLen = copy(pathBuf[:], "/proc/")
				fdDirLen += copy(pathBuf[fdDirLen:], name)
				fdDirLen += copy(pathBuf[fdDirLen:], "/fd/")
				fdPrefixLen = fdDirLen
			}
			out[inode] = linuxProcInfo{pid: mustParsePID(name), comm: comm}
			if len(out) >= len(wanted) {
				return out
			}
		}
	}
	return out
}

func mustParsePID(s string) int {
	p, err := strconv.Atoi(s)
	if err != nil || p < 0 {
		return 0
	}
	return p
}
