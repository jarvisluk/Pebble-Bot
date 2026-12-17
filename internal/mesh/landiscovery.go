package mesh

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/crypto/blake2b"
	"net"
	"net/url"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	MDNSServiceType              = "_pebble._tcp.local."
	MDNSRemoteDesktopServiceType = "_pebble-remote._tcp.local."
	MDNSDesktopLegacyServiceType = "_pebble-desktop._tcp.local."
	MDNSMulticastIP4             = "224.0.0.251"
	MDNSPort                     = 5353
	mdnsDefaultTTL               = 120
	sasDomainSep                 = "pebble-lan-sas-v1"
)
const dnsTypeA, dnsTypePTR, dnsTypeTXT, dnsTypeAAAA, dnsTypeSRV, dnsTypeANY, dnsClassIN uint16 = 1, 12, 16, 28, 33, 255, 1

var knownMDNSServiceTypes = []string{
	MDNSServiceType,
	MDNSRemoteDesktopServiceType,
	MDNSDesktopLegacyServiceType,
}

type LANServiceInfo struct {
	PeerID, MeshID, HostID, Name, Hostname, PriorityTier string
	OS, Arch, Service, ServiceType                       string
	ExtraServiceTypes                                    []string
	MeshPort, HTTPPort, MeshPeers                        int
	Version                                              string
	IPs                                                  []net.IP
	DisableNativeBonjour                                 bool
}
type LANDiscoveredPeer struct {
	PeerID       string   `json:"peerId"`
	MeshID       string   `json:"meshId,omitempty"`
	HostID       string   `json:"hostId,omitempty"`
	Name         string   `json:"name"`
	Hostname     string   `json:"hostname,omitempty"`
	OS           string   `json:"os,omitempty"`
	Arch         string   `json:"arch,omitempty"`
	Service      string   `json:"service,omitempty"`
	ServiceType  string   `json:"serviceType,omitempty"`
	PriorityTier string   `json:"priorityTier,omitempty"`
	MeshPort     int      `json:"meshPort"`
	HTTPPort     int      `json:"httpPort,omitempty"`
	MeshPeers    int      `json:"meshPeers,omitempty"`
	Version      string   `json:"version,omitempty"`
	Addrs        []string `json:"addrs"`
	MeshLink     string   `json:"meshLink"`
	LastSeenAt   string   `json:"lastSeenAt,omitempty"`
}

// CleanDisplayHostname strips trailing ".local" / ".local." and whitespace for clean UI display.
func CleanDisplayHostname(raw string) string {
	s := strings.TrimSpace(raw)
	for {
		if len(s) >= 7 && asciiEqualFoldString(s[len(s)-7:], ".local.") {
			s = strings.TrimSpace(s[:len(s)-7])
			continue
		}
		if len(s) >= 6 && asciiEqualFoldString(s[len(s)-6:], ".local") {
			s = strings.TrimSpace(s[:len(s)-6])
			continue
		}
		break
	}
	return s
}

func asciiEqualFoldString(a, lowerLiteral string) bool {
	if len(a) != len(lowerLiteral) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerLiteral[i] {
			return false
		}
	}
	return true
}

func asciiEqualFoldBytes(a []byte, lowerLiteral string) bool {
	if len(a) != len(lowerLiteral) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerLiteral[i] {
			return false
		}
	}
	return true
}

func asciiLessFold(a, b string) bool {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return ca < cb
		}
	}
	return len(a) < len(b)
}

func stripBonjourSuffix(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 4 || s[len(s)-1] != ')' {
		return s
	}
	i := len(s) - 2
	digits := 0
	for i >= 0 && s[i] >= '0' && s[i] <= '9' {
		i--
		digits++
	}
	if digits == 0 || i < 1 || s[i] != '(' || s[i-1] != ' ' {
		return s
	}
	trimmed := strings.TrimSpace(s[:i-1])
	if trimmed == "" {
		return s
	}
	return trimmed
}

func hasBonjourSuffix(raw string) bool {
	s := strings.TrimSpace(raw)
	return stripBonjourSuffix(s) != s
}

// IsValidFullPeerID reports whether raw is a valid 64-hex non-zero mesh PeerID.
func IsValidFullPeerID(raw string) bool {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "peer:") || strings.HasPrefix(s, "PEER:") {
		s = s[5:]
	}
	if len(s) != 64 {
		return false
	}
	nonZero := false
	for i := 0; i < 64; i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			if c != '0' {
				nonZero = true
			}
		case (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
			nonZero = true
		default:
			return false
		}
	}
	return nonZero
}

// IsValidPebbleMeshPeer reports whether a discovered peer is a joinable Pebble mesh node
// (strictly _pebble._tcp.local., full 64-hex PeerID, valid meshLink, and at least one address).
func IsValidPebbleMeshPeer(p LANDiscoveredPeer) bool {
	if st := strings.TrimSpace(p.ServiceType); st != "" {
		if !asciiEqualFoldString(normalizeMDNSServiceType(st), MDNSServiceType) {
			return false
		}
	}
	if svc := strings.TrimSpace(p.Service); svc != "" {
		if asciiEqualFoldString(svc, "pebble-remote-desktop") || asciiEqualFoldString(svc, "pebble-desktop") {
			return false
		}
	}
	if !IsValidFullPeerID(p.PeerID) {
		return false
	}
	if p.MeshPort <= 0 || p.MeshPort > 65535 {
		return false
	}
	if len(p.Addrs) == 0 {
		return false
	}
	link := strings.TrimSpace(p.MeshLink)
	return strings.HasPrefix(link, "mesh://") && strings.Contains(link, "@")
}

type rfc3339CacheEntry struct {
	sec int64
	str string
}

var lastSeenRFC3339Cache atomic.Pointer[rfc3339CacheEntry]

func cachedNowRFC3339() string {
	now := time.Now()
	sec := now.Unix()
	if cur := lastSeenRFC3339Cache.Load(); cur != nil && cur.sec == sec {
		return cur.str
	}
	s := now.UTC().Format(time.RFC3339)
	lastSeenRFC3339Cache.Store(&rfc3339CacheEntry{sec: sec, str: s})
	return s
}

func normalizeMDNSServiceType(raw string) string {
	switch raw {
	case "", MDNSServiceType:
		return MDNSServiceType
	case MDNSRemoteDesktopServiceType:
		return MDNSRemoteDesktopServiceType
	case MDNSDesktopLegacyServiceType:
		return MDNSDesktopLegacyServiceType
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return MDNSServiceType
	}
	if len(s) > 0 && s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	if len(s) < 6 || !asciiEqualFoldString(s[len(s)-6:], ".local") {
		return s + ".local."
	}
	return s + "."
}

func mdnsRegType(serviceType string) string {
	s := strings.TrimSuffix(normalizeMDNSServiceType(serviceType), ".")
	if strings.HasSuffix(strings.ToLower(s), ".local") {
		s = s[:len(s)-len(".local")]
	}
	return s
}

