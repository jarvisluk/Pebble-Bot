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
	"slices"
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

// CleanDisplayHostname strips trailing ".local" / ".local.", Bonjour collision
// suffixes such as " (2)" / " (3)", and whitespace for clean UI display.
func CleanDisplayHostname(raw string) string {
	s := strings.TrimSpace(raw)
	for {
		if hasSuffixFoldASCII(s, ".local.") {
			s = strings.TrimSpace(s[:len(s)-len(".local.")])
			continue
		}
		if hasSuffixFoldASCII(s, ".local") {
			s = strings.TrimSpace(s[:len(s)-len(".local")])
			continue
		}
		if stripped, ok := stripBonjourCollisionSuffix(s); ok {
			s = stripped
			continue
		}
		break
	}
	return s
}

func stripBonjourCollisionSuffix(s string) (string, bool) {
	n := len(s)
	if n < 5 || s[n-1] != ')' {
		return s, false
	}
	i := n - 2
	digits := 0
	val := 0
	mul := 1
	for i >= 0 && s[i] >= '0' && s[i] <= '9' {
		digits++
		if digits > 3 {
			return s, false
		}
		val += int(s[i]-'0') * mul
		mul *= 10
		i--
	}
	// Bonjour appends " (2)", " (3)", ... (digits >= 1, no leading zero, value >= 2).
	if digits == 0 || val < 2 || s[i+1] == '0' {
		return s, false
	}
	if i < 2 || s[i] != '(' || s[i-1] != ' ' {
		return s, false
	}
	base := strings.TrimSpace(s[:i-1])
	if base == "" {
		return s, false
	}
	return base, true
}

