package channel

import (
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/desktop"
	"bot-hub/internal/tunnel"
)

const (
	headerClientPlatform = "X-Pebble-Client-Platform"
	headerClientHostID   = "X-Pebble-Client-Host-Id"
	headerClientNodeID   = "X-Pebble-Client-Node-Id"
)

var (
	localInterfaceIPsMu     sync.Mutex
	localInterfaceIPsCache  map[string]struct{}
	localInterfaceIPsLoaded time.Time
)

func localInterfaceIPSet() map[string]struct{} {
	localInterfaceIPsMu.Lock()
	defer localInterfaceIPsMu.Unlock()
	if localInterfaceIPsCache != nil && time.Since(localInterfaceIPsLoaded) < 5*time.Second {
		return localInterfaceIPsCache
	}
	next := make(map[string]struct{})
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				next[ip4.String()] = struct{}{}
			} else {
				next[ip.String()] = struct{}{}
			}
		}
	}
	localInterfaceIPsCache = next
	localInterfaceIPsLoaded = time.Now()
	return next
}

func normalizeIPKey(ip net.IP) string {
	if ip == nil {
		return ""
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4.String()
	}
	return ip.String()
}

func isSameMachineDirectIP(r *http.Request) bool {
	if r == nil || viaTailcat(r) || viaTailscale(r) || tunnel.ViaTunnel(r) {
		return false
	}
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" ||
		strings.TrimSpace(r.Header.Get("Forwarded")) != "" {
		return false
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	_, matched := localInterfaceIPSet()[normalizeIPKey(ip)]
	return matched
}

func isMobileUserAgent(ua string) bool {
	l := strings.ToLower(ua)
	return strings.Contains(l, "iphone") ||
		strings.Contains(l, "ipad") ||
		strings.Contains(l, "ipod") ||
		strings.Contains(l, "android") ||
		strings.Contains(l, "mobile")
}

func isBrowserUserAgent(ua string) bool {
	l := strings.ToLower(ua)
	return strings.Contains(l, "mozilla/") ||
		strings.Contains(l, "applewebkit/") ||
		strings.Contains(l, "chrome/") ||
		strings.Contains(l, "safari/") ||
		strings.Contains(l, "firefox/") ||
		strings.Contains(l, "edg/")
}

func browserUserAgentOS(ua string) string {
	l := strings.ToLower(ua)
	switch {
	case strings.Contains(l, "iphone"), strings.Contains(l, "ipad"), strings.Contains(l, "ipod"):
		return "ios"
	case strings.Contains(l, "android"):
		return "android"
	case strings.Contains(l, "windows"):
		return "windows"
	case strings.Contains(l, "macintosh"), strings.Contains(l, "mac os x"):
		return "darwin"
	case strings.Contains(l, "linux"), strings.Contains(l, "x11"):
		return "linux"
	default:
		return ""
	}
}

func normalizeClientPlatformOS(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "macos", "darwin", "osx":
		return "darwin"
	case "linux":
		return "linux"
	case "windows", "win32":
		return "windows"
	case "ios", "ipados":
		return "ios"
	case "android":
		return "android"
	default:
		return ""
	}
}

func isNonMobileClient(r *http.Request) bool {
	if r == nil {
		return false
	}
	client := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Pebble-Client")))
	if client == "android" || client == "ios" || client == "ipados" {
		return false
	}
	platOS := normalizeClientPlatformOS(r.Header.Get(headerClientPlatform))
	if platOS == "ios" || platOS == "android" {
		return false
	}
	return !isMobileUserAgent(r.UserAgent())
}

func isSameMachineInteractiveClient(r *http.Request) bool {
	if !isNonMobileClient(r) {
		return false
	}
	client := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Pebble-Client")))
	platOS := normalizeClientPlatformOS(r.Header.Get(headerClientPlatform))
	ua := r.UserAgent()
	if platOS != "" {
		if platOS != runtime.GOOS {
			return false
		}
		return isSameMachineDirectIP(r)
	}
	if client == "web" || isBrowserUserAgent(ua) {
		if uaOS := browserUserAgentOS(ua); uaOS != "" && uaOS != runtime.GOOS {
			return false
		}
		return isSameMachineDirectIP(r)
	}
	if client == "apple" {
		if runtime.GOOS != "darwin" {
			return false
		}
		return isSameMachineDirectIP(r)
	}
	return false
}

func (s *HTTPServer) isSameHostInteractiveClient(r *http.Request) bool {
	if r == nil || !isNonMobileClient(r) {
		return false
	}
	selfHostID := strings.TrimSpace(s.selfHostID())
	clientHostID := strings.TrimSpace(r.Header.Get(headerClientHostID))
	if clientHostID != "" && selfHostID != "" {
		return strings.EqualFold(clientHostID, selfHostID)
	}
	return isSameMachineInteractiveClient(r)
}

func (s *HTTPServer) localDefaultIsVirtual() bool {
	if s == nil {
		return false
	}
	eng := s.localDesk()
	if eng == nil {
		return false
	}
	return eng.VirtualStatus().Virtual
}

func (s *HTTPServer) isSelfControlTarget(r *http.Request, target string) bool {
	if r == nil || !isNonMobileClient(r) {
		return false
	}
	spec := desktop.ParseTarget(target)
	if spec.IsVirtualSlot() {
		return false
	}
	selfHostID := strings.TrimSpace(s.selfHostID())
	clientHostID := strings.TrimSpace(r.Header.Get(headerClientHostID))
	clientNodeID := strings.TrimSpace(r.Header.Get(headerClientNodeID))

	if spec.IsLocalFor(selfHostID) {
		if s.localDefaultIsVirtual() {
			return false
		}
		return s.isSameHostInteractiveClient(r)
	}
	if spec.IsPeerHost(selfHostID) {
		return clientHostID != "" && strings.EqualFold(clientHostID, spec.HostID)
	}
	if spec.Kind == desktop.TargetKindNode {
		return clientNodeID != "" && strings.EqualFold(clientNodeID, spec.NodeID)
	}
	return false
}

func writeSelfControlBlockedErr(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error": V2ErrorMessage(ErrCodeSelfControlBlocked),
		"code":  ErrCodeSelfControlBlocked,
	})
}