func sanitizeMDNSInstanceName(raw string) string {
	s := CleanDisplayHostname(raw)
	if s == "" {
		return "Pebble"
	}
	clean := true
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || c == '.' {
			clean = false
			break
		}
		n++
		if n >= 60 {
			if i+1 < len(s) {
				clean = false
			}
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '.' {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= 60 {
			break
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "Pebble"
	}
	return out
}

func resolveServicePort(info LANServiceInfo, serviceType string) uint16 {
	if info.HTTPPort > 0 && info.HTTPPort <= 65535 {
		return uint16(info.HTTPPort)
	}
	if info.MeshPort > 0 && info.MeshPort <= 65535 {
		return uint16(info.MeshPort)
	}
	return 0
}

func buildMDNSTXTMap(info LANServiceInfo, serviceType string, srvPort uint16) map[string]string {
	displayName := CleanDisplayHostname(info.Name)
	if displayName == "" {
		displayName = CleanDisplayHostname(info.Hostname)
	}
	if displayName == "" {
		displayName = "Pebble"
	}
	hostname := CleanDisplayHostname(info.Hostname)
	if hostname == "" {
		hostname = displayName
	}
	osName := strings.TrimSpace(info.OS)
	if osName == "" {
		osName = runtime.GOOS
	}
	archName := strings.TrimSpace(info.Arch)
	if archName == "" {
		archName = runtime.GOARCH
	}
	svcKind := strings.TrimSpace(info.Service)
	if svcKind == "" {
		svcLower := strings.ToLower(normalizeMDNSServiceType(serviceType))
		if svcLower == MDNSRemoteDesktopServiceType || svcLower == MDNSDesktopLegacyServiceType {
			svcKind = "pebble-remote-desktop"
		} else {
			svcKind = "pebble"
		}
	}
	txtMap := map[string]string{
		"v":        "1",
		"peer":     strings.TrimSpace(info.PeerID),
		"name":     displayName,
		"hostname": hostname,
		"os":       osName,
		"arch":     archName,
		"service":  svcKind,
	}
	if srvPort > 0 {
		txtMap["port"] = strconv.Itoa(int(srvPort))
	}
	if info.MeshPort > 0 && info.MeshPort <= 65535 {
		txtMap["mport"] = strconv.Itoa(info.MeshPort)
	}
	if info.HTTPPort > 0 && info.HTTPPort <= 65535 {
		txtMap["hport"] = strconv.Itoa(info.HTTPPort)
	}
	if s := strings.TrimSpace(info.MeshID); s != "" {
		txtMap["mesh"] = s
	}
	if s := strings.TrimSpace(info.HostID); s != "" {
		txtMap["host"] = s
	}
	if s := strings.TrimSpace(info.PriorityTier); s != "" {
		txtMap["tier"] = s
	}
	if s := strings.TrimSpace(info.Version); s != "" {
		txtMap["ver"] = s
	}
	if info.MeshPeers > 0 {
		txtMap["mesh_peers"] = strconv.Itoa(info.MeshPeers)
	}
	return txtMap
}

func (info LANServiceInfo) allServiceTypes() []string {
	primary := normalizeMDNSServiceType(info.ServiceType)
	out := []string{primary}
	seen := map[string]struct{}{strings.ToLower(primary): {}}
	for _, raw := range info.ExtraServiceTypes {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		st := normalizeMDNSServiceType(raw)
		low := strings.ToLower(st)
		if _, ok := seen[low]; ok {
			continue
		}
		seen[low] = struct{}{}
		out = append(out, st)
	}
	return out
}
type LANMeshGroup struct {
	MeshID      string              `json:"meshId"`
	PrimaryPeer LANDiscoveredPeer   `json:"primaryPeer"`
	Peers       []LANDiscoveredPeer `json:"peers"`
}
type InvitePayload struct {
	Version     int      `json:"version"`
	PeerID      string   `json:"peerId"`
	EnrollToken string   `json:"enrollToken,omitempty"`
	Addrs       []string `json:"addrs,omitempty"`
	Relay       string   `json:"relay,omitempty"`
	Tailcat     string   `json:"tailcat,omitempty"`
	Name        string   `json:"name,omitempty"`
	MeshID      string   `json:"meshId,omitempty"`
	Scheme      string   `json:"scheme,omitempty"`
	Raw         string   `json:"raw,omitempty"`
}

func ComputeSASCode(inviterPeerID, joinerPeerID, nonce string) string {
	h, _ := blake2b.New256(nil)
	_, _ = h.Write([]byte(sasDomainSep))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(inviterPeerID))))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(joinerPeerID))))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.TrimSpace(nonce)))
	sum := h.Sum(nil)
	val := binary.BigEndian.Uint32(sum[:4]) % 1000000
	return fmt.Sprintf("%03d %03d", val/1000, val%1000)
}
func NormalizeSASCode(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
func RandomHexToken(numBytes int) (string, error) {
	zzSet(numBytes <= 0, &numBytes, 16)
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
func MeshIDFromSeed(seed string) string {
	s := strings.TrimSpace(seed)
	if s == "" {
		return ""
	}
	sum := blake2b.Sum256([]byte("pebble-mesh-id-v1:" + strings.ToLower(s)))
	return hex.EncodeToString(sum[:6])
}
func FormatInviteURI(p InvitePayload) string {
	q, ver := url.Values{}, p.Version
	zzSet(ver <= 0, &ver, 1)
	q.Set("v", strconv.Itoa(ver))
	if peer := strings.TrimSpace(p.PeerID); peer != "" {
		q.Set("p", peer)
	}
	if tok := strings.TrimSpace(p.EnrollToken); tok != "" {
		q.Set("t", tok)
	}
	var cleanAddrs []string
	seen := make(map[string]struct{}, len(p.Addrs))
	for _, raw := range p.Addrs {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a], cleanAddrs = struct{}{}, append(cleanAddrs, a)
	}
	if len(cleanAddrs) > 0 {
		q.Set("a", strings.Join(cleanAddrs, ","))
	}
	if relay := strings.TrimSpace(p.Relay); relay != "" {
		q.Set("r", relay)
	}
	if tc := strings.TrimSpace(p.Tailcat); tc != "" {
		q.Set("tc", tc)
	}
	if name := strings.TrimSpace(p.Name); name != "" {
		q.Set("n", name)
	}
	if mid := strings.TrimSpace(p.MeshID); mid != "" {
		q.Set("m", mid)
	}
	return "pebble://join?" + q.Encode()
}
func ParseInviteURI(raw string) (InvitePayload, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return InvitePayload{}, errors.New("invite link is empty")
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "pebble://join") || strings.HasPrefix(lower, "bothub://join") {
		u, err := url.Parse(s)
		if err != nil {
			return InvitePayload{}, fmt.Errorf("invalid invite uri: %w", err)
		}
		q := u.Query()
		peerStr := strings.TrimSpace(q.Get("p"))
		if peerStr == "" {
			return InvitePayload{}, errors.New("invite uri missing peer id")
		}
		if _, err := ParsePeerID(peerStr); err != nil {
			return InvitePayload{}, fmt.Errorf("invite uri has invalid peer id: %w", err)
		}
		ver := 1
		if rawVer := strings.TrimSpace(q.Get("v")); rawVer != "" {
			if n, err := strconv.Atoi(rawVer); err == nil && n > 0 {
				ver = n
			}
		}
		var addrs []string
		if rawAddrs := strings.TrimSpace(q.Get("a")); rawAddrs != "" {
			for _, part := range strings.Split(rawAddrs, ",") {
				if a := strings.TrimSpace(part); a != "" {
					addrs = append(addrs, a)
				}
			}
		}
		return InvitePayload{Version: ver, PeerID: peerStr, EnrollToken: strings.TrimSpace(q.Get("t")), Addrs: addrs, Relay: strings.TrimSpace(q.Get("r")), Tailcat: strings.TrimSpace(q.Get("tc")), Name: strings.TrimSpace(q.Get("n")), MeshID: strings.TrimSpace(q.Get("m")), Scheme: "pebble", Raw: s}, nil
	}
	if strings.HasPrefix(lower, "mesh://") {
		clean, tok := s, ""
		if idx := strings.Index(clean, "#"); idx >= 0 {
			frag := clean[idx+1:]
			clean = clean[:idx]
			if vals, err := url.ParseQuery(frag); err == nil {
				tok = strings.TrimSpace(vals.Get("token"))
			}
		}
		parsed, err := ParsePeerTargetFull(clean)
		if err != nil {
			return InvitePayload{}, err
		}
		var addrs []string
		zzSet(parsed.Addr != "", &addrs, []string{parsed.Addr})
		return InvitePayload{Version: 1, PeerID: parsed.Peer.String(), EnrollToken: tok, Addrs: addrs, Relay: parsed.Relay, Tailcat: parsed.TailcatAddr, Scheme: "mesh", Raw: s}, nil
	}
	return InvitePayload{}, errors.New("unsupported invite scheme (expected pebble://join or mesh://)")
}
func (p InvitePayload) PrimaryMeshLink() string {
	pid, err := ParsePeerID(p.PeerID)
	if err != nil {
		return ""
	}
	addr := ""
	var extra []string
	if len(p.Addrs) > 0 {
		addr = strings.TrimSpace(p.Addrs[0])
		if len(p.Addrs) > 1 {
			extra = p.Addrs[1:]
		}
	}
	return FormatPeerLinkWithOptions(pid, addr, PeerLinkOptions{Relay: p.Relay, TailcatAddr: p.Tailcat, ExtraAddrs: extra})
}
func (p InvitePayload) CandidateMeshLinks() []string {
	pid, err := ParsePeerID(p.PeerID)
	if err != nil {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	add := func(l string) {
		if l = strings.TrimSpace(l); l == "" {
			return
		}
		if _, ok := seen[l]; ok {
			return
		}
		seen[l], out = struct{}{}, append(out, l)
	}
	for _, a := range p.Addrs {
		if a = strings.TrimSpace(a); a != "" {
			add(FormatPeerLinkWithOptions(pid, a, PeerLinkOptions{Relay: p.Relay, TailcatAddr: p.Tailcat}))
		}
	}
	if p.Relay != "" || p.Tailcat != "" {
		add(FormatPeerLinkWithOptions(pid, "", PeerLinkOptions{Relay: p.Relay, TailcatAddr: p.Tailcat}))
	}
	return out
}
func tierSortRank(tier string) int {
	t := strings.TrimSpace(tier)
	switch len(t) {
	case 7:
		if asciiEqualFoldString(t, "primary") {
			return 0
		}
	case 8:
		if asciiEqualFoldString(t, "standard") {
			return 1
		}
	case 9:
		if asciiEqualFoldString(t, "on_demand") {
			return 2
		}
	}
	return 3
}

func lowerASCIIStr(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func extractHostIP(addr string) string {
	s := strings.TrimSpace(addr)
	if s == "" {
		return ""
	}
	if s[0] == '[' {
		if end := strings.IndexByte(s, ']'); end > 1 {
			return s[1:end]
		}
		return ""
	}
	if colon := strings.LastIndexByte(s, ':'); colon > 0 {
		return s[:colon]
	}
	return s
}

func canonicalHostKey(name, hostname string) string {
	raw := strings.TrimSpace(hostname)
	if raw == "" {
		raw = strings.TrimSpace(name)
	}
	cleaned := stripBonjourSuffix(CleanDisplayHostname(raw))
	return lowerASCIIStr(cleaned)
}

func shareHostIP(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, x := range a {
		ix := extractHostIP(x)
		if ix == "" {
			continue
		}
		for _, y := range b {
			if ix == extractHostIP(y) {
				return true
			}
		}
	}
	return false
}

func isPeerIDPrefixMatch(a, b string) bool {
	if len(a) < 8 || len(b) < 8 || len(a) == len(b) {
		return false
	}
	if len(a) < len(b) {
		return strings.HasPrefix(b, a)
	}
	return strings.HasPrefix(a, b)
}

func appendUniqueAddr(dst []string, addr string) []string {
	a := strings.TrimSpace(addr)
	if a == "" {
		return dst
	}
	for _, existing := range dst {
		if existing == a {
			return dst
		}
	}
	return append(dst, a)
}

func peerRichnessScore(p LANDiscoveredPeer) int {
	score := 0
	if IsValidFullPeerID(p.PeerID) {
		score += 100
	}
	if strings.HasPrefix(strings.TrimSpace(p.MeshLink), "mesh://") {
		score += 50
	}
	if st := strings.TrimSpace(p.ServiceType); st == "" || asciiEqualFoldString(normalizeMDNSServiceType(st), MDNSServiceType) {
		score += 20
	}
	if p.MeshPort > 0 {
		score += 10
	}
	score += 3 - tierSortRank(p.PriorityTier)
	if !hasBonjourSuffix(p.Name) && strings.TrimSpace(p.Name) != "" {
		score += 2
	}
	return score
}

func addrHasPort(addr string, port int) bool {
	if port <= 0 {
		return true
	}
	colon := strings.LastIndexByte(addr, ':')
	if colon < 0 || colon+1 >= len(addr) {
		return false
	}
	p, err := strconv.Atoi(addr[colon+1:])
	return err == nil && p == port
}

func isRemoteDesktopPeer(p LANDiscoveredPeer) bool {
	if st := strings.TrimSpace(p.ServiceType); st != "" {
		norm := normalizeMDNSServiceType(st)
		if asciiEqualFoldString(norm, MDNSRemoteDesktopServiceType) || asciiEqualFoldString(norm, MDNSDesktopLegacyServiceType) {
			return true
		}
	}
	if svc := strings.TrimSpace(p.Service); svc != "" {
		if asciiEqualFoldString(svc, "pebble-remote-desktop") || asciiEqualFoldString(svc, "pebble-desktop") {
			return true
		}
	}
	return false
}

func mergeLANPeer(dst *LANDiscoveredPeer, src LANDiscoveredPeer) {
	prevPID := dst.PeerID
	prevFirstAddr := ""
	if len(dst.Addrs) > 0 {
		prevFirstAddr = dst.Addrs[0]
	}
	if peerRichnessScore(src) > peerRichnessScore(*dst) {
		prev := *dst
		*dst = src
		src = prev
	}
	portsCompatible := !isRemoteDesktopPeer(src) && (dst.MeshPort == 0 || src.MeshPort == 0 || dst.MeshPort == src.MeshPort)
	if portsCompatible && len(src.Addrs) > 0 {
		for _, a := range src.Addrs {
			if dst.MeshPort > 0 && !addrHasPort(a, dst.MeshPort) {
				continue
			}
			dst.Addrs = appendUniqueAddr(dst.Addrs, a)
		}
	}
	if dst.MeshID == "" {
		dst.MeshID = src.MeshID
	}
	if dst.HostID == "" {
		dst.HostID = src.HostID
	}
	if dst.Name == "" || (hasBonjourSuffix(dst.Name) && src.Name != "" && !hasBonjourSuffix(src.Name)) {
		dst.Name = src.Name
	}
	if dst.Hostname == "" {
		dst.Hostname = src.Hostname
	}
	if dst.OS == "" {
		dst.OS = src.OS
	}
	if dst.Arch == "" {
		dst.Arch = src.Arch
	}
	if dst.Service == "" {
		dst.Service = src.Service
	}
	if dst.ServiceType == "" {
		dst.ServiceType = src.ServiceType
	}
	if tierSortRank(src.PriorityTier) < tierSortRank(dst.PriorityTier) {
		dst.PriorityTier = src.PriorityTier
	}
	if dst.MeshPort == 0 && src.MeshPort > 0 {
		dst.MeshPort = src.MeshPort
	}
	if dst.HTTPPort == 0 && src.HTTPPort > 0 {
		dst.HTTPPort = src.HTTPPort
	}
	if dst.MeshPeers == 0 && src.MeshPeers > 0 {
		dst.MeshPeers = src.MeshPeers
	}
	if dst.Version == "" {
		dst.Version = src.Version
	}
	if src.LastSeenAt > dst.LastSeenAt {
		dst.LastSeenAt = src.LastSeenAt
	}
	if len(dst.Addrs) > 0 && dst.MeshPort > 0 {
		needLink := dst.MeshLink == "" || dst.PeerID != prevPID || dst.Addrs[0] != prevFirstAddr
		if needLink && IsValidFullPeerID(dst.PeerID) {
			pid := lowerASCIIStr(strings.TrimSpace(dst.PeerID))
			dst.PeerID = pid
			dst.MeshLink = "mesh://" + pid + "@" + dst.Addrs[0]
		}
	}
	if dst.MeshLink == "" && src.MeshLink != "" && portsCompatible {
		dst.MeshLink = src.MeshLink
	}
}

type lanHostPortKey struct {
	host string
	ip   string
	port int
}

// DeduplicateLANPeers merges duplicate LAN peer entries by canonical PeerID, short-vs-full
// PeerID prefix on the same host, (IP, port) endpoint, and cleaned hostname / Bonjour (N)
// collisions on the same host and port, preserving unique Addrs cleanly.
func DeduplicateLANPeers(peers []LANDiscoveredPeer) []LANDiscoveredPeer {
	if len(peers) == 0 {
		return []LANDiscoveredPeer{}
	}
	if len(peers) == 1 {
		cp := peers[0]
		if len(cp.Addrs) > 1 {
			uniq := make([]string, 0, len(cp.Addrs))
			for _, a := range cp.Addrs {
				uniq = appendUniqueAddr(uniq, a)
			}
			cp.Addrs = uniq
		}
		return []LANDiscoveredPeer{cp}
	}

	initCap := len(peers)
	if initCap > 16 {
		initCap = 16
	}
	out := make([]LANDiscoveredPeer, 0, initCap)
	outPIDs := make([]string, 0, initCap)
	outHostKeys := make([]string, 0, initCap)
	byPeerID := make(map[string]int, initCap)
	byAddr := make(map[string]int, initCap)
	var byHostPort map[lanHostPortKey]int

	registerAddrs := func(idx int, hk string, port int, addrs []string) {
		for _, a := range addrs {
			if a == "" {
				continue
			}
			byAddr[a] = idx
			if hk != "" && port > 0 {
				if ip := extractHostIP(a); ip != "" {
					if byHostPort == nil {
						byHostPort = make(map[lanHostPortKey]int, initCap)
					}
					byHostPort[lanHostPortKey{host: hk, ip: ip, port: port}] = idx
				}
			}
		}
	}

	for i := range peers {
		p := peers[i]
		pid := lowerASCIIStr(strings.TrimSpace(p.PeerID))
		matchIdx := -1

		// 1. Exact canonical PeerID match (fastest path, no hostname parsing needed).
		if pid != "" {
			if idx, ok := byPeerID[pid]; ok {
				matchIdx = idx
			}
		}

		// 2. Exact (IP, port) endpoint match.
		if matchIdx < 0 {
			for _, a := range p.Addrs {
				if idx, ok := byAddr[a]; ok {
					matchIdx = idx
					break
				}
			}
		}

		var hk string
		// 3. Cleaned hostname / Bonjour (N) collision on same host IP + port.
		if matchIdx < 0 && p.MeshPort > 0 && byHostPort != nil {
			hk = canonicalHostKey(p.Name, p.Hostname)
			if hk != "" {
				for _, a := range p.Addrs {
					if ip := extractHostIP(a); ip != "" {
						if idx, ok := byHostPort[lanHostPortKey{host: hk, ip: ip, port: p.MeshPort}]; ok {
							matchIdx = idx
							break
						}
					}
				}
			}
		}

		// 4. Short-vs-full PeerID prefix on the same host (overlapping IP, HostID, or cleaned hostname).
		if matchIdx < 0 && len(pid) >= 8 {
			for idx := range out {
				if !isPeerIDPrefixMatch(pid, outPIDs[idx]) {
					continue
				}
				if hk == "" {
					hk = canonicalHostKey(p.Name, p.Hostname)
				}
				sameHost := shareHostIP(p.Addrs, out[idx].Addrs) ||
					(p.HostID != "" && out[idx].HostID != "" && strings.EqualFold(p.HostID, out[idx].HostID)) ||
					(hk != "" && hk == outHostKeys[idx])
				if sameHost {
					matchIdx = idx
					break
				}
			}
		}

		if matchIdx >= 0 {
			prevAddrLen := len(out[matchIdx].Addrs)
			prevPID := outPIDs[matchIdx]
			mergeLANPeer(&out[matchIdx], p)
			newPID := lowerASCIIStr(strings.TrimSpace(out[matchIdx].PeerID))
			if newPID != prevPID && newPID != "" {
				outPIDs[matchIdx] = newPID
				byPeerID[newPID] = matchIdx
			}
			if len(out[matchIdx].Addrs) > prevAddrLen {
				registerAddrs(matchIdx, outHostKeys[matchIdx], out[matchIdx].MeshPort, out[matchIdx].Addrs[prevAddrLen:])
			}
			continue
		}

		// Clone Addrs slice so we never alias caller's backing array on future merges.
		if len(p.Addrs) > 0 {
			uniq := make([]string, 0, len(p.Addrs))
			for _, a := range p.Addrs {
				uniq = appendUniqueAddr(uniq, a)
			}
			p.Addrs = uniq
		}
		if hk == "" {
			hk = canonicalHostKey(p.Name, p.Hostname)
		}
		idx := len(out)
		out = append(out, p)
		outPIDs = append(outPIDs, pid)
		outHostKeys = append(outHostKeys, hk)
		if pid != "" {
			byPeerID[pid] = idx
		}
		registerAddrs(idx, hk, p.MeshPort, p.Addrs)
	}
	return out
}

func GroupLANPeersByMesh(peers []LANDiscoveredPeer) []LANMeshGroup {
	if len(peers) == 0 {
		return []LANMeshGroup{}
	}
	deduped := DeduplicateLANPeers(peers)
	if len(deduped) == 0 {
		return []LANMeshGroup{}
	}
	if len(deduped) == 1 {
		p := deduped[0]
		key := strings.TrimSpace(p.MeshID)
		if key == "" {
			key = "peer:" + strings.TrimSpace(p.PeerID)
		}
		return []LANMeshGroup{{MeshID: key, PrimaryPeer: p, Peers: deduped}}
	}
	buckets := make(map[string][]LANDiscoveredPeer, len(deduped))
	for _, p := range deduped {
		key := strings.TrimSpace(p.MeshID)
		if key == "" {
			key = "peer:" + strings.TrimSpace(p.PeerID)
		}
		buckets[key] = append(buckets[key], p)
	}
	groups := make([]LANMeshGroup, 0, len(buckets))
	for key, list := range buckets {
		if len(list) > 1 {
			sort.Slice(list, func(i, j int) bool {
				if ri, rj := tierSortRank(list[i].PriorityTier), tierSortRank(list[j].PriorityTier); ri != rj {
					return ri < rj
				}
				if !strings.EqualFold(list[i].Name, list[j].Name) {
					return asciiLessFold(list[i].Name, list[j].Name)
				}
				return list[i].PeerID < list[j].PeerID
			})
		}
		groups = append(groups, LANMeshGroup{MeshID: key, PrimaryPeer: list[0], Peers: list})
	}
	if len(groups) > 1 {
		sort.Slice(groups, func(i, j int) bool {
			if !strings.EqualFold(groups[i].PrimaryPeer.Name, groups[j].PrimaryPeer.Name) {
				return asciiLessFold(groups[i].PrimaryPeer.Name, groups[j].PrimaryPeer.Name)
			}
			return groups[i].MeshID < groups[j].MeshID
		})
	}
	return groups
}
func isExcludedLANInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{"utun", "tun", "tap", "tailscale", "wg", "awdl", "llw", "lo", "docker", "veth", "br-"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
func IsLANAdvertiseIPv4(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsMulticast() {
		return false
	}
	return ip4.IsPrivate()
}
func CollectLANIPv4s() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []net.IP
	seen := make(map[string]struct{})
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || isExcludedLANInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if !IsLANAdvertiseIPv4(ip) {
				continue
			}
			ip4 := ip.To4()
			key := ip4.String()
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key], out = struct{}{}, append(out, ip4)
		}
	}
	sortLANIPv4s(out, defaultRouteLANIPv4())
	return out
}
func defaultRouteLANIPv4() net.IP {
	conn, err := net.Dial("udp4", "1.1.1.1:80")
	if err != nil {
		return nil
	}
	defer func() { _ = conn.Close() }()
	ua, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || ua == nil || ua.IP == nil {
		return nil
	}
	ip4 := ua.IP.To4()
	if !IsLANAdvertiseIPv4(ip4) {
		return nil
	}
	return ip4
}
func sortLANIPv4s(ips []net.IP, preferred net.IP) {
	pref4 := preferred.To4()
	sort.Slice(ips, func(i, j int) bool {
		ai, aj := ips[i].To4(), ips[j].To4()
		if pref4 != nil {
			iPref := ai != nil && bytes.Equal(ai, pref4)
			jPref := aj != nil && bytes.Equal(aj, pref4)
			if iPref != jPref {
				return iPref
			}
		}
		return bytes.Compare(ai, aj) < 0
	})
}
func IsPublicAdvertiseIPv6(ip net.IP) bool {
	if ip == nil || ip.To4() != nil || len(ip) != net.IPv6len {
		return false
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return false
	}
	if ip[0]&0xe0 != 0x20 {
		return false
	}
	if ip[0] == 0x20 && ip[1] == 0x02 {
		return false
	}
	if ip[0] == 0x20 && ip[1] == 0x01 && ((ip[2] == 0x00 && ip[3] == 0x00) || (ip[2] == 0x0d && ip[3] == 0xb8)) {
		return false
	}
	return true
}
func CollectPublicIPv6s() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var primaryStable, primaryTemp, secondaryStable, secondaryTemp []net.IP
	seen := make(map[string]struct{})
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || isExcludedLANInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		hasLANv4 := false
		var ifaceStable, ifaceTemp []net.IP
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if IsLANAdvertiseIPv4(ip) {
				hasLANv4 = true
				continue
			}
			if !IsPublicAdvertiseIPv6(ip) {
				continue
			}
			pref := classifyIPv6Addr(iface.Name, ip)
			if pref == ipv6AddrSkip {
				continue
			}
			key := ip.String()
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			cp := make(net.IP, net.IPv6len)
			copy(cp, ip.To16())
			if pref == ipv6AddrPreferred {
				ifaceStable = append(ifaceStable, cp)
			} else {
				ifaceTemp = append(ifaceTemp, cp)
			}
		}
		if hasLANv4 {
			primaryStable = append(primaryStable, ifaceStable...)
			primaryTemp = append(primaryTemp, ifaceTemp...)
		} else {
			secondaryStable = append(secondaryStable, ifaceStable...)
			secondaryTemp = append(secondaryTemp, ifaceTemp...)
		}
	}
	out := make([]net.IP, 0, 2)
	for _, bucket := range [][]net.IP{primaryStable, secondaryStable, primaryTemp, secondaryTemp} {
		for _, ip := range bucket {
			out = append(out, ip)
			if len(out) >= 2 {
				return out
			}
		}
	}
	return out
}
func IsCGNATIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 100 && ip4[1]&0xC0 == 64
}
func IsPrivateOrLoopbackIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || IsCGNATIP(ip)
}
func sanitizeDNSLabel(raw string) string {
	s := strings.TrimSpace(raw)
	if s != "" && len(s) <= 48 && s[0] != '-' && s[0] != '_' && s[len(s)-1] != '-' && s[len(s)-1] != '_' {
		clean := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
				clean = false
				break
			}
		}
		if clean {
			return s
		}
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	return cmp.Or(out, "pebble")
}
func encodeDNSName(buf *bytes.Buffer, name string) error {
	trimmed := strings.TrimSuffix(strings.TrimSpace(name), ".")
	if trimmed == "" {
		buf.WriteByte(0)
		return nil
	}
	for _, label := range strings.Split(trimmed, ".") {
		if len(label) == 0 || len(label) > 63 {
			return fmt.Errorf("invalid dns label %q", label)
		}
		buf.WriteByte(byte(len(label)))
		buf.WriteString(label)
	}
	buf.WriteByte(0)
	return nil
}
func decodeDNSName(msg []byte, offset int) (string, int, error) {
	if offset < 0 || offset >= len(msg) {
		return "", offset, errors.New("dns name offset out of range")
	}
	var labels []string
	cur, nextOffset, jumps := offset, -1, 0
	for {
		if cur >= len(msg) {
			return "", offset, errors.New("truncated dns name")
		}
		length := int(msg[cur])
		if length == 0 {
			zzSet(nextOffset < 0, &nextOffset, cur+1)
			break
		}
		if length&0xC0 == 0xC0 {
			if cur+1 >= len(msg) {
				return "", offset, errors.New("truncated dns pointer")
			}
			ptr := int(binary.BigEndian.Uint16(msg[cur:cur+2]) & 0x3FFF)
			if ptr >= len(msg) {
				return "", offset, errors.New("invalid dns pointer")
			}
			zzSet(nextOffset < 0, &nextOffset, cur+2)
			cur = ptr
			jumps++
			if jumps > 16 {
				return "", offset, errors.New("dns pointer loop")
			}
			continue
		}
		cur++
		if cur+length > len(msg) {
			return "", offset, errors.New("truncated dns label")
		}
		labels = append(labels, string(msg[cur:cur+length]))
		cur += length
	}
	if len(labels) == 0 {
		return ".", nextOffset, nil
	}
	return strings.Join(labels, ".") + ".", nextOffset, nil
}
func writeDNSRR(buf *bytes.Buffer, name string, rrType, rrClass uint16, ttl uint32, rdata []byte) error {
	if err := encodeDNSName(buf, name); err != nil {
		return err
	}
	var hdr [10]byte
	binary.BigEndian.PutUint16(hdr[0:2], rrType)
	binary.BigEndian.PutUint16(hdr[2:4], rrClass)
	binary.BigEndian.PutUint32(hdr[4:8], ttl)
	binary.BigEndian.PutUint16(hdr[8:10], uint16(len(rdata)))
	buf.Write(hdr[:])
	buf.Write(rdata)
	return nil
}
func encodeMDNSTXT(kv map[string]string) []byte {
	keys := make([]string, 0, len(kv))
	for k, v := range kv {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	for _, k := range keys {
		entry := k + "=" + kv[k]
		if len(entry) > 255 {
			entry = entry[:255]
		}
		buf.WriteByte(byte(len(entry)))
		buf.WriteString(entry)
	}
	if buf.Len() == 0 {
		buf.WriteByte(0)
	}
	return buf.Bytes()
}
func decodeMDNSTXT(rdata []byte) map[string]string {
	out, i := make(map[string]string), 0
	for i < len(rdata) {
		n := int(rdata[i])
		i++
		if n == 0 {
			continue
		}
		if i+n > len(rdata) {
			break
		}
		item := string(rdata[i : i+n])
		i += n
		if eq := strings.IndexByte(item, '='); eq > 0 {
			out[strings.ToLower(strings.TrimSpace(item[:eq]))] = strings.TrimSpace(item[eq+1:])
		}
	}
	return out
}
func BuildMDNSQueryPacket(serviceType string) ([]byte, error) {
	return buildMDNSQueryPacket(serviceType, false)
}
func buildMDNSQueryPacket(serviceType string, unicastResponse bool) ([]byte, error) {
	zzSet(strings.TrimSpace(serviceType) == "", &serviceType, MDNSServiceType)
	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[4:6], 1)
	buf.Write(hdr[:])
	if err := encodeDNSName(&buf, serviceType); err != nil {
		return nil, err
	}
	qclass := dnsClassIN
	if unicastResponse {
		qclass |= 0x8000
	}
	var qtail [4]byte
	binary.BigEndian.PutUint16(qtail[0:2], dnsTypePTR)
	binary.BigEndian.PutUint16(qtail[2:4], qclass)
	buf.Write(qtail[:])
	return buf.Bytes(), nil
}
func BuildMDNSResponsePacket(info LANServiceInfo, ttl uint32) ([]byte, error) {
	return BuildMDNSResponsePacketForService(info, info.ServiceType, ttl)
}

