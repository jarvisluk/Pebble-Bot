package intranet

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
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
	PID     int
}

type discoveredCandidate struct {
	svc         DiscoveredService
	pid         int
	fingerprint string
}

var defaultBlockedSystemPorts = map[int]bool{22: true, 25: true, 53: true, 88: true, 110: true, 111: true, 135: true, 139: true, 143: true, 389: true, 445: true, 631: true, 993: true, 995: true, 1433: true, 1521: true, 2049: true, 3306: true, 3389: true, 5432: true, 5900: true, 6379: true, 11211: true, 27017: true}
var ignoredProcessNames = map[string]bool{
	"pebble":                true,
	"bot-hub":               true,
	"bot-hub-desktop":       true,
	"llama-server":          true,
	"rapportd":              true,
	"controlcenter":         true,
	"airplayxpchelper":      true,
	"mdnsresponder":         true,
	"launchd":               true,
	"systemuiserver":        true,
	"sharingd":              true,
	"wifiagent":             true,
	"cupsd":                 true,
	"sshd":                  true,
	"postgres":              true,
	"mysqld":                true,
	"mariadbd":              true,
	"redis-server":          true,
	"mongod":                true,
	"tailscaled":            true,
	"pebbleremotedesktop":   true,
	"pebblerem":             true,
	"pebble-remote-desktop": true,
	"pebble-re":             true,
	"language_server":       true,
	"language_":             true,
	"agy":                   true,
	"cloudflared":           true,
	"cloudflar":             true,
	"clash-verge":           true,
	"clash-ver":             true,
	"apfel":                 true,
	"figma_agent":           true,
	"figma_age":             true,
}

var ignoredProcessPrefixes = []string{
	"pebblerem",
	"pebble-re",
	"language_",
	"cloudflar",
	"clash-ver",
	"figma_age",
}

func normalizeProcessName(proc string) string {
	clean := strings.TrimSpace(proc)
	if clean == "" {
		return ""
	}
	clean = strings.ToLower(clean)
	clean = strings.TrimSuffix(clean, ".exe")
	return clean
}

func IsNoisePortOrProcess(port int, proc string) bool {
	if !IsValidPort(port) {
		return true
	}
	if defaultBlockedSystemPorts[port] {
		return true
	}
	clean := normalizeProcessName(proc)
	if clean == "" {
		return false
	}
	if ignoredProcessNames[clean] {
		return true
	}
	for _, prefix := range ignoredProcessPrefixes {
		if strings.HasPrefix(clean, prefix) {
			return true
		}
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

func dedupeDiscoveredByPID(candidates []discoveredCandidate) []DiscoveredService {
	if len(candidates) == 0 {
		return nil
	}
	sorted := make([]discoveredCandidate, len(candidates))
	copy(sorted, candidates)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].svc.Port < sorted[j].svc.Port
	})

	pidHasTitle := make(map[int]bool)
	for _, c := range sorted {
		if c.pid > 0 && strings.TrimSpace(c.svc.Title) != "" {
			pidHasTitle[c.pid] = true
		}
	}

	seenPIDFP := make(map[int]map[string]bool)
	out := make([]DiscoveredService, 0, len(sorted))
	for _, c := range sorted {
		if c.pid <= 0 {
			out = append(out, c.svc)
			continue
		}
		trimmedTitle := strings.TrimSpace(c.svc.Title)
		if trimmedTitle == "" && pidHasTitle[c.pid] {
			continue
		}
		fp := c.fingerprint
		if fp == "" && trimmedTitle != "" {
			fp = "title:" + strings.ToLower(trimmedTitle)
		}
		if fp != "" {
			fps := seenPIDFP[c.pid]
			if fps == nil {
				fps = make(map[string]bool)
				seenPIDFP[c.pid] = fps
			}
			if fps[fp] {
				continue
			}
			fps[fp] = true
		}
		out = append(out, c.svc)
	}
	return out
}

