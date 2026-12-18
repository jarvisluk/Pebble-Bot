package intranet

import (
	"bytes"
	"context"
	"html"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type DiscoveredService struct {
	Port    int    `json:"port"`
	Title   string `json:"title,omitempty"`
	Process string `json:"process,omitempty"`
	Scheme  string `json:"scheme"`
}
type rawListeningPort struct {
	Port    int
	Process string
}

var defaultBlockedSystemPorts = map[int]bool{22: true, 25: true, 53: true, 88: true, 110: true, 111: true, 135: true, 139: true, 143: true, 389: true, 445: true, 631: true, 993: true, 995: true, 1433: true, 1521: true, 2049: true, 3306: true, 3389: true, 5432: true, 5900: true, 6379: true, 11211: true, 27017: true}
var ignoredProcessNames = map[string]bool{"pebble": true, "bot-hub": true, "bot-hub-desktop": true, "llama-server": true, "rapportd": true, "controlcenter": true, "airplayxpchelper": true, "mdnsresponder": true, "launchd": true, "systemuiserver": true, "sharingd": true, "wifiagent": true, " cupsd": true, "cupsd": true, "sshd": true, "postgres": true, "mysqld": true, "mariadbd": true, "redis-server": true, "mongod": true, " tailscaled": true, "tailscaled": true}

func IsNoisePortOrProcess(port int, proc string) bool {
	if !IsValidPort(port) {
		return true
	}
	if defaultBlockedSystemPorts[port] {
		return true
	}
	clean := strings.TrimSpace(proc)
	if clean == "" {
		return false
	}
	for i := 0; i < len(clean); i++ {
		if clean[i] >= 'A' && clean[i] <= 'Z' {
			clean = strings.ToLower(clean)
			break
		}
	}
	if ignoredProcessNames[clean] {
		return true
	}
	return (port == 5000 || port == 7000) && (clean == "controlcenter" || clean == "airplayxpchelper")
}

type inflightIntranetScan struct {
	done chan struct{}
	res  []DiscoveredService
}

type Scanner struct {
	mu          sync.Mutex
	cached      []DiscoveredService
	cachedUntil time.Time
	cacheTTL    time.Duration
	inflight    *inflightIntranetScan
	ExcludeFn   func(port int) bool
}

func NewScanner(excludeFn func(port int) bool) *Scanner {
	return &Scanner{cacheTTL: 2500 * time.Millisecond, ExcludeFn: excludeFn}
}
func (s *Scanner) Invalidate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cachedUntil = time.Time{}
	s.mu.Unlock()
}
func (s *Scanner) Scan(ctx context.Context, force bool) []DiscoveredService {
	if s == nil || ctx.Err() != nil {
		return nil
	}
	now := time.Now()
	s.mu.Lock()
	if !force && now.Before(s.cachedUntil) {
		out := append([]DiscoveredService(nil), s.cached...)
		s.mu.Unlock()
		return out
	}
	if !force && s.inflight != nil {
		inf := s.inflight
		s.mu.Unlock()
		select {
		case <-inf.done:
			return append([]DiscoveredService(nil), inf.res...)
		case <-ctx.Done():
			return nil
		}
	}
	inf := &inflightIntranetScan{done: make(chan struct{})}
	s.inflight = inf
	s.mu.Unlock()

	scanCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := s.scanOnce(scanCtx)

	s.mu.Lock()
	inf.res = out
	s.cached = append([]DiscoveredService(nil), out...)
	s.cachedUntil = time.Now().Add(s.cacheTTL)
	if s.inflight == inf {
		s.inflight = nil
	}
	close(inf.done)
	s.mu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	return out
}

func (s *Scanner) scanOnce(ctx context.Context) []DiscoveredService {
	raw := listOSListeningPorts(ctx)
	if len(raw) == 0 {
		return nil
	}
	byPort := make(map[int]string, len(raw))
	for _, item := range raw {
		if IsNoisePortOrProcess(item.Port, item.Process) {
			continue
		}
		if s.ExcludeFn != nil && s.ExcludeFn(item.Port) {
			continue
		}
		if existing, ok := byPort[item.Port]; !ok || (existing == "" && item.Process != "") {
			byPort[item.Port] = strings.TrimSpace(item.Process)
		}
	}
	ports := make([]int, 0, len(byPort))
	for p := range byPort {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	if len(ports) > 32 {
		ports = ports[:32]
	}
	type probeRes struct {
		svc DiscoveredService
		ok  bool
	}
	results, sem := make([]probeRes, len(ports)), make(chan struct{}, 10)
	var wg sync.WaitGroup
	for i, p := range ports {
		wg.Add(1)
		go func(idx, port int, proc string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			title, isHTTP := ProbeLocalHTTPPort(ctx, port)
			if !isHTTP {
				return
			}
			results[idx] = probeRes{ok: true, svc: DiscoveredService{Port: port, Title: title, Process: proc, Scheme: "http"}}
		}(i, p, byPort[p])
	}
	wg.Wait()
	out := make([]DiscoveredService, 0, len(ports))
	for _, r := range results {
		if r.ok {
			out = append(out, r.svc)
		}
	}
	return out
}

var httpProbeBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 24*1024)
		return &b
	},
}