func appendDNSNameBytes(buf []byte, name string) ([]byte, error) {
	s := strings.TrimSpace(name)
	for len(s) > 0 && s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	if s == "" {
		return append(buf, 0), nil
	}
	start := 0
	for start < len(s) {
		dot := strings.IndexByte(s[start:], '.')
		var end int
		if dot < 0 {
			end = len(s)
		} else {
			end = start + dot
		}
		labelLen := end - start
		if labelLen == 0 || labelLen > 63 {
			return nil, fmt.Errorf("invalid dns label %q", s[start:end])
		}
		buf = append(buf, byte(labelLen))
		buf = append(buf, s[start:end]...)
		start = end + 1
	}
	return append(buf, 0), nil
}

func appendDNSRRPrefix(buf []byte, name string, rrType, rrClass uint16, ttl uint32) ([]byte, int, error) {
	var err error
	buf, err = appendDNSNameBytes(buf, name)
	if err != nil {
		return nil, 0, err
	}
	rdLenIdx := len(buf) + 8
	buf = append(buf,
		byte(rrType>>8), byte(rrType),
		byte(rrClass>>8), byte(rrClass),
		byte(ttl>>24), byte(ttl>>16), byte(ttl>>8), byte(ttl),
		0, 0, // placeholder for RDLENGTH
	)
	return buf, rdLenIdx, nil
}