func (s *Scanner) scanOnce(ctx context.Context) []DiscoveredService {
	raw := listOSListeningPorts(ctx)
	if len(raw) == 0 {
		return nil
	}
	byPort := make(map[int]rawListeningPort, len(raw))
	for _, item := range raw {
		if IsNoisePortOrProcess(item.Port, item.Process) {
			continue
		}
		if s.ExcludeFn != nil && s.ExcludeFn(item.Port) {
			continue
		}
		proc := strings.TrimSpace(item.Process)
		existing, ok := byPort[item.Port]
		if !ok {
			byPort[item.Port] = rawListeningPort{Port: item.Port, Process: proc, PID: item.PID}
			continue
		}
		if existing.Process == "" && proc != "" {
			existing.Process = proc
		}
		if existing.PID <= 0 && item.PID > 0 {
			existing.PID = item.PID
		}
		byPort[item.Port] = existing
	}
	ports := make([]int, 0, len(byPort))
	for p := range byPort {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	if len(ports) > 64 {
		ports = ports[:64]
	}
	type probeRes struct {
		cand discoveredCandidate
		ok   bool
	}
	results, sem := make([]probeRes, len(ports)), make(chan struct{}, 10)
	var wg sync.WaitGroup
	for i, p := range ports {
		wg.Add(1)
		entry := byPort[p]
		go func(idx int, e rawListeningPort) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			title, fp, isHTTP := probeLocalHTTPPort(ctx, e.Port)
			if !isHTTP {
				return
			}
			results[idx] = probeRes{
				ok: true,
				cand: discoveredCandidate{
					svc:         DiscoveredService{Port: e.Port, Title: title, Process: e.Process, Scheme: "http"},
					pid:         e.PID,
					fingerprint: fp,
				},
			}
		}(i, entry)
	}
	wg.Wait()
	candidates := make([]discoveredCandidate, 0, len(ports))
	for _, r := range results {
		if r.ok {
			candidates = append(candidates, r.cand)
		}
	}
	return dedupeDiscoveredByPID(candidates)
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

func parseHTTPStatusCode(headers []byte) (int, bool) {
	if !bytes.HasPrefix(headers, []byte("HTTP/1.")) {
		return 0, false
	}
	line := headers
	if idx := bytes.IndexByte(headers, '\n'); idx >= 0 {
		line = headers[:idx]
	}
	sp := bytes.IndexByte(line, ' ')
	if sp < 0 {
		return 0, false
	}
	rest := bytes.TrimLeft(line[sp+1:], " ")
	if len(rest) < 3 {
		return 0, false
	}
	if rest[0] < '0' || rest[0] > '9' || rest[1] < '0' || rest[1] > '9' || rest[2] < '0' || rest[2] > '9' {
		return 0, false
	}
	code := int(rest[0]-'0')*100 + int(rest[1]-'0')*10 + int(rest[2]-'0')
	return code, true
}

func extractHeaderValueFold(headers []byte, lowerName string) (string, bool) {
	rem := headers
	// Skip status line.
	if idx := bytes.IndexByte(rem, '\n'); idx >= 0 {
		rem = rem[idx+1:]
	} else {
		return "", false
	}
	for len(rem) > 0 {
		var line []byte
		if idx := bytes.IndexByte(rem, '\n'); idx >= 0 {
			line, rem = rem[:idx], rem[idx+1:]
		} else {
			line, rem = rem, nil
		}
		line = bytes.TrimRight(line, "\r")
		if len(line) == 0 {
			break
		}
		colon := bytes.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		name := bytes.TrimSpace(line[:colon])
		if len(name) != len(lowerName) {
			continue
		}
		match := true
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != lowerName[i] {
				match = false
				break
			}
		}
		if match {
			return string(bytes.TrimSpace(line[colon+1:])), true
		}
	}
	return "", false
}

func isRedirectStatus(code int) bool {
	switch code {
	case 301, 302, 303, 307, 308:
		return true
	default:
		return false
	}
}

