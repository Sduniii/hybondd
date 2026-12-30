package netdev

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"
)

const (
	icmpv6TypeRouterSolicitation  = 133
	icmpv6TypeRouterAdvertisement = 134
	ndOptSourceLinkLayerAddr      = 1
)

// buildRouterSolicitation builds an ICMPv6 Router Solicitation payload,
// appending a Source Link-Layer Address option when mac is a 6-byte MAC address.
func buildRouterSolicitation(mac net.HardwareAddr) []byte {
	if len(mac) == 6 {
		pkt := make([]byte, 16)
		pkt[0] = icmpv6TypeRouterSolicitation
		pkt[8] = ndOptSourceLinkLayerAddr
		pkt[9] = 1
		copy(pkt[10:16], mac)
		return pkt
	}
	pkt := make([]byte, 8)
	pkt[0] = icmpv6TypeRouterSolicitation
	return pkt
}

// isValidRouterAdv reports whether pkt is an ICMPv6 Router Advertisement with a non-zero Router Lifetime.
func isValidRouterAdv(pkt []byte) bool {
	if len(pkt) < 16 {
		return false
	}
	if pkt[0] != icmpv6TypeRouterAdvertisement || pkt[1] != 0 {
		return false
	}
	routerLifetime := binary.BigEndian.Uint16(pkt[6:8])
	return routerLifetime > 0
}

// parseRouterAdvSourceMAC extracts the 6-byte Source Link-Layer Address (option 1) from an RA payload.
func parseRouterAdvSourceMAC(pkt []byte) net.HardwareAddr {
	if len(pkt) < 16 {
		return nil
	}
	off := 16
	for off+2 <= len(pkt) {
		optType := pkt[off]
		optLenBytes := int(pkt[off+1]) * 8
		if optLenBytes == 0 || off+optLenBytes > len(pkt) {
			return nil
		}
		if optType == ndOptSourceLinkLayerAddr && optLenBytes >= 8 {
			mac := make(net.HardwareAddr, 6)
			copy(mac, pkt[off+2:off+8])
			return mac
		}
		off += optLenBytes
	}
	return nil
}

// DiscoverIPv6Router sends ICMPv6 Router Solicitations on ifaceName and returns
// the link-local source address and optional SLLAO MAC of the first valid Router Advertisement.
func DiscoverIPv6Router(ctx context.Context, ifaceName string) (netip.Addr, net.HardwareAddr, error) {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return netip.Addr{}, nil, fmt.Errorf("lookup interface %q: %w", ifaceName, err)
	}

	fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_RAW, syscall.IPPROTO_ICMPV6)
	if err != nil {
		return netip.Addr{}, nil, fmt.Errorf("socket(AF_INET6, SOCK_RAW, ICMPV6): %w", err)
	}
	defer syscall.Close(fd)

	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_IF, iface.Index); err != nil {
		return netip.Addr{}, nil, fmt.Errorf("setsockopt IPV6_MULTICAST_IF(%s): %w", ifaceName, err)
	}
	// RFC 4861 requires Hop Limit = 255 on Router Solicitations.
	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_HOPS, 255); err != nil {
		return netip.Addr{}, nil, fmt.Errorf("setsockopt IPV6_MULTICAST_HOPS: %w", err)
	}

	tv := syscall.NsecToTimeval((500 * time.Millisecond).Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		return netip.Addr{}, nil, fmt.Errorf("setsockopt SO_RCVTIMEO: %w", err)
	}

	dst := &syscall.SockaddrInet6{
		Addr:   [16]byte{0xff, 0x02, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x02},
		ZoneId: uint32(iface.Index),
	}
	rs := buildRouterSolicitation(iface.HardwareAddr)
	buf := make([]byte, 2048)

	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return netip.Addr{}, nil, ctx.Err()
		}
		if err := syscall.Sendto(fd, rs, 0, dst); err != nil {
			return netip.Addr{}, nil, fmt.Errorf("send Router Solicitation on %s: %w", ifaceName, err)
		}

		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if ctx.Err() != nil {
				return netip.Addr{}, nil, ctx.Err()
			}
			n, from, err := syscall.Recvfrom(fd, buf, 0)
			if err != nil {
				if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR) {
					continue
				}
				return netip.Addr{}, nil, fmt.Errorf("recv ICMPv6 on %s: %w", ifaceName, err)
			}
			if !isValidRouterAdv(buf[:n]) {
				continue
			}
			sa6, ok := from.(*syscall.SockaddrInet6)
			if !ok {
				continue
			}
			if sa6.ZoneId != 0 && sa6.ZoneId != uint32(iface.Index) {
				continue
			}
			addr := netip.AddrFrom16(sa6.Addr)
			if addr.IsLinkLocalUnicast() {
				return addr, parseRouterAdvSourceMAC(buf[:n]), nil
			}
		}
	}

	return netip.Addr{}, nil, fmt.Errorf("timeout waiting for Router Advertisement on %s", ifaceName)
}