func appendTXTKV(buf []byte, key, val string) []byte {
	v := strings.TrimSpace(val)
	if v == "" {
		return buf
	}
	total := len(key) + 1 + len(v)
	if total > 255 {
		v = v[:255-len(key)-1]
		total = 255
	}
	buf = append(buf, byte(total))
	buf = append(buf, key...)
	buf = append(buf, '=')
	buf = append(buf, v...)
	return buf
}

func appendTXTIntKV(buf []byte, key string, val int) []byte {
	if val <= 0 {
		return buf
	}
	var numBuf [20]byte
	num := strconv.AppendInt(numBuf[:0], int64(val), 10)
	total := len(key) + 1 + len(num)
	buf = append(buf, byte(total))
	buf = append(buf, key...)
	buf = append(buf, '=')
	buf = append(buf, num...)
	return buf
}

func BuildMDNSResponsePacketForService(info LANServiceInfo, serviceType string, ttl uint32) ([]byte, error) {
	peerID := strings.TrimSpace(info.PeerID)
	if peerID == "" {
		return nil, errors.New("peer id is required for mdns announcement")
	}
	svcType := normalizeMDNSServiceType(serviceType)
	port := resolveServicePort(info, svcType)
	if port == 0 {
		return nil, errors.New("valid mesh or http port is required for mdns announcement")
	}
	ips := info.IPs
	if len(ips) == 0 {
		ips = CollectLANIPv4s()
	}
	var ipv4Buf [4]net.IP
	ipv4s := ipv4Buf[:0]
	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil {
			ipv4s = append(ipv4s, ip4)
		}
	}
	shortID := peerID
	if len(shortID) > 10 {
		shortID = shortID[:10]
	}
	sanitizedShortID := sanitizeDNSLabel(shortID)
	instanceLabel := sanitizeMDNSInstanceName(info.Name)
	if instanceLabel == "Pebble" && strings.TrimSpace(info.Hostname) != "" {
		instanceLabel = sanitizeMDNSInstanceName(info.Hostname)
	}
	if instanceLabel == "Pebble" {
		instanceLabel = "Pebble-" + sanitizedShortID
	}
	if len(instanceLabel) > 63 {
		instanceLabel = instanceLabel[:63]
	}
	instanceName := instanceLabel + "." + svcType
	hostTarget := "pebble-" + sanitizedShortID + ".local."

	displayName := CleanDisplayHostname(info.Name)
	if displayName == "" {
		displayName = CleanDisplayHostname(info.Hostname)
	}
	if displayName == "" {
		displayName = "Pebble"
	}
	hostname := CleanDisplayHostname(info.Hostname)
	if hostname == "" {
		hostname = displayName
	}
	osName := strings.TrimSpace(info.OS)
	if osName == "" {
		osName = runtime.GOOS
	}
	archName := strings.TrimSpace(info.Arch)
	if archName == "" {
		archName = runtime.GOARCH
	}
	svcKind := strings.TrimSpace(info.Service)
	if svcKind == "" {
		if asciiEqualFoldString(svcType, MDNSRemoteDesktopServiceType) || asciiEqualFoldString(svcType, MDNSDesktopLegacyServiceType) {
			svcKind = "pebble-remote-desktop"
		} else {
			svcKind = "pebble"
		}
	}

	anCount := uint16(3 + len(ipv4s))
	buf := make([]byte, 12, 512)
	binary.BigEndian.PutUint16(buf[2:4], 0x8400)
	binary.BigEndian.PutUint16(buf[6:8], anCount)

	// 1. PTR record: svcType -> instanceName
	var err error
	var rdLenIdx int
	buf, rdLenIdx, err = appendDNSRRPrefix(buf, svcType, dnsTypePTR, dnsClassIN, ttl)
	if err != nil {
		return nil, err
	}
	rdataStart := len(buf)
	buf, err = appendDNSNameBytes(buf, instanceName)
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(buf[rdLenIdx:rdLenIdx+2], uint16(len(buf)-rdataStart))

	// 2. SRV record: instanceName -> (0, 0, port, hostTarget)
	buf, rdLenIdx, err = appendDNSRRPrefix(buf, instanceName, dnsTypeSRV, dnsClassIN|0x8000, ttl)
	if err != nil {
		return nil, err
	}
	rdataStart = len(buf)
	buf = append(buf, 0, 0, 0, 0, byte(port>>8), byte(port))
	buf, err = appendDNSNameBytes(buf, hostTarget)
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(buf[rdLenIdx:rdLenIdx+2], uint16(len(buf)-rdataStart))

	// 3. TXT record: keys emitted in deterministic alphabetical order directly into buf.
	buf, rdLenIdx, err = appendDNSRRPrefix(buf, instanceName, dnsTypeTXT, dnsClassIN|0x8000, ttl)
	if err != nil {
		return nil, err
	}
	rdataStart = len(buf)
	buf = appendTXTKV(buf, "arch", archName)
	buf = appendTXTKV(buf, "host", info.HostID)
	buf = appendTXTKV(buf, "hostname", hostname)
	if info.HTTPPort > 0 && info.HTTPPort <= 65535 {
		buf = appendTXTIntKV(buf, "hport", info.HTTPPort)
	}
	buf = appendTXTKV(buf, "mesh", info.MeshID)
	if info.MeshPeers > 0 {
		buf = appendTXTIntKV(buf, "mesh_peers", info.MeshPeers)
	}
	if info.MeshPort > 0 && info.MeshPort <= 65535 {
		buf = appendTXTIntKV(buf, "mport", info.MeshPort)
	}
	buf = appendTXTKV(buf, "name", displayName)
	buf = appendTXTKV(buf, "os", osName)
	buf = appendTXTKV(buf, "peer", peerID)
	if port > 0 {
		buf = appendTXTIntKV(buf, "port", int(port))
	}
	buf = appendTXTKV(buf, "service", svcKind)
	buf = appendTXTKV(buf, "tier", info.PriorityTier)
	buf = appendTXTKV(buf, "v", "1")
	buf = appendTXTKV(buf, "ver", info.Version)
	if len(buf) == rdataStart {
		buf = append(buf, 0)
	}
	binary.BigEndian.PutUint16(buf[rdLenIdx:rdLenIdx+2], uint16(len(buf)-rdataStart))

	// 4. A records: hostTarget -> ipv4s
	for _, ip4 := range ipv4s {
		buf, rdLenIdx, err = appendDNSRRPrefix(buf, hostTarget, dnsTypeA, dnsClassIN|0x8000, ttl)
		if err != nil {
			return nil, err
		}
		buf = append(buf, ip4[0], ip4[1], ip4[2], ip4[3])
		binary.BigEndian.PutUint16(buf[rdLenIdx:rdLenIdx+2], 4)
	}
	return buf, nil
}
func isMDNSQueryForPebble(pkt []byte) bool {
	matched, _, _ := parseMDNSQueryForPebble(pkt)
	return matched
}
func parseMDNSQueryForPebble(pkt []byte) (matched bool, wantsUnicast bool, txID uint16) {
	return parseMDNSQueryForServices(pkt, knownMDNSServiceTypes)
}

