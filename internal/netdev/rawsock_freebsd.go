//go:build freebsd

package netdev

import (
	"encoding/binary"
	"net"
	"net/netip"
	"syscall"
)

const (
	freebsdIPProtoIPv6 = 41
	freebsdIPv6PktInfo = 46
	freebsdIPv6NextHop = 48
)

func configureRawGREPlatform(_ int, _ int) error {
	return nil
}

// openBPFTX opens /dev/bpf bound to ifaceName with complete-header mode enabled so
// Ethernet+IPv6+GRE frames can be transmitted directly on ifaceName bypassing FIB 0.
func openBPFTX(ifaceName string, srcMAC, routerMAC net.HardwareAddr) (int, error) {
	if len(routerMAC) != 6 || len(srcMAC) != 6 {
		return -1, nil
	}
	fd, err := syscall.Open("/dev/bpf", syscall.O_RDWR, 0)
	if err != nil {
		return -1, err
	}
	if err := syscall.SetBpfInterface(fd, ifaceName); err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	if err := syscall.SetBpfHeadercmpl(fd, 1); err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

// buildSendCmsg constructs IPV6_PKTINFO + IPV6_NEXTHOP ancillary control messages for FreeBSD.
func buildSendCmsg(localIP, nextHop netip.Addr, ifIndex uint32) []byte {
	const (
		pktInfoLen = 20 // struct in6_pktinfo: in6_addr(16) + ipi6_ifindex(4)
		saLen      = 28 // FreeBSD sockaddr_in6: len(1), family(1), port(2), flowinfo(4), addr(16), scope_id(4)
	)
	pktInfoSpace := syscall.CmsgSpace(pktInfoLen)
	nhSpace := syscall.CmsgSpace(saLen)
	buf := make([]byte, pktInfoSpace+nhSpace)

	// cmsg 1: IPV6_PKTINFO
	p16 := localIP.As16()
	pktInfoData := make([]byte, pktInfoLen)
	copy(pktInfoData[0:16], p16[:])
	binary.LittleEndian.PutUint32(pktInfoData[16:20], ifIndex)

	hdr1 := (*syscall.Cmsghdr)(unsafePointer(&buf[0]))
	hdr1.Level = freebsdIPProtoIPv6
	hdr1.Type = freebsdIPv6PktInfo
	hdr1.SetLen(syscall.CmsgLen(pktInfoLen))
	copy(buf[syscall.CmsgLen(0):], pktInfoData)

	// cmsg 2: IPV6_NEXTHOP
	nhData := make([]byte, saLen)
	nhData[0] = saLen
	nhData[1] = syscall.AF_INET6
	a16 := nextHop.As16()
	copy(nhData[8:24], a16[:])
	if nextHop.IsLinkLocalUnicast() {
		binary.LittleEndian.PutUint32(nhData[24:28], ifIndex)
	}

	hdr2 := (*syscall.Cmsghdr)(unsafePointer(&buf[pktInfoSpace]))
	hdr2.Level = freebsdIPProtoIPv6
	hdr2.Type = freebsdIPv6NextHop
	hdr2.SetLen(syscall.CmsgLen(saLen))
	copy(buf[pktInfoSpace+syscall.CmsgLen(0):], nhData)

	return buf
}