func hasSuffixFoldASCII(s, lowerSuffix string) bool {
	if len(s) < len(lowerSuffix) {
		return false
	}
	off := len(s) - len(lowerSuffix)
	for i := 0; i < len(lowerSuffix); i++ {
		c := s[off+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerSuffix[i] {
			return false
		}
	}
	return true
}

func hasSuffixFoldASCIIBytes(b []byte, lowerSuffix string) bool {
	if len(b) < len(lowerSuffix) {
		return false
	}
	off := len(b) - len(lowerSuffix)
	for i := 0; i < len(lowerSuffix); i++ {
		c := b[off+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerSuffix[i] {
			return false
		}
	}
	return true
}

func equalFoldASCIIBytes(b []byte, lowerTarget string) bool {
	if len(b) != len(lowerTarget) {
		return false
	}
	for i := 0; i < len(lowerTarget); i++ {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerTarget[i] {
			return false
		}
	}
	return true
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func compareFoldASCII(a, b string) int {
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
		if ca < cb {
			return -1
		}
		if ca > cb {
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func trimSpaceBytes(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}

func parseUintBytes(b []byte) (int, bool) {
	b = trimSpaceBytes(b)
	if len(b) == 0 || len(b) > 9 {
		return 0, false
	}
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

type rfc3339CacheEntry struct {
	sec int64
	str string
}

var rfc3339SecondCache atomic.Pointer[rfc3339CacheEntry]

func cachedRFC3339Now() string {
	sec := time.Now().Unix()
	if cur := rfc3339SecondCache.Load(); cur != nil && cur.sec == sec {
		return cur.str
	}
	str := time.Unix(sec, 0).UTC().Format(time.RFC3339)
	rfc3339SecondCache.Store(&rfc3339CacheEntry{sec: sec, str: str})
	return str
}

func normalizeMDNSServiceType(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return MDNSServiceType
	}
	if equalFoldASCII(s, MDNSServiceType) {
		return MDNSServiceType
	}
	if equalFoldASCII(s, MDNSRemoteDesktopServiceType) {
		return MDNSRemoteDesktopServiceType
	}
	if equalFoldASCII(s, MDNSDesktopLegacyServiceType) {
		return MDNSDesktopLegacyServiceType
	}
	s = strings.TrimSuffix(s, ".")
	if !hasSuffixFoldASCII(s, ".local") {
		s += ".local"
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
	// Zero-alloc fast path when already clean ASCII within 60 bytes.
	if len(s) <= 60 {
		clean := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c < 0x20 || c >= 0x7f || c == '.' {
				clean = false
				break
			}
		}
		if clean {
			return s
		}
	}
	var b strings.Builder
	b.Grow(min(len(s), 60))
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
	svc := strings.ToLower(normalizeMDNSServiceType(serviceType))
	if svc == MDNSRemoteDesktopServiceType || svc == MDNSDesktopLegacyServiceType {
		if info.HTTPPort > 0 && info.HTTPPort <= 65535 {
			return uint16(info.HTTPPort)
		}
		if info.MeshPort > 0 && info.MeshPort <= 65535 {
			return uint16(info.MeshPort)
		}
		return 0
	}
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
	MeshSize    int      `json:"meshSize,omitempty"`
	Scheme      string   `json:"scheme,omitempty"`
	Raw         string   `json:"raw,omitempty"`
}

// PairingDirection represents the automatic enrollment direction when one device scans another's unified QR code.
type PairingDirection string

const (
	PairingDirectionAlreadySameMesh PairingDirection = "same_mesh"
	PairingDirectionJoinTarget      PairingDirection = "join_target"
	PairingDirectionPullTarget      PairingDirection = "pull_target"
	PairingDirectionChoose          PairingDirection = "choose"
)

// ResolvePairingDirection decides the automatic pairing direction from both sides' cluster identity and peer counts:
//   - Same non-empty meshID => already in the same mesh.
//   - Local is standalone (<= 1) => join the scanned target's mesh (covers 1-vs-1 and standalone-joining-mesh).
//   - Local is in a multi-device mesh (> 1) and target is standalone (<= 1) => pull target into local's mesh.
//   - Both are in different multi-device meshes (> 1) => prompt the user to choose direction.
func ResolvePairingDirection(localMeshID string, localMeshSize int, targetMeshID string, targetMeshSize int) PairingDirection {
	lm := strings.TrimSpace(localMeshID)
	tm := strings.TrimSpace(targetMeshID)
	if lm != "" && tm != "" && strings.EqualFold(lm, tm) {
		return PairingDirectionAlreadySameMesh
	}
	if localMeshSize <= 0 {
		localMeshSize = 1
	}
	if targetMeshSize <= 0 {
		targetMeshSize = 1
	}
	if localMeshSize <= 1 {
		return PairingDirectionJoinTarget
	}
	if targetMeshSize <= 1 {
		return PairingDirectionPullTarget
	}
	return PairingDirectionChoose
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
	if p.MeshSize > 0 {
		q.Set("s", strconv.Itoa(p.MeshSize))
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
		meshSize := 1
		if rawSize := strings.TrimSpace(q.Get("s")); rawSize != "" {
			if n, err := strconv.Atoi(rawSize); err == nil && n > 0 {
				meshSize = n
			}
		}
		return InvitePayload{Version: ver, PeerID: peerStr, EnrollToken: strings.TrimSpace(q.Get("t")), Addrs: addrs, Relay: strings.TrimSpace(q.Get("r")), Tailcat: strings.TrimSpace(q.Get("tc")), Name: strings.TrimSpace(q.Get("n")), MeshID: strings.TrimSpace(q.Get("m")), MeshSize: meshSize, Scheme: "pebble", Raw: s}, nil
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
	s := strings.TrimSpace(tier)
	switch len(s) {
	case 7:
		if equalFoldASCII(s, "primary") {
			return 0
		}
	case 8:
		if equalFoldASCII(s, "standard") {
			return 1
		}
	case 9:
		if equalFoldASCII(s, "on_demand") {
			return 2
		}
	}
	return 3
}

func normalizePeerServiceType(serviceType, service string) string {
	s := strings.TrimSpace(serviceType)
	if s != "" {
		return normalizeMDNSServiceType(s)
	}
	if equalFoldASCII(strings.TrimSpace(service), "pebble-remote-desktop") {
		return MDNSRemoteDesktopServiceType
	}
	return MDNSServiceType
}

func asciiLowerIfNeeded(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func isAllHexASCII(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func parseIPv4HostPort(addr string) (ip4 [4]byte, port uint16, ok bool) {
	colon := strings.LastIndexByte(addr, ':')
	if colon <= 0 || colon >= len(addr)-1 {
		return ip4, 0, false
	}
	host := addr[:colon]
	portStr := addr[colon+1:]
	if len(portStr) == 0 || len(portStr) > 5 {
		return ip4, 0, false
	}
	pVal := 0
	for i := 0; i < len(portStr); i++ {
		c := portStr[i]
		if c < '0' || c > '9' {
			return ip4, 0, false
		}
		pVal = pVal*10 + int(c-'0')
	}
	if pVal > 65535 {
		return ip4, 0, false
	}
	// Parse dotted-quad IPv4 without allocations.
	octet := 0
	val := 0
	digits := 0
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c == '.' {
			if digits == 0 || octet >= 3 || val > 255 {
				return ip4, 0, false
			}
			ip4[octet] = byte(val)
			octet++
			val = 0
			digits = 0
			continue
		}
		if c < '0' || c > '9' {
			return ip4, 0, false
		}
		val = val*10 + int(c-'0')
		digits++
		if digits > 3 || val > 255 {
			return ip4, 0, false
		}
	}
	if octet != 3 || digits == 0 || val > 255 {
		return ip4, 0, false
	}
	ip4[3] = byte(val)
	return ip4, uint16(pVal), true
}

func classifyPeerAddr(addr string) (tier uint8, ip4 [4]byte, port uint16, isV4 bool) {
	if v4, p, ok := parseIPv4HostPort(addr); ok {
		switch {
		case v4[0] == 10 || (v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31) || (v4[0] == 192 && v4[1] == 168):
			return 0, v4, p, true
		case v4[0] == 127 || (v4[0] == 169 && v4[1] == 254):
			return 3, v4, p, true
		default:
			return 1, v4, p, true
		}
	}
	if len(addr) > 2 && addr[0] == '[' {
		if strings.HasPrefix(addr, "[::1]") ||
			(len(addr) >= 5 && (addr[1] == 'f' || addr[1] == 'F') && (addr[2] == 'e' || addr[2] == 'E') &&
				(addr[3] == '8' || addr[3] == '9' || addr[3] == 'a' || addr[3] == 'A' || addr[3] == 'b' || addr[3] == 'B')) {
			return 4, ip4, 0, false
		}
		return 2, ip4, 0, false
	}
	return 5, ip4, 0, false
}

func comparePeerAddrs(a, b string) int {
	ta, ipa, pa, v4a := classifyPeerAddr(a)
	tb, ipb, pb, v4b := classifyPeerAddr(b)
	if ta != tb {
		if ta < tb {
			return -1
		}
		return 1
	}
	if v4a && v4b {
		for i := 0; i < 4; i++ {
			if ipa[i] != ipb[i] {
				if ipa[i] < ipb[i] {
					return -1
				}
				return 1
			}
		}
		if pa != pb {
			if pa < pb {
				return -1
			}
			return 1
		}
		return 0
	}
	return strings.Compare(a, b)
}

func extractAddrHost(addr string) string {
	if len(addr) > 2 && addr[0] == '[' {
		if end := strings.IndexByte(addr, ']'); end > 1 {
			return addr[1:end]
		}
	}
	if colon := strings.LastIndexByte(addr, ':'); colon > 0 {
		return addr[:colon]
	}
	return addr
}

func mergeSortedPeerAddrs(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	// Fast path: single identical address already clean.
	if len(a) == 1 && len(b) == 1 && a[0] == b[0] && len(a[0]) > 0 && a[0][0] != ' ' && a[0][len(a[0])-1] != ' ' {
		return a
	}
	if len(b) == 0 && len(a) == 1 && len(a[0]) > 0 && a[0][0] != ' ' && a[0][len(a[0])-1] != ' ' {
		return a
	}
	merged := make([]string, 0, len(a)+len(b))
	addUnique := func(raw string) {
		s := strings.TrimSpace(raw)
		if s == "" {
			return
		}
		for _, existing := range merged {
			if existing == s {
				return
			}
		}
		merged = append(merged, s)
	}
	for _, s := range a {
		addUnique(s)
	}
	for _, s := range b {
		addUnique(s)
	}
	if len(merged) > 1 {
		slices.SortFunc(merged, comparePeerAddrs)
	}
	return merged
}

func peerMetadataScore(p LANDiscoveredPeer, isFullHex bool) int {
	score := 0
	if isFullHex {
		score += 100
	}
	score += (3 - tierSortRank(p.PriorityTier)) * 10
	if p.MeshID != "" {
		score += 4
	}
	if p.Hostname != "" {
		score += 2
	}
	if p.Version != "" {
		score += 2
	}
	if p.MeshPort > 0 {
		score += 2
	}
	if p.HTTPPort > 0 {
		score++
	}
	return score
}

func mergePeerAddrsUnsorted(dst, src []string) []string {
	if len(src) == 0 {
		return dst
	}
	if len(dst) == 0 {
		if len(src) == 1 {
			s := strings.TrimSpace(src[0])
			if s == src[0] && s != "" {
				return src
			}
		}
		out := make([]string, 0, len(src))
		for _, raw := range src {
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			dup := false
			for _, ex := range out {
				if ex == s {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, s)
			}
		}
		return out
	}
	// Check if all src addrs are already in dst (0 allocs fast path!).
	needAdd := 0
	for _, raw := range src {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		found := false
		for _, ex := range dst {
			if ex == s {
				found = true
				break
			}
		}
		if !found {
			needAdd++
		}
	}
	if needAdd == 0 {
		return dst
	}
	// Copy to a fresh slice only if we don't own spare capacity, so we never mutate caller's backing array.
	out := make([]string, len(dst), len(dst)+needAdd)
	copy(out, dst)
	for _, raw := range src {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		found := false
		for _, ex := range out {
			if ex == s {
				found = true
				break
			}
		}
		if !found {
			out = append(out, s)
		}
	}
	return out
}

func mergeDiscoveredPeersInPlace(dst, src *LANDiscoveredPeer) {
	dstPID := asciiLowerIfNeeded(strings.TrimSpace(dst.PeerID))
	srcPID := asciiLowerIfNeeded(strings.TrimSpace(src.PeerID))
	dstFull := len(dstPID) == 64 && isAllHexASCII(dstPID)
	srcFull := len(srcPID) == 64 && isAllHexASCII(srcPID)

	preferSrc := false
	dstTier, srcTier := tierSortRank(dst.PriorityTier), tierSortRank(src.PriorityTier)
	if srcTier != dstTier {
		preferSrc = srcTier < dstTier
	} else if src.LastSeenAt != "" && dst.LastSeenAt != "" && src.LastSeenAt != dst.LastSeenAt {
		preferSrc = src.LastSeenAt > dst.LastSeenAt
	} else {
		preferSrc = peerMetadataScore(*src, srcFull) > peerMetadataScore(*dst, dstFull)
	}

	mergedAddrs := mergePeerAddrsUnsorted(dst.Addrs, src.Addrs)
	if preferSrc {
		prev := *dst
		*dst = *src
		src = &prev
		dstPID, srcPID = srcPID, dstPID
		dstFull, srcFull = srcFull, dstFull
	}

	switch {
	case dstFull && !srcFull:
		dst.PeerID = dstPID
	case srcFull && !dstFull:
		dst.PeerID = srcPID
	case strings.TrimSpace(dst.PeerID) == "" && strings.TrimSpace(src.PeerID) != "":
		dst.PeerID = strings.TrimSpace(src.PeerID)
	}

	if dst.MeshID == "" {
		dst.MeshID = src.MeshID
	}
	if dst.HostID == "" {
		dst.HostID = src.HostID
	}
	if dst.Name == "" {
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
	if dst.PriorityTier == "" {
		dst.PriorityTier = src.PriorityTier
	}
	if dst.MeshPort <= 0 {
		dst.MeshPort = src.MeshPort
	}
	if dst.HTTPPort <= 0 {
		dst.HTTPPort = src.HTTPPort
	}
	if dst.MeshPeers <= 0 {
		dst.MeshPeers = src.MeshPeers
	}
	if dst.Version == "" {
		dst.Version = src.Version
	}
	if src.LastSeenAt > dst.LastSeenAt {
		dst.LastSeenAt = src.LastSeenAt
	}
	if dst.MeshLink == "" {
		dst.MeshLink = src.MeshLink
	}
	dst.Addrs = mergedAddrs
}

func peerIDsCompatible(pidA string, fullA, shortA bool, pidB string, fullB, shortB bool) bool {
	if pidA == "" || pidB == "" || pidA == pidB {
		return true
	}
	if fullA && shortB && strings.HasPrefix(pidA, pidB) {
		return true
	}
	if fullB && shortA && strings.HasPrefix(pidB, pidA) {
		return true
	}
	return false
}

func peersShareHostIP(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, xa := range a {
		ha := extractAddrHost(xa)
		if ha == "" {
			continue
		}
		for _, xb := range b {
			if ha == extractAddrHost(xb) {
				return true
			}
		}
	}
	return false
}

// DeduplicateLANPeers merges duplicate LAN peer records across:
//   - identical canonical PeerIDs (per normalized service type),
//   - short hex PeerID prefixes (e.g. 12-hex) folding into full 64-hex PeerIDs on the same service,
//   - identical (normalizedServiceType, hostIP, port) endpoints, and
//   - identical (normalizedServiceType, meshID, cleanedName/Hostname) entries produced by
//     Bonjour collision suffixes (" (2)", " (3)") or multi-NIC announcements.
//
// Addrs are merged and sorted deterministically (preferring private LAN IPv4 over
// link-local/IPv6), Bonjour suffixes are cleaned, and the highest-priority / freshest
// metadata is retained.
func DeduplicateLANPeers(peers []LANDiscoveredPeer) []LANDiscoveredPeer {
	n := len(peers)
	if n == 0 {
		return []LANDiscoveredPeer{}
	}
	if n == 1 {
		p := peers[0]
		if cleaned := CleanDisplayHostname(p.Name); cleaned != "" {
			p.Name = cleaned
		}
		if cleaned := CleanDisplayHostname(p.Hostname); cleaned != "" {
			p.Hostname = cleaned
		}
		if len(p.Addrs) > 1 {
			p.Addrs = mergeSortedPeerAddrs(p.Addrs, nil)
			pidStr := asciiLowerIfNeeded(strings.TrimSpace(p.PeerID))
			if p.MeshPort > 0 && len(p.Addrs) > 0 && len(pidStr) == 64 && isAllHexASCII(pidStr) {
				p.PeerID = pidStr
				p.MeshLink = "mesh://" + pidStr + "@" + p.Addrs[0]
			}
		}
		return []LANDiscoveredPeer{p}
	}

	type svcPeerKey struct {
		svc string
		pid string
	}
	type endpointKey struct {
		svc  string
		addr string
	}
	type meshNameKey struct {
		svc  string
		mesh string
		name string
	}
	type cluster struct {
		peer      LANDiscoveredPeer
		svc       string
		pidLower  string
		isFullHex bool
		isShort   bool
		alive     bool
	}

	mapHint := min(n, 16)
	if n > 32 {
		mapHint = n / 2
	}
	clusters := make([]cluster, 0, mapHint)
	parent := make([]int, 0, mapHint)
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}

	byPeerID := make(map[svcPeerKey]int, mapHint)
	byEndpoint := make(map[endpointKey]int, mapHint)
	byMeshName := make(map[meshNameKey]int, mapHint)
	var fullIndices []int
	var shortIndices []int

	for i := 0; i < n; i++ {
		p := peers[i]
		if cleaned := CleanDisplayHostname(p.Name); cleaned != "" {
			p.Name = cleaned
		}
		if cleaned := CleanDisplayHostname(p.Hostname); cleaned != "" {
			p.Hostname = cleaned
		}
		svc := normalizePeerServiceType(p.ServiceType, p.Service)
		pidLower := asciiLowerIfNeeded(strings.TrimSpace(p.PeerID))
		isFull := len(pidLower) == 64 && isAllHexASCII(pidLower)
		isShort := len(pidLower) >= 8 && len(pidLower) < 64 && isAllHexASCII(pidLower)
		meshID := asciiLowerIfNeeded(strings.TrimSpace(p.MeshID))
		cleanNameLower := asciiLowerIfNeeded(p.Name)
		cleanHostLower := asciiLowerIfNeeded(p.Hostname)

		var matchBuf [4]int
		matches := matchBuf[:0]
		addMatch := func(idx int) {
			r := find(idx)
			for _, m := range matches {
				if m == r {
					return
				}
			}
			matches = append(matches, r)
		}

		// 1. Exact PeerID match within same service.
		if pidLower != "" {
			if idx, ok := byPeerID[svcPeerKey{svc: svc, pid: pidLower}]; ok {
				addMatch(idx)
			}
		}

		// 2. Short 12-hex <-> Full 64-hex PeerID prefix folding within same service.
		if isShort && len(fullIndices) > 0 {
			for _, fidx := range fullIndices {
				r := find(fidx)
				if clusters[r].alive && clusters[r].svc == svc && strings.HasPrefix(clusters[r].pidLower, pidLower) {
					addMatch(r)
					break
				}
			}
		} else if isFull && len(shortIndices) > 0 {
			for _, sidx := range shortIndices {
				r := find(sidx)
				if clusters[r].alive && clusters[r].svc == svc && clusters[r].isShort && strings.HasPrefix(pidLower, clusters[r].pidLower) {
					addMatch(r)
				}
			}
		}

		// 3. (normalizedServiceType, hostIP, port) endpoint match.
		for _, a := range p.Addrs {
			trimmed := strings.TrimSpace(a)
			if trimmed == "" {
				continue
			}
			if idx, ok := byEndpoint[endpointKey{svc: svc, addr: trimmed}]; ok {
				addMatch(idx)
			}
		}

		// 4. (normalizedServiceType, meshID, cleanedName/Hostname) match when PeerIDs are compatible or share IP.
		if meshID != "" {
			checkName := func(nk string) {
				if nk == "" {
					return
				}
				if idx, ok := byMeshName[meshNameKey{svc: svc, mesh: meshID, name: nk}]; ok {
					r := find(idx)
					c := &clusters[r]
					if peerIDsCompatible(pidLower, isFull, isShort, c.pidLower, c.isFullHex, c.isShort) ||
						peersShareHostIP(p.Addrs, c.peer.Addrs) {
						addMatch(r)
					}
				}
			}
			checkName(cleanNameLower)
			if cleanHostLower != "" && cleanHostLower != cleanNameLower {
				checkName(cleanHostLower)
			}
		}

		var target int
		if len(matches) == 0 {
			target = len(clusters)
			clusters = append(clusters, cluster{
				peer:      p,
				svc:       svc,
				pidLower:  pidLower,
				isFullHex: isFull,
				isShort:   isShort,
				alive:     true,
			})
			parent = append(parent, target)
			if isFull {
				fullIndices = append(fullIndices, target)
			} else if isShort {
				shortIndices = append(shortIndices, target)
			}
		} else {
			target = matches[0]
			for _, m := range matches[1:] {
				if m < target {
					target = m
				}
			}
			for _, m := range matches {
				if m == target {
					continue
				}
				mergeDiscoveredPeersInPlace(&clusters[target].peer, &clusters[m].peer)
				clusters[m].alive = false
				parent[m] = target
			}
			mergeDiscoveredPeersInPlace(&clusters[target].peer, &p)
			// Refresh cluster PeerID flags after merge (e.g. short upgraded to full).
			newPID := asciiLowerIfNeeded(strings.TrimSpace(clusters[target].peer.PeerID))
			wasFull := clusters[target].isFullHex
			clusters[target].pidLower = newPID
			clusters[target].isFullHex = len(newPID) == 64 && isAllHexASCII(newPID)
			clusters[target].isShort = len(newPID) >= 8 && len(newPID) < 64 && isAllHexASCII(newPID)
			if !wasFull && clusters[target].isFullHex {
				fullIndices = append(fullIndices, target)
			}
		}

		// Register index keys pointing to target.
		if pidLower != "" {
			byPeerID[svcPeerKey{svc: svc, pid: pidLower}] = target
		}
		if clusters[target].pidLower != "" && clusters[target].pidLower != pidLower {
			byPeerID[svcPeerKey{svc: svc, pid: clusters[target].pidLower}] = target
		}
		for _, a := range p.Addrs {
			if trimmed := strings.TrimSpace(a); trimmed != "" {
				byEndpoint[endpointKey{svc: svc, addr: trimmed}] = target
			}
		}
		if meshID != "" {
			if cleanNameLower != "" {
				byMeshName[meshNameKey{svc: svc, mesh: meshID, name: cleanNameLower}] = target
			}
			if cleanHostLower != "" && cleanHostLower != cleanNameLower {
				byMeshName[meshNameKey{svc: svc, mesh: meshID, name: cleanHostLower}] = target
			}
		}
	}

	aliveCount := 0
	for i := range clusters {
		if clusters[i].alive {
			aliveCount++
		}
	}
	out := make([]LANDiscoveredPeer, 0, aliveCount)
	for i := range clusters {
		if !clusters[i].alive {
			continue
		}
		p := clusters[i].peer
		if len(p.Addrs) > 1 {
			p.Addrs = mergeSortedPeerAddrs(p.Addrs, nil)
		}
		if p.MeshPort > 0 && len(p.Addrs) > 0 && clusters[i].isFullHex {
			p.PeerID = clusters[i].pidLower
			p.MeshLink = "mesh://" + clusters[i].pidLower + "@" + p.Addrs[0]
		}
		out = append(out, p)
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
	type bucket struct {
		meshID string
		peers  []LANDiscoveredPeer
	}
	idxByMesh := make(map[string]int, len(deduped))
	buckets := make([]bucket, 0, len(deduped))
	for i := range deduped {
		p := deduped[i]
		key := strings.TrimSpace(p.MeshID)
		if key == "" {
			key = "peer:" + strings.TrimSpace(p.PeerID)
		}
		if bi, ok := idxByMesh[key]; ok {
			buckets[bi].peers = append(buckets[bi].peers, p)
		} else {
			idxByMesh[key] = len(buckets)
			buckets = append(buckets, bucket{
				meshID: key,
				peers:  []LANDiscoveredPeer{p},
			})
		}
	}
	groups := make([]LANMeshGroup, 0, len(buckets))
	for i := range buckets {
		list := buckets[i].peers
		if len(list) > 1 {
			slices.SortFunc(list, func(a, b LANDiscoveredPeer) int {
				if ra, rb := tierSortRank(a.PriorityTier), tierSortRank(b.PriorityTier); ra != rb {
					if ra < rb {
						return -1
					}
					return 1
				}
				if c := compareFoldASCII(a.Name, b.Name); c != 0 {
					return c
				}
				return strings.Compare(a.PeerID, b.PeerID)
			})
		}
		groups = append(groups, LANMeshGroup{
			MeshID:      buckets[i].meshID,
			PrimaryPeer: list[0],
			Peers:       list,
		})
	}
	if len(groups) > 1 {
		slices.SortFunc(groups, func(a, b LANMeshGroup) int {
			if c := compareFoldASCII(a.PrimaryPeer.Name, b.PrimaryPeer.Name); c != 0 {
				return c
			}
			return strings.Compare(a.MeshID, b.MeshID)
		})
	}
	return groups
}
func isExcludedLANInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{"utun", "tun", "tap", "tailscale", "wg", "awdl", "llw", "lo", "docker", "veth", "br-", "meta"} {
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

func isBenchmarkTUNIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	// RFC 2544 benchmark range 198.18.0.0/15 (commonly used by Mihomo/Clash fake-IP TUN).
	return ip4 != nil && ip4[0] == 198 && (ip4[1]&0xFE) == 18
}

var (
	localSubnetsMu       sync.RWMutex
	localSubnetsCached   []*net.IPNet
	localSubnetsCachedAt time.Time
	localSubnetsOverride []*net.IPNet
	localSubnetsHasOver  bool
)

const localSubnetsCacheTTL = 5 * time.Second

func setLocalSubnetsOverrideForTest(nets []*net.IPNet) func() {
	localSubnetsMu.Lock()
	prev := localSubnetsOverride
	prevHas := localSubnetsHasOver
	localSubnetsOverride = nets
	localSubnetsHasOver = true
	localSubnetsMu.Unlock()
	return func() {
		localSubnetsMu.Lock()
		localSubnetsOverride = prev
		localSubnetsHasOver = prevHas
		localSubnetsMu.Unlock()
	}
}

func localInterfaceSubnets() []*net.IPNet {
	localSubnetsMu.RLock()
	if localSubnetsHasOver {
		out := localSubnetsOverride
		localSubnetsMu.RUnlock()
		return out
	}
	if time.Since(localSubnetsCachedAt) < localSubnetsCacheTTL && localSubnetsCached != nil {
		out := localSubnetsCached
		localSubnetsMu.RUnlock()
		return out
	}
	localSubnetsMu.RUnlock()

	ifAddrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	subnets := make([]*net.IPNet, 0, len(ifAddrs))
	for _, a := range ifAddrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet == nil || ipNet.IP == nil || ipNet.Mask == nil {
			continue
		}
		ip := ipNet.IP
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			continue
		}
		if IsCGNATIP(ip) || isBenchmarkTUNIP(ip) {
			continue
		}
		ones, bits := ipNet.Mask.Size()
		if bits == 32 && (ones < 8 || ones == 32) {
			continue
		}
		if bits == 128 && (ones < 32 || ones == 128) {
			continue
		}
		subnets = append(subnets, ipNet)
	}
	localSubnetsMu.Lock()
	localSubnetsCached = subnets
	localSubnetsCachedAt = time.Now()
	localSubnetsMu.Unlock()
	return subnets
}

// IsLocalSubnetIP reports whether ip falls within any active local network
// interface subnet on this host (covering both RFC1918 IPv4 LANs and same-LAN
// global unicast IPv6 /64 prefixes such as ISP SLAAC prefixes).
func IsLocalSubnetIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || IsCGNATIP(ip) || isBenchmarkTUNIP(ip) {
		return false
	}
	for _, subnet := range localInterfaceSubnets() {
		if subnet != nil && subnet.Contains(ip) {
			return true
		}
	}
	return false
}

// IsLANIP reports whether ip is reachable on the local network: loopback,
// RFC1918 private, link-local, CGNAT, or within any active local interface
// subnet (including same-LAN global unicast IPv6 /64).
func IsLANIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return IsPrivateOrLoopbackIP(ip) || IsLocalSubnetIP(ip)
}

// lanAddrTier ranks an IP for direct dial priority (lower is higher priority):
//
//	0: same-subnet IPv4 or IPv4 loopback
//	1: RFC1918 private IPv4
//	2: same-subnet IPv6, IPv6 loopback, ULA, or link-local
//	3: CGNAT (Tailscale) or IPv4 link-local
//	4: other public IPv4
//	5: other public IPv6
//	6: unparsed / non-IP
func lanAddrTier(ip net.IP) int {
	if ip == nil {
		return 6
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4.IsLoopback() || IsLocalSubnetIP(v4):
			return 0
		case v4.IsPrivate():
			return 1
		case IsCGNATIP(v4) || v4.IsLinkLocalUnicast():
			return 3
		default:
			return 4
		}
	}
	switch {
	case ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || IsLocalSubnetIP(ip):
		return 2
	default:
		return 5
	}
}

func parseAddrIPForTier(raw string) net.IP {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	if idx := strings.IndexByte(s, '%'); idx >= 0 {
		s = s[:idx]
	}
	return net.ParseIP(s)
}

// SortPeerAddrsLANFirst returns a copy of addrs stably ordered with same-subnet
// and RFC1918 IPv4 LAN endpoints first, followed by same-subnet/ULA/link-local
// IPv6, then CGNAT, then public WAN endpoints.
func SortPeerAddrsLANFirst(addrs []string) []string {
	if len(addrs) <= 1 {
		return append([]string(nil), addrs...)
	}
	out := append([]string(nil), addrs...)
	slices.SortStableFunc(out, func(a, b string) int {
		ta := lanAddrTier(parseAddrIPForTier(a))
		tb := lanAddrTier(parseAddrIPForTier(b))
		return cmp.Compare(ta, tb)
	})
	return out
}
func sanitizeDNSLabel(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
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
func appendDNSName(dst []byte, name string) ([]byte, error) {
	trimmed := strings.TrimSuffix(strings.TrimSpace(name), ".")
	if trimmed == "" {
		return append(dst, 0), nil
	}
	start := 0
	for i := 0; i <= len(trimmed); i++ {
		if i == len(trimmed) || trimmed[i] == '.' {
			labelLen := i - start
			if labelLen == 0 || labelLen > 63 {
				return dst, fmt.Errorf("invalid dns label %q", trimmed[start:i])
			}
			dst = append(dst, byte(labelLen))
			dst = append(dst, trimmed[start:i]...)
			start = i + 1
		}
	}
	return append(dst, 0), nil
}

func appendDNSNameBytesTwoPart(dst []byte, label []byte, suffix string) ([]byte, error) {
	if len(label) == 0 || len(label) > 63 {
		return dst, fmt.Errorf("invalid dns label %q", string(label))
	}
	dst = append(dst, byte(len(label)))
	dst = append(dst, label...)
	return appendDNSName(dst, suffix)
}

func appendDNSNameTwoPart(dst []byte, label, suffix string) ([]byte, error) {
	if len(label) == 0 || len(label) > 63 {
		return dst, fmt.Errorf("invalid dns label %q", label)
	}
	dst = append(dst, byte(len(label)))
	dst = append(dst, label...)
	return appendDNSName(dst, suffix)
}

func encodeDNSName(buf *bytes.Buffer, name string) error {
	var tmp [256]byte
	out, err := appendDNSName(tmp[:0], name)
	if err != nil {
		return err
	}
	buf.Write(out)
	return nil
}

func skipDNSName(msg []byte, offset int) (int, error) {
	if offset < 0 || offset >= len(msg) {
		return offset, errors.New("dns name offset out of range")
	}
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

func decodeDNSNameLowerTo(msg []byte, offset int, dst []byte) ([]byte, int, error) {
	if offset < 0 || offset >= len(msg) {
		return dst[:0], offset, errors.New("dns name offset out of range")
	}
	out := dst[:0]
	cur, nextOffset, jumps := offset, -1, 0
	for {
		if cur >= len(msg) {
			return out[:0], offset, errors.New("truncated dns name")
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
				return out[:0], offset, errors.New("truncated dns pointer")
			}
			ptr := int(binary.BigEndian.Uint16(msg[cur:cur+2]) & 0x3FFF)
			if ptr >= len(msg) {
				return out[:0], offset, errors.New("invalid dns pointer")
			}
			if nextOffset < 0 {
				nextOffset = cur + 2
			}
			cur = ptr
			jumps++
			if jumps > 16 {
				return out[:0], offset, errors.New("dns pointer loop")
			}
			continue
		}
		cur++
		if cur+length > len(msg) {
			return out[:0], offset, errors.New("truncated dns label")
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

func decodeDNSName(msg []byte, offset int) (string, int, error) {
	var buf [256]byte
	out, next, err := decodeDNSNameLowerTo(msg, offset, buf[:0])
	if err != nil {
		return "", offset, err
	}
	return string(out), next, nil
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

func appendTXTEntry(dst []byte, key, val string) []byte {
	val = strings.TrimSpace(val)
	if val == "" {
		return dst
	}
	totalLen := len(key) + 1 + len(val)
	if totalLen > 255 {
		val = val[:255-len(key)-1]
		totalLen = 255
	}
	dst = append(dst, byte(totalLen))
	dst = append(dst, key...)
	dst = append(dst, '=')
	dst = append(dst, val...)
	return dst
}

func appendTXTEntryInt(dst []byte, key string, val int) []byte {
	var numBuf [20]byte
	numBytes := strconv.AppendInt(numBuf[:0], int64(val), 10)
	totalLen := len(key) + 1 + len(numBytes)
	dst = append(dst, byte(totalLen))
	dst = append(dst, key...)
	dst = append(dst, '=')
	dst = append(dst, numBytes...)
	return dst
}

func appendMDNSTXT(dst []byte, info LANServiceInfo, svcType string, srvPort uint16) []byte {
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
		if equalFoldASCII(svcType, MDNSRemoteDesktopServiceType) || equalFoldASCII(svcType, MDNSDesktopLegacyServiceType) {
			svcKind = "pebble-remote-desktop"
		} else {
			svcKind = "pebble"
		}
	}

	startLen := len(dst)
	// Keys emitted in strict alphabetical order to match encodeMDNSTXT deterministically with 0 allocs.
	dst = appendTXTEntry(dst, "arch", archName)
	dst = appendTXTEntry(dst, "host", info.HostID)
	dst = appendTXTEntry(dst, "hostname", hostname)
	if info.HTTPPort > 0 && info.HTTPPort <= 65535 {
		dst = appendTXTEntryInt(dst, "hport", info.HTTPPort)
	}
	dst = appendTXTEntry(dst, "mesh", info.MeshID)
	if info.MeshPeers > 0 {
		dst = appendTXTEntryInt(dst, "mesh_peers", info.MeshPeers)
	}
	if info.MeshPort > 0 && info.MeshPort <= 65535 {
		dst = appendTXTEntryInt(dst, "mport", info.MeshPort)
	}
	dst = appendTXTEntry(dst, "name", displayName)
	dst = appendTXTEntry(dst, "os", osName)
	dst = appendTXTEntry(dst, "peer", info.PeerID)
	if srvPort > 0 {
		dst = appendTXTEntryInt(dst, "port", int(srvPort))
	}
	dst = appendTXTEntry(dst, "service", svcKind)
	dst = appendTXTEntry(dst, "tier", info.PriorityTier)
	dst = appendTXTEntry(dst, "v", "1")
	dst = appendTXTEntry(dst, "ver", info.Version)
	if len(dst) == startLen {
		dst = append(dst, 0)
	}
	return dst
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
	buf := make([]byte, 0, len(keys)*24)
	for _, k := range keys {
		buf = appendTXTEntry(buf, k, kv[k])
	}
	if len(buf) == 0 {
		buf = append(buf, 0)
	}
	return buf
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
		item := rdata[i : i+n]
		i += n
		if eq := bytes.IndexByte(item, '='); eq > 0 {
			k := trimSpaceBytes(item[:eq])
			v := trimSpaceBytes(item[eq+1:])
			out[strings.ToLower(string(k))] = string(v)
		}
	}
	return out
}

func BuildMDNSQueryPacket(serviceType string) ([]byte, error) {
	return buildMDNSQueryPacket(serviceType, false)
}

func buildMDNSQueryPacket(serviceType string, unicastResponse bool) ([]byte, error) {
	if strings.TrimSpace(serviceType) == "" {
		serviceType = MDNSServiceType
	}
	pkt := make([]byte, 12, 64)
	binary.BigEndian.PutUint16(pkt[4:6], 1)
	var err error
	pkt, err = appendDNSName(pkt, serviceType)
	if err != nil {
		return nil, err
	}
	qclass := dnsClassIN
	if unicastResponse {
		qclass |= 0x8000
	}
	pkt = binary.BigEndian.AppendUint16(pkt, dnsTypePTR)
	pkt = binary.BigEndian.AppendUint16(pkt, qclass)
	return pkt, nil
}

func BuildMDNSResponsePacket(info LANServiceInfo, ttl uint32) ([]byte, error) {
	return BuildMDNSResponsePacketForService(info, info.ServiceType, ttl)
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
	var ip4Stack [8][4]byte
	ip4Count := 0
	var ip4Extra [][4]byte
	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil {
			var b [4]byte
			copy(b[:], ip4)
			if ip4Count < len(ip4Stack) {
				ip4Stack[ip4Count] = b
				ip4Count++
			} else {
				ip4Extra = append(ip4Extra, b)
			}
		}
	}
	totalIPs := ip4Count + len(ip4Extra)
	shortID := peerID
	if len(shortID) > 10 {
		shortID = shortID[:10]
	}
	instanceLabel := sanitizeMDNSInstanceName(info.Name)
	if instanceLabel == "Pebble" && strings.TrimSpace(info.Hostname) != "" {
		instanceLabel = sanitizeMDNSInstanceName(info.Hostname)
	}
	if instanceLabel == "Pebble" {
		instanceLabel = "Pebble-" + sanitizeDNSLabel(shortID)
	}
	if len(instanceLabel) > 63 {
		instanceLabel = instanceLabel[:63]
	}

	var hostLabelBuf [64]byte
	hostLabelLen := 0
	hostLabelLen += copy(hostLabelBuf[hostLabelLen:], "pebble-")
	for i := 0; i < len(shortID) && hostLabelLen < 55; i++ {
		c := shortID[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			hostLabelBuf[hostLabelLen] = c
			hostLabelLen++
		} else if c == ' ' {
			hostLabelBuf[hostLabelLen] = '-'
			hostLabelLen++
		}
	}
	hostLabel := hostLabelBuf[:hostLabelLen]
	if hostLabelLen == len("pebble-") {
		hostLabel = []byte("pebble-pebble")
	}

	// Single pre-sized allocation for the entire mDNS response packet.
	pkt := make([]byte, 12, 512+totalIPs*32)
	binary.BigEndian.PutUint16(pkt[2:4], 0x8400)
	binary.BigEndian.PutUint16(pkt[6:8], uint16(3+totalIPs))

	var err error
	// 1. PTR RR: svcType -> instanceLabel.svcType
	if pkt, err = appendDNSName(pkt, svcType); err != nil {
		return nil, err
	}
	pkt = binary.BigEndian.AppendUint16(pkt, dnsTypePTR)
	pkt = binary.BigEndian.AppendUint16(pkt, dnsClassIN)
	pkt = binary.BigEndian.AppendUint32(pkt, ttl)
	rdLenPos := len(pkt)
	pkt = append(pkt, 0, 0)
	rdataStart := len(pkt)
	if pkt, err = appendDNSNameTwoPart(pkt, instanceLabel, svcType); err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(pkt[rdLenPos:rdLenPos+2], uint16(len(pkt)-rdataStart))

	// 2. SRV RR: instanceLabel.svcType -> hostLabel.local.:port
	if pkt, err = appendDNSNameTwoPart(pkt, instanceLabel, svcType); err != nil {
		return nil, err
	}
	pkt = binary.BigEndian.AppendUint16(pkt, dnsTypeSRV)
	pkt = binary.BigEndian.AppendUint16(pkt, dnsClassIN|0x8000)
	pkt = binary.BigEndian.AppendUint32(pkt, ttl)
	rdLenPos = len(pkt)
	pkt = append(pkt, 0, 0)
	rdataStart = len(pkt)
	pkt = append(pkt, 0, 0, 0, 0) // priority=0, weight=0
	pkt = binary.BigEndian.AppendUint16(pkt, port)
	if pkt, err = appendDNSNameBytesTwoPart(pkt, hostLabel, "local."); err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(pkt[rdLenPos:rdLenPos+2], uint16(len(pkt)-rdataStart))

	// 3. TXT RR: instanceLabel.svcType -> key=value entries
	if pkt, err = appendDNSNameTwoPart(pkt, instanceLabel, svcType); err != nil {
		return nil, err
	}
	pkt = binary.BigEndian.AppendUint16(pkt, dnsTypeTXT)
	pkt = binary.BigEndian.AppendUint16(pkt, dnsClassIN|0x8000)
	pkt = binary.BigEndian.AppendUint32(pkt, ttl)
	rdLenPos = len(pkt)
	pkt = append(pkt, 0, 0)
	rdataStart = len(pkt)
	pkt = appendMDNSTXT(pkt, info, svcType, port)
	binary.BigEndian.PutUint16(pkt[rdLenPos:rdLenPos+2], uint16(len(pkt)-rdataStart))

	// 4. A RRs: hostLabel.local. -> IPv4
	for i := 0; i < ip4Count; i++ {
		if pkt, err = appendDNSNameBytesTwoPart(pkt, hostLabel, "local."); err != nil {
			return nil, err
		}
		pkt = binary.BigEndian.AppendUint16(pkt, dnsTypeA)
		pkt = binary.BigEndian.AppendUint16(pkt, dnsClassIN|0x8000)
		pkt = binary.BigEndian.AppendUint32(pkt, ttl)
		pkt = binary.BigEndian.AppendUint16(pkt, 4)
		pkt = append(pkt, ip4Stack[i][:]...)
	}
	for i := range ip4Extra {
		if pkt, err = appendDNSNameBytesTwoPart(pkt, hostLabel, "local."); err != nil {
			return nil, err
		}
		pkt = binary.BigEndian.AppendUint16(pkt, dnsTypeA)
		pkt = binary.BigEndian.AppendUint16(pkt, dnsClassIN|0x8000)
		pkt = binary.BigEndian.AppendUint32(pkt, ttl)
		pkt = binary.BigEndian.AppendUint16(pkt, 4)
		pkt = append(pkt, ip4Extra[i][:]...)
	}
	return pkt, nil
}

type mdnsServiceFilterEntry struct {
	canonical  string
	lower      string
	dotSuffix  string
	firstLabel string
	isRemote   bool
}

func makeServiceFilterEntry(raw string) mdnsServiceFilterEntry {
	canon := normalizeMDNSServiceType(raw)
	low := strings.ToLower(canon)
	first := low
	if dot := strings.IndexByte(low, '.'); dot > 0 {
		first = low[:dot]
	}
	return mdnsServiceFilterEntry{
		canonical:  canon,
		lower:      low,
		dotSuffix:  "." + low,
		firstLabel: first,
		isRemote:   low == MDNSRemoteDesktopServiceType || low == MDNSDesktopLegacyServiceType,
	}
}

var (
	pebbleOnlyServiceFilter        = []mdnsServiceFilterEntry{makeServiceFilterEntry(MDNSServiceType)}
	remoteDesktopOnlyServiceFilter = []mdnsServiceFilterEntry{makeServiceFilterEntry(MDNSRemoteDesktopServiceType)}
	desktopLegacyOnlyServiceFilter = []mdnsServiceFilterEntry{makeServiceFilterEntry(MDNSDesktopLegacyServiceType)}
	knownServiceFilter             = []mdnsServiceFilterEntry{
		makeServiceFilterEntry(MDNSServiceType),
		makeServiceFilterEntry(MDNSRemoteDesktopServiceType),
		makeServiceFilterEntry(MDNSDesktopLegacyServiceType),
	}
)

func compileMDNSServiceFilter(allowedServices []string) []mdnsServiceFilterEntry {
	if len(allowedServices) == 0 {
		return knownServiceFilter
	}
	if len(allowedServices) == 1 {
		s := strings.TrimSpace(allowedServices[0])
		switch {
		case s == "" || equalFoldASCII(s, MDNSServiceType):
			return pebbleOnlyServiceFilter
		case equalFoldASCII(s, MDNSRemoteDesktopServiceType):
			return remoteDesktopOnlyServiceFilter
		case equalFoldASCII(s, MDNSDesktopLegacyServiceType):
			return desktopLegacyOnlyServiceFilter
		}
	}
	out := make([]mdnsServiceFilterEntry, 0, len(allowedServices))
	for _, raw := range allowedServices {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		entry := makeServiceFilterEntry(raw)
		dup := false
		for i := range out {
			if out[i].lower == entry.lower {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, entry)
		}
	}
	if len(out) == 0 {
		return knownServiceFilter
	}
	return out
}

// packetMightMatchFilter performs a zero-allocation raw-byte pre-scan over pkt[12:]
// looking for the DNS length-prefixed first label (e.g. "\x07_pebble") of any allowed
// service type. Because DNS compression pointers only point backward to an earlier
// uncompressed label in the packet, any valid packet referencing an allowed service
// type MUST contain its length-prefixed first label verbatim (case-insensitively).
func packetMightMatchFilter(pkt []byte, filter []mdnsServiceFilterEntry) bool {
	body := pkt[12:]
	for i := range filter {
		label := filter[i].firstLabel
		labelLen := len(label)
		if labelLen == 0 || labelLen > 63 {
			return true
		}
		needle := byte(labelLen)
		pos := 0
		for pos < len(body) {
			idx := bytes.IndexByte(body[pos:], needle)
			if idx < 0 {
				break
			}
			abs := pos + idx
			if abs+1+labelLen <= len(body) && equalFoldASCIIBytes(body[abs+1:abs+1+labelLen], label) {
				return true
			}
			pos = abs + 1
		}
	}
	return false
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
	filter := compileMDNSServiceFilter(serviceTypes)
	txID = binary.BigEndian.Uint16(pkt[0:2])
	qdCount, offset := int(binary.BigEndian.Uint16(pkt[4:6])), 12
	var nameBuf [256]byte
	for i := 0; i < qdCount; i++ {
		name, next, err := decodeDNSNameLowerTo(pkt, offset, nameBuf[:0])
		if err != nil || next+4 > len(pkt) {
			return matched, wantsUnicast, txID
		}
		qtype, qclass := binary.BigEndian.Uint16(pkt[next:next+2]), binary.BigEndian.Uint16(pkt[next+2:next+4])
		offset = next + 4
		hit := false
		if len(name) > len("pebble-.local.") && bytes.HasPrefix(name, []byte("pebble-")) && hasSuffixFoldASCIIBytes(name, ".local.") && (qtype == dnsTypeA || qtype == dnsTypeANY) {
			hit = true
		} else {
			for j := range filter {
				if equalFoldASCIIBytes(name, filter[j].lower) && (qtype == dnsTypePTR || qtype == dnsTypeANY) {
					hit = true
					break
				}
				if hasSuffixFoldASCIIBytes(name, filter[j].dotSuffix) && (qtype == dnsTypeSRV || qtype == dnsTypeTXT || qtype == dnsTypeANY) {
					hit = true
					break
				}
			}
		}
		if hit {
			matched = true
			if qclass&0x8000 != 0 {
				wantsUnicast = true
			}
		}
	}
	return matched, wantsUnicast, txID
}

// ParseMDNSResponsePacket parses an mDNS response packet accepting all known Pebble
// service types (_pebble._tcp.local., _pebble-remote._tcp.local., _pebble-desktop._tcp.local.).
func ParseMDNSResponsePacket(pkt []byte, srcIP net.IP) ([]LANDiscoveredPeer, bool) {
	return parseMDNSResponsePacketWithFilter(pkt, srcIP, knownServiceFilter, cachedRFC3339Now())
}

// ParseMDNSResponsePacketForServices parses an mDNS response packet while strictly
// filtering to allowedServices. Packets for other service types or unrelated LAN
// mDNS chatter (AirPlay, Matter, Companion Link, etc.) are rejected in a fast raw-byte
// pre-scan without decoding resource records or allocating maps.
func ParseMDNSResponsePacketForServices(pkt []byte, srcIP net.IP, allowedServices ...string) ([]LANDiscoveredPeer, bool) {
	filter := compileMDNSServiceFilter(allowedServices)
	return parseMDNSResponsePacketWithFilter(pkt, srcIP, filter, cachedRFC3339Now())
}

func validateHex64Bytes(raw []byte) (trimmed []byte, hasUpper bool, ok bool) {
	b := trimSpaceBytes(raw)
	if len(b) == 69 && ((b[0] == 'p' && b[1] == 'e' && b[2] == 'e' && b[3] == 'r' && b[4] == ':') ||
		(b[0] == 'P' && b[1] == 'E' && b[2] == 'E' && b[3] == 'R' && b[4] == ':')) {
		b = b[5:]
	}
	if len(b) != 64 {
		return nil, false, false
	}
	allZero := true
	for i := 0; i < 64; i++ {
		c := b[i]
		switch {
		case c >= '0' && c <= '9':
			if c != '0' {
				allZero = false
			}
		case c >= 'a' && c <= 'f':
			allZero = false
		case c >= 'A' && c <= 'F':
			hasUpper = true
			allZero = false
		default:
			return nil, false, false
		}
	}
	if allZero {
		return nil, false, false
	}
	return b, hasUpper, true
}

func appendIPv4Port(dst []byte, ip4 [4]byte, port int) []byte {
	dst = strconv.AppendUint(dst, uint64(ip4[0]), 10)
	dst = append(dst, '.')
	dst = strconv.AppendUint(dst, uint64(ip4[1]), 10)
	dst = append(dst, '.')
	dst = strconv.AppendUint(dst, uint64(ip4[2]), 10)
	dst = append(dst, '.')
	dst = strconv.AppendUint(dst, uint64(ip4[3]), 10)
	dst = append(dst, ':')
	dst = strconv.AppendInt(dst, int64(port), 10)
	return dst
}

func appendIPv6Port(dst []byte, ip6 [16]byte, port int) []byte {
	dst = append(dst, '[')
	dst = append(dst, net.IP(ip6[:]).String()...)
	dst = append(dst, ']', ':')
	dst = strconv.AppendInt(dst, int64(port), 10)
	return dst
}

func parseMDNSResponsePacketWithFilter(pkt []byte, srcIP net.IP, filter []mdnsServiceFilterEntry, nowStr string) ([]LANDiscoveredPeer, bool) {
	if len(pkt) < 12 {
		return nil, false
	}
	if flags := binary.BigEndian.Uint16(pkt[2:4]); flags&0x8000 == 0 {
		return nil, false
	}
	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	totalRR := int(binary.BigEndian.Uint16(pkt[6:8])) + int(binary.BigEndian.Uint16(pkt[8:10])) + int(binary.BigEndian.Uint16(pkt[10:12]))
	if totalRR == 0 {
		return nil, false
	}
	if !packetMightMatchFilter(pkt, filter) {
		return nil, false
	}
	return parseMDNSResponsePacketBody(pkt, srcIP, filter, nowStr, qdCount, totalRR)
}

//go:noinline
func parseMDNSResponsePacketBody(pkt []byte, srcIP net.IP, filter []mdnsServiceFilterEntry, nowStr string, qdCount, totalRR int) ([]LANDiscoveredPeer, bool) {
	offset := 12
	for i := 0; i < qdCount; i++ {
		next, err := skipDNSName(pkt, offset)
		if err != nil || next+4 > len(pkt) {
			return nil, false
		}
		offset = next + 4
	}

	// Compact offset-indexed records backed by a single small name scratch slice (~1KB total stack frame).
	type ptrRec struct {
		instOff, instLen uint16
		ttl              uint32
	}
	type srvRec struct {
		nameOff, nameLen     uint16
		targetOff, targetLen uint16
		port                 uint16
	}
	type txtRec struct {
		nameOff, nameLen   uint16
		rdataOff, rdataLen uint16
		svcIdx             uint8
	}
	type hostRec struct {
		nameOff, nameLen uint16
		ip4              [4]byte
		ip6              [16]byte
		isV6             bool
	}

	var nameScratchBuf [512]byte
	nameScratch := nameScratchBuf[:0]
	internName := func(b []byte) (uint16, uint16) {
		off := len(nameScratch)
		nameScratch = append(nameScratch, b...)
		return uint16(off), uint16(len(b))
	}

	var ptrStack [4]ptrRec
	ptrs := ptrStack[:0]
	var srvStack [4]srvRec
	srvs := srvStack[:0]
	var txtStack [4]txtRec
	txts := txtStack[:0]
	var hostStack [8]hostRec
	hosts := hostStack[:0]

	var nameBuf [256]byte
	var targetBuf [256]byte

	matchFilterSuffix := func(name []byte) int {
		for j := range filter {
			if hasSuffixFoldASCIIBytes(name, filter[j].dotSuffix) {
				return j
			}
		}
		return -1
	}

	for i := 0; i < totalRR; i++ {
		name, next, err := decodeDNSNameLowerTo(pkt, offset, nameBuf[:0])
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
			isAllowedSvc := false
			for j := range filter {
				if equalFoldASCIIBytes(name, filter[j].lower) {
					isAllowedSvc = true
					break
				}
			}
			if isAllowedSvc {
				if target, _, perr := decodeDNSNameLowerTo(pkt, rdataStart, targetBuf[:0]); perr == nil && len(target) <= 256 {
					updated := false
					for k := range ptrs {
						if bytes.Equal(nameScratch[ptrs[k].instOff:ptrs[k].instOff+ptrs[k].instLen], target) {
							ptrs[k].ttl = ttl
							updated = true
							break
						}
					}
					if !updated {
						off, ln := internName(target)
						ptrs = append(ptrs, ptrRec{instOff: off, instLen: ln, ttl: ttl})
					}
				}
			}
		case dnsTypeSRV:
			if rdLen >= 6 && len(name) <= 256 && matchFilterSuffix(name) >= 0 {
				port := binary.BigEndian.Uint16(rdata[4:6])
				if target, _, serr := decodeDNSNameLowerTo(pkt, rdataStart+6, targetBuf[:0]); serr == nil && len(target) <= 256 {
					updated := false
					for k := range srvs {
						if bytes.Equal(nameScratch[srvs[k].nameOff:srvs[k].nameOff+srvs[k].nameLen], name) {
							tOff, tLen := internName(target)
							srvs[k].targetOff = tOff
							srvs[k].targetLen = tLen
							srvs[k].port = port
							updated = true
							break
						}
					}
					if !updated {
						nOff, nLen := internName(name)
						tOff, tLen := internName(target)
						srvs = append(srvs, srvRec{nameOff: nOff, nameLen: nLen, targetOff: tOff, targetLen: tLen, port: port})
					}
				}
			}
		case dnsTypeTXT:
			if len(name) <= 256 {
				if svcIdx := matchFilterSuffix(name); svcIdx >= 0 {
					updated := false
					for k := range txts {
						if bytes.Equal(nameScratch[txts[k].nameOff:txts[k].nameOff+txts[k].nameLen], name) {
							txts[k].rdataOff = uint16(rdataStart)
							txts[k].rdataLen = uint16(rdLen)
							txts[k].svcIdx = uint8(svcIdx)
							updated = true
							break
						}
					}
					if !updated {
						nOff, nLen := internName(name)
						txts = append(txts, txtRec{
							nameOff:  nOff,
							nameLen:  nLen,
							rdataOff: uint16(rdataStart),
							rdataLen: uint16(rdLen),
							svcIdx:   uint8(svcIdx),
						})
					}
				}
			}
		case dnsTypeA:
			if rdLen == 4 && len(name) <= 256 {
				nOff, nLen := internName(name)
				var r hostRec
				r.nameOff = nOff
				r.nameLen = nLen
				copy(r.ip4[:], rdata)
				hosts = append(hosts, r)
			}
		case dnsTypeAAAA:
			if rdLen == 16 && len(name) <= 256 {
				if !(rdata[0] == 0xfe && rdata[1]&0xc0 == 0x80) {
					nOff, nLen := internName(name)
					var r hostRec
					r.nameOff = nOff
					r.nameLen = nLen
					copy(r.ip6[:], rdata)
					r.isV6 = true
					hosts = append(hosts, r)
				}
			}
		}
	}

	if len(txts) == 0 {
		return nil, false
	}

	var out []LANDiscoveredPeer
	for ti := range txts {
		inst := nameScratch[txts[ti].nameOff : txts[ti].nameOff+txts[ti].nameLen]
		goodbye := false
		for pi := range ptrs {
			if bytes.Equal(nameScratch[ptrs[pi].instOff:ptrs[pi].instOff+ptrs[pi].instLen], inst) {
				if ptrs[pi].ttl == 0 {
					goodbye = true
				}
				break
			}
		}
		if goodbye {
			continue
		}

		var peerB, meshB, hostB, nameB, hostnameB, osB, archB, svcB, tierB, verB []byte
		var meshPort, httpPort, txtPort, meshPeers int
		hasKV := false
		rdata := pkt[txts[ti].rdataOff : txts[ti].rdataOff+txts[ti].rdataLen]
		for i := 0; i < len(rdata); {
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
			hasKV = true
			k := trimSpaceBytes(item[:eq])
			v := trimSpaceBytes(item[eq+1:])
			switch len(k) {
			case 2:
				if equalFoldASCIIBytes(k, "os") {
					osB = v
				}
			case 3:
				if equalFoldASCIIBytes(k, "ver") {
					verB = v
				}
			case 4:
				switch {
				case equalFoldASCIIBytes(k, "peer"):
					peerB = v
				case equalFoldASCIIBytes(k, "mesh"):
					meshB = v
				case equalFoldASCIIBytes(k, "host"):
					hostB = v
				case equalFoldASCIIBytes(k, "name"):
					nameB = v
				case equalFoldASCIIBytes(k, "arch"):
					archB = v
				case equalFoldASCIIBytes(k, "tier"):
					tierB = v
				case equalFoldASCIIBytes(k, "port"):
					txtPort, _ = parseUintBytes(v)
				}
			case 5:
				switch {
				case equalFoldASCIIBytes(k, "mport"):
					meshPort, _ = parseUintBytes(v)
				case equalFoldASCIIBytes(k, "hport"):
					httpPort, _ = parseUintBytes(v)
				}
			case 7:
				if equalFoldASCIIBytes(k, "service") {
					svcB = v
				}
			case 8:
				if equalFoldASCIIBytes(k, "hostname") {
					hostnameB = v
				}
			case 10:
				if equalFoldASCIIBytes(k, "mesh_peers") {
					meshPeers, _ = parseUintBytes(v)
				}
			}
		}
		if !hasKV || len(peerB) == 0 {
			continue
		}

		svcEntry := filter[txts[ti].svcIdx]
		peerHex, peerHasUpper, peerIsFull := validateHex64Bytes(peerB)
		if !peerIsFull && !svcEntry.isRemote {
			continue
		}

		var srvTarget []byte
		srvPort := 0
		for si := range srvs {
			if bytes.Equal(nameScratch[srvs[si].nameOff:srvs[si].nameOff+srvs[si].nameLen], inst) {
				srvTarget = nameScratch[srvs[si].targetOff : srvs[si].targetOff+srvs[si].targetLen]
				srvPort = int(srvs[si].port)
				break
			}
		}

		if svcEntry.isRemote {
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

		type addrEntry struct {
			start int
			end   int
		}
		var arenaBuf [512]byte
		arena := arenaBuf[:0]
		pushBytes := func(b []byte) (int, int) {
			s := len(arena)
			arena = append(arena, b...)
			return s, len(arena)
		}

		var addrSpans [8]addrEntry
		addrCount := 0
		addFormattedAddr := func(formatted []byte) {
			for k := 0; k < addrCount; k++ {
				if bytes.Equal(arena[addrSpans[k].start:addrSpans[k].end], formatted) {
					return
				}
			}
			if addrCount < len(addrSpans) {
				s, e := pushBytes(formatted)
				addrSpans[addrCount] = addrEntry{start: s, end: e}
				addrCount++
			}
		}

		var fmtBuf [64]byte
		if len(srvTarget) > 0 {
			for hi := range hosts {
				if bytes.Equal(nameScratch[hosts[hi].nameOff:hosts[hi].nameOff+hosts[hi].nameLen], srvTarget) {
					if !hosts[hi].isV6 {
						addFormattedAddr(appendIPv4Port(fmtBuf[:0], hosts[hi].ip4, connectPort))
					} else {
						addFormattedAddr(appendIPv6Port(fmtBuf[:0], hosts[hi].ip6, connectPort))
					}
				}
			}
		}
		if addrCount == 0 && srcIP != nil {
			if ip4 := srcIP.To4(); ip4 != nil {
				var b [4]byte
				copy(b[:], ip4)
				addFormattedAddr(appendIPv4Port(fmtBuf[:0], b, connectPort))
			} else if len(srcIP) == net.IPv6len && !srcIP.IsLinkLocalUnicast() {
				var b [16]byte
				copy(b[:], srcIP)
				addFormattedAddr(appendIPv6Port(fmtBuf[:0], b, connectPort))
			}
		}
		if addrCount == 0 {
			continue
		}

		var pidS, pidE int
		if peerIsFull {
			pidS = len(arena)
			if peerHasUpper {
				for _, c := range peerHex {
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					}
					arena = append(arena, c)
				}
			} else {
				arena = append(arena, peerHex...)
			}
			pidE = len(arena)
		} else {
			pidS, pidE = pushBytes(peerB)
		}

		meshS, meshE := pushBytes(meshB)
		hostS, hostE := pushBytes(hostB)
		nameS, nameE := pushBytes(nameB)
		hostnameS, hostnameE := pushBytes(hostnameB)
		osS, osE := pushBytes(osB)
		archS, archE := pushBytes(archB)
		svcS, svcE := pushBytes(svcB)
		tierS, tierE := pushBytes(tierB)
		verS, verE := pushBytes(verB)

		var linkS, linkE int
		if peerIsFull && meshPort > 0 {
			linkS = len(arena)
			arena = append(arena, "mesh://"...)
			arena = append(arena, arena[pidS:pidE]...)
			arena = append(arena, '@')
			arena = append(arena, arena[addrSpans[0].start:addrSpans[0].end]...)
			linkE = len(arena)
		}

		backing := string(arena)
		addrs := make([]string, addrCount)
		for k := 0; k < addrCount; k++ {
			addrs[k] = backing[addrSpans[k].start:addrSpans[k].end]
		}
		canonicalPeerID := backing[pidS:pidE]
		meshLink := ""
		if linkE > linkS {
			meshLink = backing[linkS:linkE]
		}
		if len(addrs) > 1 {
			slices.SortFunc(addrs, comparePeerAddrs)
			if peerIsFull && meshPort > 0 && addrs[0] != backing[addrSpans[0].start:addrSpans[0].end] {
				meshLink = "mesh://" + canonicalPeerID + "@" + addrs[0]
			}
		}

		name := CleanDisplayHostname(backing[nameS:nameE])
		if name == "" {
			if peerIsFull && len(canonicalPeerID) >= 12 {
				name = canonicalPeerID[:12]
			} else {
				name = canonicalPeerID
			}
		}
		hostname := CleanDisplayHostname(backing[hostnameS:hostnameE])

		if out == nil {
			out = make([]LANDiscoveredPeer, 0, len(txts))
		}
		out = append(out, LANDiscoveredPeer{
			PeerID:       canonicalPeerID,
			MeshID:       backing[meshS:meshE],
			HostID:       backing[hostS:hostE],
			Name:         name,
			Hostname:     hostname,
			OS:           backing[osS:osE],
			Arch:         backing[archS:archE],
			Service:      backing[svcS:svcE],
			ServiceType:  svcEntry.canonical,
			PriorityTier: backing[tierS:tierE],
			MeshPort:     meshPort,
			HTTPPort:     httpPort,
			MeshPeers:    meshPeers,
			Version:      backing[verS:verE],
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
				if peers, ok := ParseMDNSResponsePacketForServices(buf[:n], srcIP, svcs...); ok {
					selfPeerID := ""
					if info, okInfo := a.infoFn(); okInfo {
						selfPeerID = strings.TrimSpace(info.PeerID)
					}
					for _, p := range peers {
						if selfPeerID != "" && equalFoldASCII(strings.TrimSpace(p.PeerID), selfPeerID) {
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
// BrowseLANPeers discovers Pebble mesh peers (_pebble._tcp.local.) on the LAN.
// Service filtering is strictly enforced so other Pebble services such as
// pebble-remote-desktop (_pebble-remote._tcp.local. / _pebble-desktop._tcp.local.)
// never leak into the mesh peer list.
//
// Latency tuning: initial mDNS queries are sent immediately with a fast retry at
// 200ms (and an optional third probe at 650ms). Once at least one unique peer is
// discovered and a 350ms settle window has elapsed, BrowseLANPeers returns early
// after 250ms of quiet (no new unique peers) instead of waiting the full 1800ms.
func BrowseLANPeers(ctx context.Context, timeout time.Duration, excludePeerID string) ([]LANDiscoveredPeer, error) {
	return BrowseLANPeersForService(ctx, timeout, excludePeerID, MDNSServiceType)
}

// BrowseLANPeersForService discovers LAN peers for the explicitly requested mDNS
// service type(s). If serviceTypes is empty, it defaults to MDNSServiceType.
func BrowseLANPeersForService(ctx context.Context, timeout time.Duration, excludePeerID string, serviceTypes ...string) ([]LANDiscoveredPeer, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = 1800 * time.Millisecond
	}
	if len(serviceTypes) == 0 {
		serviceTypes = []string{MDNSServiceType}
	}
	filter := compileMDNSServiceFilter(serviceTypes)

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

	type queryPair struct {
		qu []byte
		qm []byte
	}
	queries := make([]queryPair, 0, len(filter))
	for i := range filter {
		qu, qerr := buildMDNSQueryPacket(filter[i].canonical, true)
		if qerr != nil {
			return nil, qerr
		}
		qm, qerr := buildMDNSQueryPacket(filter[i].canonical, false)
		if qerr != nil {
			return nil, qerr
		}
		queries = append(queries, queryPair{qu: qu, qm: qm})
	}

	mcast := &net.UDPAddr{IP: net.ParseIP(MDNSMulticastIP4), Port: MDNSPort}
	sendQueries := func() {
		for i := range queries {
			writeMDNSMulticast(uconn, queries[i].qu, mcast)
			if mconn != nil {
				writeMDNSMulticast(mconn, queries[i].qm, mcast)
			}
		}
	}
	sendQueries()

	// Wake up blocked UDP reads immediately when bctx cancels (e.g. early settle).
	go func() {
		<-bctx.Done()
		now := time.Now()
		_ = uconn.SetReadDeadline(now)
		if mconn != nil {
			_ = mconn.SetReadDeadline(now)
		}
	}()

	startTime := time.Now()
	minSettleWait := min(350*time.Millisecond, timeout)
	const quietWindow = 250 * time.Millisecond
	var lastNewPeerUnixNano atomic.Int64
	var uniquePeerCount atomic.Int32

	// Retry probes + smart idle-quiet early return once peers have settled.
	go func() {
		retry1 := time.NewTimer(200 * time.Millisecond)
		defer retry1.Stop()
		var retry2C <-chan time.Time
		if timeout >= 1000*time.Millisecond {
			retry2 := time.NewTimer(650 * time.Millisecond)
			defer retry2.Stop()
			retry2C = retry2.C
		}
		settleTick := time.NewTicker(50 * time.Millisecond)
		defer settleTick.Stop()
		for {
			select {
			case <-retry1.C:
				sendQueries()
			case <-retry2C:
				retry2C = nil
				sendQueries()
			case <-settleTick.C:
				if uniquePeerCount.Load() > 0 && time.Since(startTime) >= minSettleWait {
					lastNs := lastNewPeerUnixNano.Load()
					if lastNs > 0 && time.Since(time.Unix(0, lastNs)) >= quietWindow {
						cancel()
						return
					}
				}
			case <-bctx.Done():
				return
			}
		}
	}()

	exclude := asciiLowerIfNeeded(strings.TrimSpace(excludePeerID))
	var foundMu sync.Mutex
	collected := make([]LANDiscoveredPeer, 0, 16)
	seenKeys := make(map[string]struct{}, 16)

	ingestPacket := func(data []byte, src *net.UDPAddr) {
		var srcIP net.IP
		if src != nil {
			srcIP = src.IP
		}
		peers, ok := parseMDNSResponsePacketWithFilter(data, srcIP, filter, cachedRFC3339Now())
		if !ok {
			return
		}
		foundMu.Lock()
		for i := range peers {
			p := peers[i]
			key := asciiLowerIfNeeded(strings.TrimSpace(p.PeerID))
			if key == "" || (exclude != "" && (key == exclude || strings.HasPrefix(exclude, key) || strings.HasPrefix(key, exclude))) {
				continue
			}
			collected = append(collected, p)
			if _, exists := seenKeys[key]; !exists {
				seenKeys[key] = struct{}{}
				uniquePeerCount.Add(1)
				lastNewPeerUnixNano.Store(time.Now().UnixNano())
			}
		}
		foundMu.Unlock()
	}

	readLoop := func(c *net.UDPConn) {
		buf := make([]byte, 4096)
		dl, _ := bctx.Deadline()
		_ = c.SetReadDeadline(dl)
		for {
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

	out := DeduplicateLANPeers(collected)
	if len(out) > 1 {
		slices.SortFunc(out, func(a, b LANDiscoveredPeer) int {
			if ra, rb := tierSortRank(a.PriorityTier), tierSortRank(b.PriorityTier); ra != rb {
				if ra < rb {
					return -1
				}
				return 1
			}
			if c := compareFoldASCII(a.Name, b.Name); c != 0 {
				return c
			}
			return strings.Compare(a.PeerID, b.PeerID)
		})
	}
	return out, nil
}

// LocalInterfaceIPs returns a normalized set of all IP addresses currently assigned
// to this machine's network interfaces (plus standard loopback addresses).
func LocalInterfaceIPs() map[string]struct{} {
	ips := map[string]struct{}{
		"127.0.0.1": {},
		"::1":       {},
		"localhost": {},
	}
	ifAddrs, err := net.InterfaceAddrs()
	if err != nil {
		return ips
	}
	for _, a := range ifAddrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			ips[v4.String()] = struct{}{}
		} else {
			ips[strings.ToLower(ip.String())] = struct{}{}
		}
	}
	return ips
}

func extractAddrHostIP(addr string) string {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	trimmed = strings.Trim(trimmed, "[]")
	if idx := strings.IndexByte(trimmed, '%'); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	if ip := net.ParseIP(trimmed); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
		return strings.ToLower(ip.String())
	}
	return strings.ToLower(trimmed)
}

func isLocalAddrEntry(addr string, localIPs map[string]struct{}) bool {
	host := extractAddrHostIP(addr)
	if host == "" {
		return false
	}
	if _, ok := localIPs[host]; ok {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// FilterOutLocalPeers removes any discovered peer that belongs to the local machine
// (e.g. a co-located Pebble or Pebble Remote Desktop instance advertising on a local
// interface IP or loopback address).
func FilterOutLocalPeers(peers []LANDiscoveredPeer) []LANDiscoveredPeer {
	return filterOutLocalPeersWithSet(peers, LocalInterfaceIPs())
}

func filterOutLocalPeersWithSet(peers []LANDiscoveredPeer, localIPs map[string]struct{}) []LANDiscoveredPeer {
	if len(peers) == 0 {
		return peers
	}
	out := make([]LANDiscoveredPeer, 0, len(peers))
	for _, p := range peers {
		isSelf := false
		for _, a := range p.Addrs {
			if isLocalAddrEntry(a, localIPs) {
				isSelf = true
				break
			}
		}
		if isSelf {
			continue
		}
		out = append(out, p)
	}
	return out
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
		if !equalFoldASCII(normalizeMDNSServiceType(st), MDNSServiceType) {
			return false
		}
	}
	if svc := strings.TrimSpace(p.Service); svc != "" {
		if equalFoldASCII(svc, "pebble-remote-desktop") || equalFoldASCII(svc, "pebble-desktop") {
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