func parseMDNSQueryForServices(pkt []byte, serviceTypes []string) (matched bool, wantsUnicast bool, txID uint16) {
	if len(pkt) < 12 {
		return false, false, 0
	}
	if flags := binary.BigEndian.Uint16(pkt[2:4]); flags&0x8000 != 0 {
		return false, false, 0
	}
	if len(serviceTypes) == 0 {
		serviceTypes = knownMDNSServiceTypes
	}
	txID = binary.BigEndian.Uint16(pkt[0:2])
	qdCount, offset := int(binary.BigEndian.Uint16(pkt[4:6])), 12
	for i := 0; i < qdCount; i++ {
		name, next, err := decodeDNSName(pkt, offset)
		if err != nil || next+4 > len(pkt) {
			return matched, wantsUnicast, txID
		}
		qtype, qclass := binary.BigEndian.Uint16(pkt[next:next+2]), binary.BigEndian.Uint16(pkt[next+2:next+4])
		offset = next + 4
		lower, hit := strings.ToLower(name), false
		if strings.HasPrefix(lower, "pebble-") && strings.HasSuffix(lower, ".local.") && (qtype == dnsTypeA || qtype == dnsTypeANY) {
			hit = true
		} else {
			for _, st := range serviceTypes {
				svcLower := strings.ToLower(normalizeMDNSServiceType(st))
				if lower == svcLower && (qtype == dnsTypePTR || qtype == dnsTypeANY) {
					hit = true
					break
				}
				if strings.HasSuffix(lower, "."+svcLower) && (qtype == dnsTypeSRV || qtype == dnsTypeTXT || qtype == dnsTypeANY) {
					hit = true
					break
				}
			}
		}
		if hit {
			matched = true
			zzSet(qclass&0x8000 != 0, &wantsUnicast, true)
		}
	}
	return matched, wantsUnicast, txID
}
func skipDNSName(msg []byte, offset int) (int, error) {
	cur := offset
	for {
		if cur >= len(msg) {
			return offset, errors.New("truncated dns name")
		}
		length := int(msg[cur])
		if length == 0 {
			return cur + 1, nil
		}
		if length&0xC0 == 0xC0 {
			if cur+1 >= len(msg) {
				return offset, errors.New("truncated dns pointer")
			}
			return cur + 2, nil
		}
		cur += 1 + length
		if cur > len(msg) {
			return offset, errors.New("truncated dns label")
		}
	}
}

