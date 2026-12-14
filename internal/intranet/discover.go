package intranet

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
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

var (
	reHTMLTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

	defaultBlockedSystemPorts = map[int]bool{
		22:    true,
		25:    true,
		53:    true,
		88:    true,
		110:   true,
		111:   true,
		135:   true,
		139:   true,
		143:   true,
		389:   true,
		445:   true,
		631:   true,
		993:   true,
		995:   true,
		1433:  true,
		1521:  true,
		2049:  true,
		3306:  true,
		3389:  true,
		5432:  true,
		5900:  true,
		6379:  true,
		11211: true,
		27017: true,
	}

	ignoredProcessNames = map[string]bool{
		"pebble":           true,
		"bot-hub":          true,
		"bot-hub-desktop":  true,
		"llama-server":     true,
		"rapportd":         true,
		"controlcenter":    true,
		"airplayxpchelper": true,
		"mdnsresponder":    true,
		"launchd":          true,
		"systemuiserver":   true,
		"sharingd":         true,
		"wifiagent":        true,
		" cupsd":           true,
		"cupsd":            true,
		"sshd":             true,
		"postgres":         true,
		"mysqld":           true,
		"mariadbd":         true,
		"redis-server":     true,
		"mongod":           true,
		" tailscaled":      true,
		"tailscaled":       true,
	}
)

func IsNoisePortOrProcess(port int, proc string) bool {
	if !IsValidPort(port) {
		return true
	}
	if defaultBlockedSystemPorts[port] {
		return true
	}
	clean := strings.ToLower(strings.TrimSpace(proc))
	if clean != "" && ignoredProcessNames[clean] {
		return true
	}
	if (port == 5000 || port == 7000) && (clean == "controlcenter" || clean == "airplayxpchelper") {
		return true
	}
	return false
}

type Scanner struct {
	mu          sync.Mutex
	cached      []DiscoveredService
	cachedUntil time.Time
	cacheTTL    time.Duration
	ExcludeFn   func(port int) bool
}

func NewScanner(excludeFn func(port int) bool) *Scanner {
	return &Scanner{
		cacheTTL:  2500 * time.Millisecond,
		ExcludeFn: excludeFn,
	}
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
	if s == nil {
		return nil
	}
	now := time.Now()
	if !force {
		s.mu.Lock()
		if now.Before(s.cachedUntil) {
			out := append([]DiscoveredService(nil), s.cached...)
			s.mu.Unlock()
			return out
		}
		s.mu.Unlock()
	}

	raw := listOSListeningPorts(ctx)
	if len(raw) == 0 {
		s.mu.Lock()
		s.cached = nil
		s.cachedUntil = time.Now().Add(s.cacheTTL)
		s.mu.Unlock()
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
	results := make([]probeRes, len(ports))
	sem := make(chan struct{}, 10)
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
			results[idx] = probeRes{
				ok: true,
				svc: DiscoveredService{
					Port:    port,
					Title:   title,
					Process: proc,
					Scheme:  "http",
				},
			}
		}(i, p, byPort[p])
	}
	wg.Wait()

	out := make([]DiscoveredService, 0, len(ports))
	for _, r := range results {
		if r.ok {
			out = append(out, r.svc)
		}
	}

	s.mu.Lock()
	s.cached = append([]DiscoveredService(nil), out...)
	s.cachedUntil = time.Now().Add(s.cacheTTL)
	s.mu.Unlock()
	return out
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
	req := fmt.Sprintf("GET / HTTP/1.1\r\nHost: localhost:%d\r\nUser-Agent: Pebble-Intranet/1.0\r\nAccept: text/html,application/xhtml+xml,*/*\r\nConnection: close\r\n\r\n", port)
	if _, err := io.WriteString(conn, req); err != nil {
		return "", false
	}

	buf, _ := io.ReadAll(io.LimitReader(conn, 24*1024))
	if len(buf) < 8 || !bytes.HasPrefix(buf, []byte("HTTP/1.")) {
		return "", false
	}
	return ExtractHTMLTitle(buf), true
}

func ExtractHTMLTitle(raw []byte) string {
	m := reHTMLTitle.FindSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	unescaped := html.UnescapeString(string(m[1]))
	fields := strings.Fields(unescaped)
	if len(fields) == 0 {
		return ""
	}
	clean := strings.Join(fields, " ")
	runes := []rune(clean)
	if len(runes) > 72 {
		return string(runes[:71]) + "…"
	}
	return clean
}
