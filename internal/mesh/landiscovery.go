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
		lower := strings.ToLower(s)
		if strings.HasSuffix(lower, ".local.") {
			s = strings.TrimSpace(s[:len(s)-len(".local.")])
			continue
		}
		if strings.HasSuffix(lower, ".local") {
			s = strings.TrimSpace(s[:len(s)-len(".local")])
			continue
		}
		break
	}
	return s
}

func normalizeMDNSServiceType(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return MDNSServiceType
	}
	s = strings.TrimSuffix(s, ".")
	if !strings.HasSuffix(strings.ToLower(s), ".local") {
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
	var b strings.Builder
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
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case "primary":
		return 0
	case "standard":
		return 1
	case "on_demand":
		return 2
	default:
		return 3
	}
}
func GroupLANPeersByMesh(peers []LANDiscoveredPeer) []LANMeshGroup {
	if len(peers) == 0 {
		return []LANMeshGroup{}
	}
	buckets := make(map[string][]LANDiscoveredPeer)
	for _, p := range peers {
		key := strings.TrimSpace(p.MeshID)
		zzSet(key == "", &key, "peer:"+strings.TrimSpace(p.PeerID))
		buckets[key] = append(buckets[key], p)
	}
	groups := make([]LANMeshGroup, 0, len(buckets))
	for key, list := range buckets {
		sort.Slice(list, func(i, j int) bool {
			if ri, rj := tierSortRank(list[i].PriorityTier), tierSortRank(list[j].PriorityTier); ri != rj {
				return ri < rj
			}
			if ni, nj := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name); ni != nj {
				return ni < nj
			}
			return list[i].PeerID < list[j].PeerID
		})
		groups = append(groups, LANMeshGroup{MeshID: key, PrimaryPeer: list[0], Peers: list})
	}
	sort.Slice(groups, func(i, j int) bool {
		ni := strings.ToLower(groups[i].PrimaryPeer.Name)
		if nj := strings.ToLower(groups[j].PrimaryPeer.Name); ni != nj {
			return ni < nj
		}
		return groups[i].MeshID < groups[j].MeshID
	})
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
	var ipv4s []net.IP
	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil {
			ipv4s = append(ipv4s, ip4)
		}
	}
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
	instanceName := instanceLabel + "." + svcType
	hostTarget := "pebble-" + sanitizeDNSLabel(shortID) + ".local."
	txtMap := buildMDNSTXTMap(info, svcType, port)
	var ptrRData bytes.Buffer
	if err := encodeDNSName(&ptrRData, instanceName); err != nil {
		return nil, err
	}
	var srvRData bytes.Buffer
	var srvHdr [6]byte
	binary.BigEndian.PutUint16(srvHdr[4:6], port)
	srvRData.Write(srvHdr[:])
	if err := encodeDNSName(&srvRData, hostTarget); err != nil {
		return nil, err
	}
	txtRData, anCount := encodeMDNSTXT(txtMap), uint16(3+len(ipv4s))
	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[2:4], 0x8400)
	binary.BigEndian.PutUint16(hdr[6:8], anCount)
	buf.Write(hdr[:])
	if err := writeDNSRR(&buf, svcType, dnsTypePTR, dnsClassIN, ttl, ptrRData.Bytes()); err != nil {
		return nil, err
	}
	if err := writeDNSRR(&buf, instanceName, dnsTypeSRV, dnsClassIN|0x8000, ttl, srvRData.Bytes()); err != nil {
		return nil, err
	}
	if err := writeDNSRR(&buf, instanceName, dnsTypeTXT, dnsClassIN|0x8000, ttl, txtRData); err != nil {
		return nil, err
	}
	for _, ip4 := range ipv4s {
		if err := writeDNSRR(&buf, hostTarget, dnsTypeA, dnsClassIN|0x8000, ttl, ip4); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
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
func ParseMDNSResponsePacket(pkt []byte, srcIP net.IP) ([]LANDiscoveredPeer, bool) {
	if len(pkt) < 12 {
		return nil, false
	}
	if flags := binary.BigEndian.Uint16(pkt[2:4]); flags&0x8000 == 0 {
		return nil, false
	}
	qdCount, anCount, nsCount, arCount, offset := int(binary.BigEndian.Uint16(pkt[4:6])), int(binary.BigEndian.Uint16(pkt[6:8])), int(binary.BigEndian.Uint16(pkt[8:10])), int(binary.BigEndian.Uint16(pkt[10:12])), 12
	for i := 0; i < qdCount; i++ {
		_, next, err := decodeDNSName(pkt, offset)
		if err != nil || next+4 > len(pkt) {
			return nil, false
		}
		offset = next + 4
	}
	type srvInfo struct {
		target string
		port   int
		ttl    uint32
	}
	ptrs, srvs, txts, hosts, totalRR := make(map[string]uint32), make(map[string]srvInfo), make(map[string]map[string]string), make(map[string][]net.IP), anCount+nsCount+arCount
	for i := 0; i < totalRR; i++ {
		name, next, err := decodeDNSName(pkt, offset)
		if err != nil || next+10 > len(pkt) {
			break
		}
		rrType, ttl, rdLen, rdataStart := binary.BigEndian.Uint16(pkt[next:next+2]), binary.BigEndian.Uint32(pkt[next+4:next+8]), int(binary.BigEndian.Uint16(pkt[next+8:next+10])), next+10
		if rdataStart+rdLen > len(pkt) {
			break
		}
		rdata := pkt[rdataStart : rdataStart+rdLen]
		offset = rdataStart + rdLen
		lowerName := strings.ToLower(name)
		switch rrType {
		case dnsTypePTR:
			isKnownSvc := false
			for _, st := range knownMDNSServiceTypes {
				if strings.EqualFold(name, st) {
					isKnownSvc = true
					break
				}
			}
			if isKnownSvc {
				if target, _, perr := decodeDNSName(pkt, rdataStart); perr == nil {
					ptrs[strings.ToLower(target)] = ttl
				}
			}
		case dnsTypeSRV:
			if rdLen >= 6 {
				port := int(binary.BigEndian.Uint16(rdata[4:6]))
				if target, _, serr := decodeDNSName(pkt, rdataStart+6); serr == nil {
					srvs[lowerName] = srvInfo{target: strings.ToLower(target), port: port, ttl: ttl}
				}
			}
		case dnsTypeTXT:
			txts[lowerName] = decodeMDNSTXT(rdata)
		case dnsTypeA:
			if rdLen == 4 {
				ip := make(net.IP, 4)
				copy(ip, rdata)
				hosts[lowerName] = append(hosts[lowerName], ip)
			}
		case dnsTypeAAAA:
			if rdLen == 16 {
				ip := make(net.IP, 16)
				copy(ip, rdata)
				if !ip.IsLinkLocalUnicast() {
					hosts[lowerName] = append(hosts[lowerName], ip)
				}
			}
		}
	}
	candidates := make(map[string]struct{})
	for inst := range ptrs {
		candidates[inst] = struct{}{}
	}
	for inst := range txts {
		for _, st := range knownMDNSServiceTypes {
			if strings.HasSuffix(inst, "."+strings.ToLower(st)) {
				candidates[inst] = struct{}{}
				break
			}
		}
	}
	if len(candidates) == 0 {
		return nil, false
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	var out []LANDiscoveredPeer
	for inst := range candidates {
		if ttl, ok := ptrs[inst]; ok && ttl == 0 {
			continue
		}
		kv := txts[inst]
		if len(kv) == 0 {
			continue
		}
		peerID := strings.TrimSpace(kv["peer"])
		if peerID == "" {
			continue
		}
		pid, pidErr := ParsePeerID(peerID)
		detectedSvcType := MDNSServiceType
		for _, st := range knownMDNSServiceTypes {
			if strings.HasSuffix(inst, "."+strings.ToLower(st)) {
				detectedSvcType = st
				break
			}
		}
		isRemoteDesktopSvc := detectedSvcType == MDNSRemoteDesktopServiceType || detectedSvcType == MDNSDesktopLegacyServiceType
		if pidErr != nil && !isRemoteDesktopSvc {
			continue
		}
		meshPort, _ := strconv.Atoi(strings.TrimSpace(kv["mport"]))
		httpPort, _ := strconv.Atoi(strings.TrimSpace(kv["hport"]))
		txtPort, _ := strconv.Atoi(strings.TrimSpace(kv["port"]))
		meshPeers, _ := strconv.Atoi(strings.TrimSpace(kv["mesh_peers"]))
		srv := srvs[inst]
		if isRemoteDesktopSvc {
			zzSet(httpPort <= 0 && txtPort > 0, &httpPort, txtPort)
			zzSet(httpPort <= 0 && srv.port > 0, &httpPort, srv.port)
		} else {
			zzSet(meshPort <= 0 && srv.port > 0, &meshPort, srv.port)
		}
		connectPort := meshPort
		if connectPort <= 0 {
			connectPort = httpPort
		}
		if connectPort <= 0 || connectPort > 65535 {
			continue
		}
		var ips []net.IP
		if srv.target != "" {
			ips = append(ips, hosts[srv.target]...)
		}
		if len(ips) == 0 && srcIP != nil {
			if ip4 := srcIP.To4(); ip4 != nil {
				ips = append(ips, ip4)
			} else if !srcIP.IsLinkLocalUnicast() {
				ips = append(ips, srcIP)
			}
		}
		var addrs []string
		seenAddr := make(map[string]struct{})
		for _, ip := range ips {
			addr := net.JoinHostPort(ip.String(), strconv.Itoa(connectPort))
			if _, ok := seenAddr[addr]; ok {
				continue
			}
			seenAddr[addr], addrs = struct{}{}, append(addrs, addr)
		}
		if len(addrs) == 0 {
			continue
		}
		canonicalPeerID := peerID
		meshLink := ""
		if pidErr == nil {
			canonicalPeerID = pid.String()
			if meshPort > 0 {
				meshLink = FormatPeerLink(pid, addrs[0])
			}
		}
		name := strings.TrimSpace(kv["name"])
		if name == "" {
			if pidErr == nil {
				name = pid.ShortString()
			} else {
				name = canonicalPeerID
			}
		}
		out = append(out, LANDiscoveredPeer{
			PeerID:       canonicalPeerID,
			MeshID:       strings.TrimSpace(kv["mesh"]),
			HostID:       strings.TrimSpace(kv["host"]),
			Name:         name,
			Hostname:     strings.TrimSpace(kv["hostname"]),
			OS:           strings.TrimSpace(kv["os"]),
			Arch:         strings.TrimSpace(kv["arch"]),
			Service:      strings.TrimSpace(kv["service"]),
			ServiceType:  detectedSvcType,
			PriorityTier: strings.TrimSpace(kv["tier"]),
			MeshPort:     meshPort,
			HTTPPort:     httpPort,
			MeshPeers:    meshPeers,
			Version:      strings.TrimSpace(kv["ver"]),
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
				if peers, ok := ParseMDNSResponsePacket(buf[:n], srcIP); ok {
					selfPeerID := ""
					if info, okInfo := a.infoFn(); okInfo {
						selfPeerID = strings.TrimSpace(info.PeerID)
					}
					for _, p := range peers {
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
	found := make(map[string]LANDiscoveredPeer)
	ingestPacket := func(data []byte, src *net.UDPAddr) {
		var srcIP net.IP
		if src != nil {
			srcIP = src.IP
		}
		peers, ok := ParseMDNSResponsePacket(data, srcIP)
		if !ok {
			return
		}
		foundMu.Lock()
		defer foundMu.Unlock()
		for _, p := range peers {
			key := strings.ToLower(strings.TrimSpace(p.PeerID))
			if key == "" || (exclude != "" && key == exclude) {
				continue
			}
			if prev, exists := found[key]; exists {
				seen, merged := make(map[string]struct{}, len(prev.Addrs)+len(p.Addrs)), make([]string, 0, len(prev.Addrs)+len(p.Addrs))
				for _, a := range append(prev.Addrs, p.Addrs...) {
					if _, ok := seen[a]; ok {
						continue
					}
					seen[a], merged = struct{}{}, append(merged, a)
				}
				if p.Addrs = merged; len(merged) > 0 {
					if pid, perr := ParsePeerID(p.PeerID); perr == nil {
						p.MeshLink = FormatPeerLink(pid, merged[0])
					}
				}
			}
			found[key] = p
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
	out := make([]LANDiscoveredPeer, 0, len(found))
	for _, p := range found {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if ri, rj := tierSortRank(out[i].PriorityTier), tierSortRank(out[j].PriorityTier); ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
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