func decodeDNSNameLower(msg []byte, offset int, dst []byte) ([]byte, int, error) {
	if offset < 0 || offset >= len(msg) {
		return nil, offset, errors.New("dns name offset out of range")
	}
	out := dst[:0]
	cur, nextOffset, jumps := offset, -1, 0
	for {
		if cur >= len(msg) {
			return nil, offset, errors.New("truncated dns name")
		}
		length := int(msg[cur])
		if length == 0 {
			if nextOffset < 0 {
				nextOffset = cur + 1
			}
			break
		}
		if length&0xC0 == 0xC0 {
			if cur+1 >= len(msg) {
				return nil, offset, errors.New("truncated dns pointer")
			}
			ptr := int(binary.BigEndian.Uint16(msg[cur:cur+2]) & 0x3FFF)
			if ptr >= len(msg) {
				return nil, offset, errors.New("invalid dns pointer")
			}
			if nextOffset < 0 {
				nextOffset = cur + 2
			}
			cur = ptr
			jumps++
			if jumps > 16 {
				return nil, offset, errors.New("dns pointer loop")
			}
			continue
		}
		cur++
		if cur+length > len(msg) {
			return nil, offset, errors.New("truncated dns label")
		}
		for i := 0; i < length; i++ {
			c := msg[cur+i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			out = append(out, c)
		}
		out = append(out, '.')
		cur += length
	}
	if len(out) == 0 {
		out = append(out, '.')
	}
	return out, nextOffset, nil
}

// packetHasPebbleLabel performs a SIMD-accelerated zero-alloc scan for DNS length-prefixed
// "_pebble" (and optionally "_pebble-remote" / "_pebble-desktop") labels inside an mDNS packet.
func packetHasPebbleLabel(pkt []byte, pebbleOnly bool) bool {
	pos := 12
	for pos < len(pkt) {
		rel := bytes.IndexByte(pkt[pos:], '_')
		if rel < 0 {
			return false
		}
		idx := pos + rel
		if idx > 12 {
			lblLen := pkt[idx-1]
			if lblLen == 7 && idx+7 <= len(pkt) && asciiEqualFoldBytes(pkt[idx:idx+7], "_pebble") {
				return true
			}
			if !pebbleOnly {
				if lblLen == 14 && idx+14 <= len(pkt) && asciiEqualFoldBytes(pkt[idx:idx+14], "_pebble-remote") {
					return true
				}
				if lblLen == 15 && idx+15 <= len(pkt) && asciiEqualFoldBytes(pkt[idx:idx+15], "_pebble-desktop") {
					return true
				}
			}
		}
		pos = idx + 1
	}
	return false
}

func trimASCIIBytes(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}

func parsePositiveIntBytes(b []byte) int {
	b = trimASCIIBytes(b)
	if len(b) == 0 {
		return 0
	}
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
		if n > 1<<30 {
			return 0
		}
	}
	return n
}

func parsePeerIDBytes(raw []byte) (canonical string, isFull bool) {
	b := trimASCIIBytes(raw)
	if len(b) >= 5 && (asciiEqualFoldBytes(b[:5], "peer:")) {
		b = b[5:]
	}
	if len(b) != 64 {
		return string(b), false
	}
	nonZero := false
	hasUpper := false
	for i := 0; i < 64; i++ {
		c := b[i]
		switch {
		case c >= '0' && c <= '9':
			if c != '0' {
				nonZero = true
			}
		case c >= 'a' && c <= 'f':
			nonZero = true
		case c >= 'A' && c <= 'F':
			nonZero = true
			hasUpper = true
		default:
			return string(b), false
		}
	}
	if !nonZero {
		return string(b), false
	}
	if !hasUpper {
		return string(b), true
	}
	var lower [64]byte
	for i := 0; i < 64; i++ {
		c := b[i]
		if c >= 'A' && c <= 'F' {
			c += 'a' - 'A'
		}
		lower[i] = c
	}
	return string(lower[:]), true
}

func formatIPv4Port(ip4 [4]byte, port int) string {
	var buf [24]byte
	b := buf[:0]
	b = strconv.AppendInt(b, int64(ip4[0]), 10)
	b = append(b, '.')
	b = strconv.AppendInt(b, int64(ip4[1]), 10)
	b = append(b, '.')
	b = strconv.AppendInt(b, int64(ip4[2]), 10)
	b = append(b, '.')
	b = strconv.AppendInt(b, int64(ip4[3]), 10)
	b = append(b, ':')
	b = strconv.AppendInt(b, int64(port), 10)
	return string(b)
}

type parsedMDNSTXT struct {
	peer      []byte
	mesh      []byte
	host      []byte
	name      []byte
	hostname  []byte
	os        []byte
	arch      []byte
	service   []byte
	tier      []byte
	ver       []byte
	meshPort  int
	httpPort  int
	txtPort   int
	meshPeers int
	hasAny    bool
}

func parseMDNSTXTBytes(rdata []byte) parsedMDNSTXT {
	var out parsedMDNSTXT
	i := 0
	for i < len(rdata) {
		n := int(rdata[i])
		i++
		if n == 0 {
			continue
		}
		if i+n > len(rdata) {
			break
		}
		item := rdata[i : i+n]
		i += n
		eq := bytes.IndexByte(item, '=')
		if eq <= 0 {
			continue
		}
		k := trimASCIIBytes(item[:eq])
		v := trimASCIIBytes(item[eq+1:])
		if len(k) == 0 {
			continue
		}
		out.hasAny = true
		switch len(k) {
		case 2:
			if asciiEqualFoldBytes(k, "os") {
				out.os = v
			}
		case 3:
			if asciiEqualFoldBytes(k, "ver") {
				out.ver = v
			}
		case 4:
			switch {
			case asciiEqualFoldBytes(k, "peer"):
				out.peer = v
			case asciiEqualFoldBytes(k, "mesh"):
				out.mesh = v
			case asciiEqualFoldBytes(k, "host"):
				out.host = v
			case asciiEqualFoldBytes(k, "name"):
				out.name = v
			case asciiEqualFoldBytes(k, "arch"):
				out.arch = v
			case asciiEqualFoldBytes(k, "tier"):
				out.tier = v
			case asciiEqualFoldBytes(k, "port"):
				out.txtPort = parsePositiveIntBytes(v)
			}
		case 5:
			switch {
			case asciiEqualFoldBytes(k, "mport"):
				out.meshPort = parsePositiveIntBytes(v)
			case asciiEqualFoldBytes(k, "hport"):
				out.httpPort = parsePositiveIntBytes(v)
			}
		case 7:
			if asciiEqualFoldBytes(k, "service") {
				out.service = v
			}
		case 8:
			if asciiEqualFoldBytes(k, "hostname") {
				out.hostname = v
			}
		case 10:
			if asciiEqualFoldBytes(k, "mesh_peers") {
				out.meshPeers = parsePositiveIntBytes(v)
			}
		}
	}
	return out
}

func matchAllowedServiceExact(lowerName []byte, allowed []string) (string, bool) {
	for _, st := range allowed {
		if len(lowerName) == len(st) && asciiEqualFoldBytes(lowerName, st) {
			return st, true
		}
	}
	return "", false
}

func matchAllowedServiceSuffix(lowerName []byte, allowed []string) (string, bool) {
	for _, st := range allowed {
		if len(lowerName) > len(st)+1 && lowerName[len(lowerName)-len(st)-1] == '.' && asciiEqualFoldBytes(lowerName[len(lowerName)-len(st):], st) {
			return st, true
		}
	}
	return "", false
}

func ParseMDNSResponsePacket(pkt []byte, srcIP net.IP) ([]LANDiscoveredPeer, bool) {
	if len(pkt) < 12 || binary.BigEndian.Uint16(pkt[2:4])&0x8000 == 0 || !packetHasPebbleLabel(pkt, false) {
		return nil, false
	}
	return parseMDNSResponsePacketInternal(pkt, srcIP, knownMDNSServiceTypes)
}