func containsFoldASCII(haystack []byte, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 || len(haystack) < n {
		return false
	}
	limit := len(haystack) - n
	first := lowerNeedle[0]
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			ch := haystack[i+j]
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			if ch != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func httpProbeHeadersAllowEarlyExit(headers []byte) bool {
	// Early-exit once headers are complete if response has no HTML title to wait for:
	// e.g. 204/304/3xx redirects, Content-Length: 0, or non-HTML Content-Type.
	if idx := bytes.IndexByte(headers, '\n'); idx > 0 {
		statusLine := headers[:idx]
		if bytes.Contains(statusLine, []byte(" 204 ")) ||
			bytes.Contains(statusLine, []byte(" 304 ")) ||
			bytes.Contains(statusLine, []byte(" 301 ")) ||
			bytes.Contains(statusLine, []byte(" 302 ")) ||
			bytes.Contains(statusLine, []byte(" 307 ")) ||
			bytes.Contains(statusLine, []byte(" 308 ")) {
			return true
		}
	}
	if containsFoldASCII(headers, "content-length: 0\r\n") || containsFoldASCII(headers, "content-length: 0\n") {
		return true
	}
	if containsFoldASCII(headers, "content-type:") {
		if !containsFoldASCII(headers, "text/html") && !containsFoldASCII(headers, "application/xhtml") {
			return true
		}
	}
	return false
}

func ProbeLocalHTTPPort(ctx context.Context, port int) (string, bool) {
	pctx, cancel := context.WithTimeout(ctx, 220*time.Millisecond)
	defer cancel()
	conn, err := DialLocalLoopback(pctx, port)
	if err != nil {
		return "", false
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(220 * time.Millisecond))
	var reqBuf [192]byte
	req := append(reqBuf[:0], "GET / HTTP/1.1\r\nHost: localhost:"...)
	req = strconv.AppendInt(req, int64(port), 10)
	req = append(req, "\r\nUser-Agent: Pebble-Intranet/1.0\r\nAccept: text/html,application/xhtml+xml,*/*\r\nConnection: close\r\n\r\n"...)
	if _, err := conn.Write(req); err != nil {
		return "", false
	}
	bp := httpProbeBufPool.Get().(*[]byte)
	defer httpProbeBufPool.Put(bp)
	buf := *bp
	total := 0
	headerEnd := -1
	for total < len(buf) {
		n, rerr := conn.Read(buf[total:])
		if n > 0 {
			total += n
			if total >= 7 && !bytes.HasPrefix(buf[:total], []byte("HTTP/1.")) {
				return "", false
			}
			if headerEnd < 0 {
				if idx := bytes.Index(buf[:total], []byte("\r\n\r\n")); idx >= 0 {
					headerEnd = idx + 4
					if httpProbeHeadersAllowEarlyExit(buf[:headerEnd]) {
						break
					}
				}
			}
			if headerEnd >= 0 {
				body := buf[headerEnd:total]
				if containsFoldASCII(body, "</title>") || containsFoldASCII(body, "</head>") {
					break
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	if total < 8 || !bytes.HasPrefix(buf[:total], []byte("HTTP/1.")) {
		return "", false
	}
	return ExtractHTMLTitle(buf[:total]), true
}
func indexFoldASCII(haystack []byte, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 || len(haystack) < n {
		return -1
	}
	first := lowerNeedle[0]
	// Fast path: when first byte is non-letter (like '<'), jump with SIMD bytes.IndexByte.
	if first < 'a' || first > 'z' {
		for offset := 0; offset <= len(haystack)-n; {
			idx := bytes.IndexByte(haystack[offset:len(haystack)-n+1], first)
			if idx < 0 {
				return -1
			}
			pos := offset + idx
			match := true
			for j := 1; j < n; j++ {
				ch := haystack[pos+j]
				if ch >= 'A' && ch <= 'Z' {
					ch += 'a' - 'A'
				}
				if ch != lowerNeedle[j] {
					match = false
					break
				}
			}
			if match {
				return pos
			}
			offset = pos + 1
		}
		return -1
	}
	limit := len(haystack) - n
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			ch := haystack[i+j]
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			if ch != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func ExtractHTMLTitle(raw []byte) string {
	openIdx := indexFoldASCII(raw, "<title")
	if openIdx < 0 {
		return ""
	}
	afterOpen := raw[openIdx+len("<title"):]
	gtIdx := bytes.IndexByte(afterOpen, '>')
	if gtIdx < 0 {
		return ""
	}
	contentStart := afterOpen[gtIdx+1:]
	closeIdx := indexFoldASCII(contentStart, "</title>")
	if closeIdx < 0 {
		return ""
	}
	titleBytes := contentStart[:closeIdx]
	var s string
	if bytes.IndexByte(titleBytes, '&') >= 0 {
		s = html.UnescapeString(string(titleBytes))
	} else {
		s = string(titleBytes)
	}
	// Collapse all whitespace runs into single spaces without allocating a []string slice.
	var b strings.Builder
	b.Grow(min(len(s), 80))
	inSpace := true
	runeCount := 0
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v' {
			inSpace = true
			continue
		}
		if inSpace && b.Len() > 0 {
			if runeCount >= 71 {
				return b.String() + "…"
			}
			b.WriteByte(' ')
			runeCount++
		}
		inSpace = false
		if runeCount >= 72 {
			// Already exceeded 72 runes; trim last rune and add ellipsis.
			out := []rune(b.String())
			return string(out[:71]) + "…"
		}
		b.WriteRune(r)
		runeCount++
	}
	return b.String()
}