func httpProbeHeadersAllowEarlyExit(headers []byte) bool {
	// Early-exit once headers are complete if response has no HTML title to wait for:
	// e.g. 204/304/3xx redirects, 4xx/5xx errors, Content-Length: 0, or non-HTML Content-Type.
	if code, ok := parseHTTPStatusCode(headers); ok {
		if code == 204 || code == 304 || isRedirectStatus(code) || code >= 400 || code < 200 {
			return true
		}
	}
	if cl, ok := extractHeaderValueFold(headers, "content-length"); ok && cl == "0" {
		return true
	}
	if ct, ok := extractHeaderValueFold(headers, "content-type"); ok {
		lowerCT := strings.ToLower(ct)
		if !strings.Contains(lowerCT, "text/html") && !strings.Contains(lowerCT, "application/xhtml") {
			return true
		}
	}
	return false
}

func evaluateHTTPProbeResponse(raw []byte) (title string, fingerprint string, ok bool) {
	if len(raw) < 8 || !bytes.HasPrefix(raw, []byte("HTTP/1.")) {
		return "", "", false
	}
	headerEnd := bytes.Index(raw, []byte("\r\n\r\n"))
	headers := raw
	var body []byte
	if headerEnd >= 0 {
		headers = raw[:headerEnd+4]
		body = raw[headerEnd+4:]
	}
	code, hasCode := parseHTTPStatusCode(headers)
	if !hasCode {
		return "", "", false
	}

	if isRedirectStatus(code) {
		loc, hasLoc := extractHeaderValueFold(headers, "location")
		loc = strings.TrimSpace(loc)
		if !hasLoc || loc == "" {
			return "", "", false
		}
		return "", "redir:" + strings.ToLower(loc), true
	}

	if code < 200 || code >= 300 || code == 204 {
		return "", "", false
	}

	ct, hasCT := extractHeaderValueFold(headers, "content-type")
	if hasCT {
		lowerCT := strings.ToLower(ct)
		if !strings.Contains(lowerCT, "text/html") && !strings.Contains(lowerCT, "application/xhtml") {
			return "", "", false
		}
	} else {
		if code != 200 {
			return "", "", false
		}
		sniff := body
		if len(sniff) > 512 {
			sniff = sniff[:512]
		}
		if !containsFoldASCII(sniff, "<!doctype html") && !containsFoldASCII(sniff, "<html") {
			return "", "", false
		}
	}

	if cl, hasCL := extractHeaderValueFold(headers, "content-length"); hasCL && cl == "0" && len(body) == 0 {
		return "", "", false
	}

	title = ExtractHTMLTitle(body)
	if strings.EqualFold(title, "Error") && containsFoldASCII(body, "cannot get /") {
		return "", "", false
	}

	if title != "" {
		fingerprint = "title:" + strings.ToLower(strings.TrimSpace(title))
	} else if len(body) > 0 {
		h := fnv.New64a()
		sample := body
		if len(sample) > 2048 {
			sample = sample[:2048]
		}
		_, _ = h.Write(sample)
		fingerprint = fmt.Sprintf("body:%016x", h.Sum64())
	}
	return title, fingerprint, true
}

func ProbeLocalHTTPPort(ctx context.Context, port int) (string, bool) {
	title, _, ok := probeLocalHTTPPort(ctx, port)
	return title, ok
}

func probeLocalHTTPPort(ctx context.Context, port int) (string, string, bool) {
	pctx, cancel := context.WithTimeout(ctx, 220*time.Millisecond)
	defer cancel()
	conn, err := DialLocalLoopback(pctx, port)
	if err != nil {
		return "", "", false
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(220 * time.Millisecond))
	var reqBuf [192]byte
	req := append(reqBuf[:0], "GET / HTTP/1.1\r\nHost: localhost:"...)
	req = strconv.AppendInt(req, int64(port), 10)
	req = append(req, "\r\nUser-Agent: Pebble-Intranet/1.0\r\nAccept: text/html,application/xhtml+xml,*/*\r\nConnection: close\r\n\r\n"...)
	if _, err := conn.Write(req); err != nil {
		return "", "", false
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
				return "", "", false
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
	return evaluateHTTPProbeResponse(buf[:total])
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