// ParseMDNSResponsePacketForServices parses an mDNS response packet restricted to the given
// service types (defaulting to knownMDNSServiceTypes when empty), with zero-alloc fast-path
// rejection for non-matching packets.
func ParseMDNSResponsePacketForServices(pkt []byte, srcIP net.IP, serviceTypes ...string) ([]LANDiscoveredPeer, bool) {
	if len(pkt) < 12 || binary.BigEndian.Uint16(pkt[2:4])&0x8000 == 0 {
		return nil, false
	}
	if len(serviceTypes) == 0 {
		if !packetHasPebbleLabel(pkt, false) {
			return nil, false
		}
		return parseMDNSResponsePacketInternal(pkt, srcIP, knownMDNSServiceTypes)
	}
	if len(serviceTypes) == 1 && (serviceTypes[0] == MDNSServiceType || asciiEqualFoldString(normalizeMDNSServiceType(serviceTypes[0]), MDNSServiceType)) {
		if !packetHasPebbleLabel(pkt, true) {
			return nil, false
		}
		var one [1]string
		one[0] = MDNSServiceType
		return parseMDNSResponsePacketInternal(pkt, srcIP, one[:])
	}
	var allowedBuf [4]string
	allowed := allowedBuf[:0]
	allPebbleFamily := true
	for _, raw := range serviceTypes {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		norm := lowerASCIIStr(normalizeMDNSServiceType(raw))
		allowed = append(allowed, norm)
		if norm != MDNSServiceType && norm != MDNSRemoteDesktopServiceType && norm != MDNSDesktopLegacyServiceType {
			allPebbleFamily = false
		}
	}
	if len(allowed) == 0 {
		if !packetHasPebbleLabel(pkt, false) {
			return nil, false
		}
		return parseMDNSResponsePacketInternal(pkt, srcIP, knownMDNSServiceTypes)
	}
	pebbleOnly := len(allowed) == 1 && allowed[0] == MDNSServiceType
	if allPebbleFamily && !packetHasPebbleLabel(pkt, pebbleOnly) {
		return nil, false
	}
	return parseMDNSResponsePacketInternal(pkt, srcIP, allowed)
}

func parseMDNSResponsePacketInternal(pkt []byte, srcIP net.IP, allowed []string) ([]LANDiscoveredPeer, bool) {
	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	nsCount := int(binary.BigEndian.Uint16(pkt[8:10]))
	arCount := int(binary.BigEndian.Uint16(pkt[10:12]))
	offset := 12
	for i := 0; i < qdCount; i++ {
		next, err := skipDNSName(pkt, offset)
		if err != nil || next+4 > len(pkt) {
			return nil, false
		}
		offset = next + 4
	}

	type ptrRec struct {
		instStart, instEnd int
		ttl                uint32
	}
	type srvRec struct {
		instStart, instEnd     int
		targetStart, targetEnd int
		port                   int
		ttl                    uint32
	}
	type txtRec struct {
		instStart, instEnd int
		svcType            string
		rdata              []byte
	}
	type hostRec struct {
		nameStart, nameEnd int
		isV4               bool
		ip4                [4]byte
		ip16               [16]byte
	}

	var ptrBuf [4]ptrRec
	var srvBuf [4]srvRec
	var txtBuf [4]txtRec
	var hostBuf [4]hostRec
	ptrs := ptrBuf[:0]
	srvs := srvBuf[:0]
	txts := txtBuf[:0]
	hosts := hostBuf[:0]

	var nameArenaBuf [512]byte
	nameArena := nameArenaBuf[:0]
	var nameScratch [256]byte
	var targetScratch [256]byte

	totalRR := anCount + nsCount + arCount
	for i := 0; i < totalRR; i++ {
		lowerName, next, err := decodeDNSNameLower(pkt, offset, nameScratch[:0])
		if err != nil || next+10 > len(pkt) {
			break
		}
		rrType := binary.BigEndian.Uint16(pkt[next : next+2])
		ttl := binary.BigEndian.Uint32(pkt[next+4 : next+8])
		rdLen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
		rdataStart := next + 10
		if rdataStart+rdLen > len(pkt) {
			break
		}
		rdata := pkt[rdataStart : rdataStart+rdLen]
		offset = rdataStart + rdLen

		switch rrType {
		case dnsTypePTR:
			if _, ok := matchAllowedServiceExact(lowerName, allowed); ok {
				if target, _, perr := decodeDNSNameLower(pkt, rdataStart, targetScratch[:0]); perr == nil {
					s := len(nameArena)
					nameArena = append(nameArena, target...)
					ptrs = append(ptrs, ptrRec{instStart: s, instEnd: len(nameArena), ttl: ttl})
				}
			}
		case dnsTypeSRV:
			if rdLen >= 6 {
				if _, ok := matchAllowedServiceSuffix(lowerName, allowed); ok {
					port := int(binary.BigEndian.Uint16(rdata[4:6]))
					if target, _, serr := decodeDNSNameLower(pkt, rdataStart+6, targetScratch[:0]); serr == nil {
						is := len(nameArena)
						nameArena = append(nameArena, lowerName...)
						ie := len(nameArena)
						ts := ie
						nameArena = append(nameArena, target...)
						srvs = append(srvs, srvRec{instStart: is, instEnd: ie, targetStart: ts, targetEnd: len(nameArena), port: port, ttl: ttl})
					}
				}
			}
		case dnsTypeTXT:
			if svcType, ok := matchAllowedServiceSuffix(lowerName, allowed); ok {
				is := len(nameArena)
				nameArena = append(nameArena, lowerName...)
				txts = append(txts, txtRec{instStart: is, instEnd: len(nameArena), svcType: svcType, rdata: rdata})
			}
		case dnsTypeA:
			if rdLen == 4 {
				ns := len(nameArena)
				nameArena = append(nameArena, lowerName...)
				var rec hostRec
				rec.nameStart = ns
				rec.nameEnd = len(nameArena)
				rec.isV4 = true
				copy(rec.ip4[:], rdata)
				hosts = append(hosts, rec)
			}
		case dnsTypeAAAA:
			if rdLen == 16 {
				ip := net.IP(rdata)
				if !ip.IsLinkLocalUnicast() {
					ns := len(nameArena)
					nameArena = append(nameArena, lowerName...)
					var rec hostRec
					rec.nameStart = ns
					rec.nameEnd = len(nameArena)
					rec.isV4 = false
					copy(rec.ip16[:], rdata)
					hosts = append(hosts, rec)
				}
			}
		}
	}

	if len(txts) == 0 {
		return nil, false
	}

	nowStr := cachedNowRFC3339()
	out := make([]LANDiscoveredPeer, 0, len(txts))

	for ti := range txts {
		inst := nameArena[txts[ti].instStart:txts[ti].instEnd]
		// Goodbye PTR with ttl == 0 cancels this instance.
		isGoodbye := false
		for pi := range ptrs {
			if ptrs[pi].ttl == 0 && bytes.Equal(nameArena[ptrs[pi].instStart:ptrs[pi].instEnd], inst) {
				isGoodbye = true
				break
			}
		}
		if isGoodbye {
			continue
		}

		kv := parseMDNSTXTBytes(txts[ti].rdata)
		if !kv.hasAny || len(kv.peer) == 0 {
			continue
		}

		canonicalPeerID, isFullPeerID := parsePeerIDBytes(kv.peer)
		detectedSvcType := txts[ti].svcType
		isRemoteDesktopSvc := detectedSvcType == MDNSRemoteDesktopServiceType || detectedSvcType == MDNSDesktopLegacyServiceType
		if !isFullPeerID && !isRemoteDesktopSvc {
			continue
		}

		meshPort := kv.meshPort
		httpPort := kv.httpPort
		txtPort := kv.txtPort
		meshPeers := kv.meshPeers

		var srvTarget []byte
		var srvPort int
		for si := range srvs {
			if bytes.Equal(nameArena[srvs[si].instStart:srvs[si].instEnd], inst) {
				srvTarget = nameArena[srvs[si].targetStart:srvs[si].targetEnd]
				srvPort = srvs[si].port
				break
			}
		}

		if isRemoteDesktopSvc {
			if httpPort <= 0 && txtPort > 0 {
				httpPort = txtPort
			}
			if httpPort <= 0 && srvPort > 0 {
				httpPort = srvPort
			}
		} else {
			if meshPort <= 0 && srvPort > 0 {
				meshPort = srvPort
			}
		}

		connectPort := meshPort
		if connectPort <= 0 {
			connectPort = httpPort
		}
		if connectPort <= 0 || connectPort > 65535 {
			continue
		}

		var addrs []string
		if len(srvTarget) > 0 {
			for hi := range hosts {
				if !bytes.Equal(nameArena[hosts[hi].nameStart:hosts[hi].nameEnd], srvTarget) {
					continue
				}
				var addr string
				if hosts[hi].isV4 {
					addr = formatIPv4Port(hosts[hi].ip4, connectPort)
				} else {
					addr = net.JoinHostPort(net.IP(hosts[hi].ip16[:]).String(), strconv.Itoa(connectPort))
				}
				addrs = appendUniqueAddr(addrs, addr)
			}
		}
		if len(addrs) == 0 && srcIP != nil {
			if ip4 := srcIP.To4(); ip4 != nil {
				var b4 [4]byte
				copy(b4[:], ip4)
				addrs = append(addrs, formatIPv4Port(b4, connectPort))
			} else if !srcIP.IsLinkLocalUnicast() {
				addrs = append(addrs, net.JoinHostPort(srcIP.String(), strconv.Itoa(connectPort)))
			}
		}
		if len(addrs) == 0 {
			continue
		}

		meshLink := ""
		if isFullPeerID && meshPort > 0 {
			meshLink = "mesh://" + canonicalPeerID + "@" + addrs[0]
		}

		name := string(kv.name)
		if name == "" {
			if isFullPeerID && len(canonicalPeerID) >= 12 {
				name = canonicalPeerID[:12]
			} else {
				name = canonicalPeerID
			}
		}

		out = append(out, LANDiscoveredPeer{
			PeerID:       canonicalPeerID,
			MeshID:       string(kv.mesh),
			HostID:       string(kv.host),
			Name:         name,
			Hostname:     string(kv.hostname),
			OS:           string(kv.os),
			Arch:         string(kv.arch),
			Service:      string(kv.service),
			ServiceType:  detectedSvcType,
			PriorityTier: string(kv.tier),
			MeshPort:     meshPort,
			HTTPPort:     httpPort,
			MeshPeers:    meshPeers,
			Version:      string(kv.ver),
			Addrs:        addrs,
			MeshLink:     meshLink,
			LastSeenAt:   nowStr,
		})
	}
	return out, len(out) > 0
}
func listenMDNSPacketConn() (*net.UDPConn, error) {
	lc := net.ListenConfig{
		Control: func(_, _ string, c syscall.RawConn) error {
			var sockErr error
			_ = c.Control(func(fd uintptr) { sockErr = setReuseSocketOptions(fd) })
			return sockErr
		},
	}
	pc, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf("0.0.0.0:%d", MDNSPort))
	if err != nil {
		return nil, err
	}
	uc, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return nil, errors.New("unexpected packet conn type")
	}
	joinMDNSGroup(uc)
	return uc, nil
}

