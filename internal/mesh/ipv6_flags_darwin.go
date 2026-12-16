//go:build darwin

package mesh

import (
	"encoding/binary"
	"net"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	siocGIFAFlagIn6   = 0xc1206949 // _IOWR('i', 73, struct in6_ifreq) on darwin
	in6IFFTentative   = 0x0002
	in6IFFDuplicated  = 0x0004
	in6IFFDetached    = 0x0008
	in6IFFDeprecated  = 0x0010
	in6IFFTemporary   = 0x0080
)

type ipv6AddrPreference uint8

const (
	ipv6AddrSkip ipv6AddrPreference = iota
	ipv6AddrTemporary
	ipv6AddrPreferred
)

// classifyIPv6Addr queries Darwin's SIOCGIFAFLAG_IN6 ioctl to filter out
// deprecated, tentative, duplicated, or detached IPv6 addresses and rank
// stable addresses ahead of temporary privacy addresses.
func classifyIPv6Addr(ifaceName string, ip net.IP) ipv6AddrPreference {
	ip16 := ip.To16()
	if ip16 == nil || len(ifaceName) == 0 || len(ifaceName) >= 16 {
		return ipv6AddrPreferred
	}
	fd, err := unix.Socket(unix.AF_INET6, unix.SOCK_DGRAM, 0)
	if err != nil {
		return ipv6AddrPreferred
	}
	defer unix.Close(fd)

	// struct in6_ifreq on darwin (64-bit):
	//   char ifr_name[16]               (offset 0..15)
	//   union {
	//     struct sockaddr_in6 ifru_addr (28 bytes, offset 16..43)
	//     int ifru_flags6               (4 bytes, offset 16..19)
	//     ...                           (largest union member: 272 bytes -> total 288 bytes)
	//   }
	var buf [288]byte
	copy(buf[0:16], ifaceName)
	// sockaddr_in6: sin6_len=28, sin6_family=AF_INET6(30), sin6_addr at offset +8
	buf[16] = 28
	buf[17] = unix.AF_INET6
	copy(buf[16+8:16+24], ip16)

	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(siocGIFAFlagIn6), uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return ipv6AddrPreferred
	}
	flags := binary.LittleEndian.Uint32(buf[16:20])
	if flags&(in6IFFDeprecated|in6IFFTentative|in6IFFDuplicated|in6IFFDetached) != 0 {
		return ipv6AddrSkip
	}
	if flags&in6IFFTemporary != 0 {
		return ipv6AddrTemporary
	}
	return ipv6AddrPreferred
}