type LANDiscoveryAdvertiser struct {
	infoFn func() (LANServiceInfo, bool)
	onPeer func(LANDiscoveredPeer)
	mu     sync.Mutex
	conn   *net.UDPConn
	mcast  *net.UDPAddr
	native *nativeBonjourRegistrar
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
}

func StartLANDiscoveryAdvertiser(infoFn func() (LANServiceInfo, bool)) (*LANDiscoveryAdvertiser, error) {
	return StartLANDiscoveryAdvertiserWithObserver(infoFn, nil)
}
func StartLANDiscoveryAdvertiserWithObserver(infoFn func() (LANServiceInfo, bool), onPeer func(LANDiscoveredPeer)) (*LANDiscoveryAdvertiser, error) {
	if infoFn == nil {
		return nil, errors.New("info provider is required")
	}
	conn, err := listenMDNSPacketConn()
	if err != nil {
		return nil, err
	}
	mcast := &net.UDPAddr{IP: net.ParseIP(MDNSMulticastIP4), Port: MDNSPort}
	ctx, cancel := context.WithCancel(context.Background())
	adv := &LANDiscoveryAdvertiser{
		infoFn: infoFn,
		onPeer: onPeer,
		conn:   conn,
		mcast:  mcast,
		native: newNativeBonjourRegistrar(),
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go adv.loop(ctx)
	return adv, nil
}
func (a *LANDiscoveryAdvertiser) announce(ttl uint32) {
	info, ok := a.infoFn()
	if !ok {
		return
	}
	if ttl > 0 && a.native != nil && a.native.Sync(info) {
		return
	}
	for _, svcType := range info.allServiceTypes() {
		pkt, err := BuildMDNSResponsePacketForService(info, svcType, ttl)
		if err != nil {
			continue
		}
		writeMDNSMulticast(a.conn, pkt, a.mcast)
	}
}
func (a *LANDiscoveryAdvertiser) replyUnicast(dst *net.UDPAddr, txID uint16) {
	if dst == nil {
		return
	}
	info, ok := a.infoFn()
	if !ok {
		return
	}
	for _, svcType := range info.allServiceTypes() {
		pkt, err := BuildMDNSResponsePacketForService(info, svcType, mdnsDefaultTTL)
		if err != nil || len(pkt) < 12 {
			continue
		}
		if dst.Port != MDNSPort && txID != 0 {
			binary.BigEndian.PutUint16(pkt[0:2], txID)
		}
		_, _ = a.conn.WriteToUDP(pkt, dst)
	}
}
func lanIPsFingerprint(ips []net.IP) string {
	if len(ips) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ips))
	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil {
			parts = append(parts, ip4.String())
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}
func (a *LANDiscoveryAdvertiser) loop(ctx context.Context) {
	defer close(a.done)
	a.announce(mdnsDefaultTTL)
	lastIPFP := lanIPsFingerprint(CollectLANIPv4s())
	announceTicker := time.NewTicker(30 * time.Second)
	defer announceTicker.Stop()
	ifaceTicker := time.NewTicker(5 * time.Second)
	defer ifaceTicker.Stop()
	go func() {
		for _, delay := range []time.Duration{100 * time.Millisecond, 300 * time.Millisecond} {
			t := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
				a.announce(mdnsDefaultTTL)
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ifaceTicker.C:
				curFP := lanIPsFingerprint(CollectLANIPv4s())
				if curFP != lastIPFP {
					lastIPFP = curFP
					joinMDNSGroup(a.conn)
					a.announce(mdnsDefaultTTL)
				}
			case <-announceTicker.C:
				a.announce(mdnsDefaultTTL)
			}
		}
	}()
	buf := make([]byte, 4096)
	for {
		_ = a.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, src, err := a.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		if n > 0 {
			var svcs []string
			if info, okInfo := a.infoFn(); okInfo {
				svcs = info.allServiceTypes()
			}
			if matched, wantsUnicast, txID := parseMDNSQueryForServices(buf[:n], svcs); matched {
				a.announce(mdnsDefaultTTL)
				if src != nil && (wantsUnicast || src.Port != MDNSPort) {
					a.replyUnicast(src, txID)
				}
			} else if a.onPeer != nil {
				var srcIP net.IP
				if src != nil {
					srcIP = src.IP
				}
				if peers, ok := ParseMDNSResponsePacketForServices(buf[:n], srcIP, MDNSServiceType); ok {
					selfPeerID := ""
					if info, okInfo := a.infoFn(); okInfo {
						selfPeerID = strings.TrimSpace(info.PeerID)
					}
					for _, p := range peers {
						if !IsValidPebbleMeshPeer(p) {
							continue
						}
						if selfPeerID != "" && strings.EqualFold(strings.TrimSpace(p.PeerID), selfPeerID) {
							continue
						}
						a.onPeer(p)
					}
				}
			}
		}
	}
}
func (a *LANDiscoveryAdvertiser) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	a.mu.Unlock()
	if a.native != nil {
		a.native.Close()
	}
	a.announce(0)
	a.cancel()
	err := a.conn.Close()
	<-a.done
	return err
}
func BrowseLANPeers(ctx context.Context, timeout time.Duration, excludePeerID string) ([]LANDiscoveredPeer, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	zzSet(timeout <= 0, &timeout, 1800*time.Millisecond)
	bctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	uconn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, err
	}
	defer func() { _ = uconn.Close() }()
	mconn, _ := listenMDNSPacketConn()
	if mconn != nil {
		defer func() { _ = mconn.Close() }()
	}
	quQuery, err := buildMDNSQueryPacket(MDNSServiceType, true)
	if err != nil {
		return nil, err
	}
	qmQuery, err := buildMDNSQueryPacket(MDNSServiceType, false)
	if err != nil {
		return nil, err
	}
	mcast := &net.UDPAddr{IP: net.ParseIP(MDNSMulticastIP4), Port: MDNSPort}
	sendQueries := func() {
		writeMDNSMulticast(uconn, quQuery, mcast)
		if mconn != nil {
			writeMDNSMulticast(mconn, qmQuery, mcast)
		}
	}
	sendQueries()
	go func() {
		t := time.NewTimer(450 * time.Millisecond)
		defer t.Stop()
		select {
		case <-t.C:
			sendQueries()
		case <-bctx.Done():
		}
	}()
	exclude := strings.ToLower(strings.TrimSpace(excludePeerID))
	var foundMu sync.Mutex
	found := make(map[string]LANDiscoveredPeer, 8)
	ingestPacket := func(data []byte, src *net.UDPAddr) {
		var srcIP net.IP
		if src != nil {
			srcIP = src.IP
		}
		peers, ok := ParseMDNSResponsePacketForServices(data, srcIP, MDNSServiceType)
		if !ok {
			return
		}
		foundMu.Lock()
		defer foundMu.Unlock()
		for _, p := range peers {
			if !IsValidPebbleMeshPeer(p) {
				continue
			}
			key := lowerASCIIStr(strings.TrimSpace(p.PeerID))
			if key == "" || (exclude != "" && key == exclude) {
				continue
			}
			if prev, exists := found[key]; exists {
				mergeLANPeer(&prev, p)
				found[key] = prev
			} else {
				found[key] = p
			}
		}
	}
	readLoop := func(c *net.UDPConn) {
		buf := make([]byte, 4096)
		for {
			dl, _ := bctx.Deadline()
			_ = c.SetReadDeadline(dl)
			n, src, rerr := c.ReadFromUDP(buf)
			if rerr != nil {
				return
			}
			if n > 0 {
				ingestPacket(buf[:n], src)
			}
		}
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		readLoop(uconn)
	}()
	if mconn != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			readLoop(mconn)
		}()
	}
	wg.Wait()
	rawOut := make([]LANDiscoveredPeer, 0, len(found))
	for _, p := range found {
		rawOut = append(rawOut, p)
	}
	out := DeduplicateLANPeers(rawOut)
	sort.Slice(out, func(i, j int) bool {
		if ri, rj := tierSortRank(out[i].PriorityTier), tierSortRank(out[j].PriorityTier); ri != rj {
			return ri < rj
		}
		return asciiLessFold(out[i].Name, out[j].Name)
	})
	return out, nil
}
