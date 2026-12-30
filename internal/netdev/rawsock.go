package netdev

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	ipProtoGRE      = 47
	ethHdrLen       = 14
	ipv6HdrLen      = 40
	defaultHopLimit = 64
)

// RawGRESocket wraps a raw IPv6 GRE socket (IPPROTO_GRE = 47) bound to a local IPv6 source,
// with optional FreeBSD /dev/bpf Ethernet+IPv6 direct TX bypass for policy-routed links.
type RawGRESocket struct {
	fd          int
	bpfFD       int
	ifaceName   string
	ifIndex     uint32
	srcMAC      net.HardwareAddr
	routerMAC   net.HardwareAddr
	localIP     netip.Addr
	nextHop     netip.Addr
	lastTimeout time.Duration

	txMu  sync.Mutex
	txBuf []byte
}

// OpenRawGRESocket opens and binds an AF_INET6 SOCK_RAW IPPROTO_GRE socket to localIP.
// When routerMAC is provided on platforms supporting BPF TX, outgoing packets are sent
// directly on ifaceName with Ethernet+IPv6 headers, bypassing kernel FIB lookup.
func OpenRawGRESocket(ifaceName string, localIP, nextHop netip.Addr, routerMAC net.HardwareAddr) (*RawGRESocket, error) {
	if !localIP.IsValid() || !localIP.Is6() {
		return nil, fmt.Errorf("invalid local IPv6 address: %v", localIP)
	}
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return nil, fmt.Errorf("lookup interface %q: %w", ifaceName, err)
	}

	fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_RAW, ipProtoGRE)
	if err != nil {
		return nil, fmt.Errorf("socket(AF_INET6, SOCK_RAW, GRE): %w", err)
	}

	if err := configureRawGREPlatform(fd, iface.Index); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}

	sa := &syscall.SockaddrInet6{Addr: localIP.As16()}
	if err := syscall.Bind(fd, sa); err != nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("bind raw GRE to %s: %w", localIP, err)
	}

	// Best-effort larger socket buffers to absorb high-throughput 5G/DSL bursts.
	for _, opt := range []int{syscall.SO_RCVBUF, syscall.SO_SNDBUF} {
		for _, sz := range []int{4 << 20, 1 << 20, 512 << 10} {
			if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, opt, sz); err == nil {
				break
			}
		}
	}

	bpfFD, err := openBPFTX(ifaceName, iface.HardwareAddr, routerMAC)
	if err != nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("open BPF TX on %q: %w", ifaceName, err)
	}

	return &RawGRESocket{
		fd:        fd,
		bpfFD:     bpfFD,
		ifaceName: ifaceName,
		ifIndex:   uint32(iface.Index),
		srcMAC:    append(net.HardwareAddr(nil), iface.HardwareAddr...),
		routerMAC: append(net.HardwareAddr(nil), routerMAC...),
		localIP:   localIP,
		nextHop:   nextHop,
		txBuf:     make([]byte, 2048),
	}, nil
}

func (s *RawGRESocket) LocalIP() netip.Addr { return s.localIP }
func (s *RawGRESocket) Interface() string   { return s.ifaceName }

// encodeEthernetIPv6GREInto encodes Ethernet + IPv6 (next header = 47) + GRE into dst.
func encodeEthernetIPv6GREInto(dst []byte, dstMAC, srcMAC net.HardwareAddr, srcIP, dstIP netip.Addr, grePkt []byte) (int, error) {
	if len(dstMAC) != 6 || len(srcMAC) != 6 {
		return 0, fmt.Errorf("invalid MAC lengths dst=%d src=%d", len(dstMAC), len(srcMAC))
	}
	if !srcIP.IsValid() || !srcIP.Is6() || !dstIP.IsValid() || !dstIP.Is6() {
		return 0, fmt.Errorf("invalid IPv6 endpoints src=%v dst=%v", srcIP, dstIP)
	}
	if len(grePkt) > 65535 {
		return 0, fmt.Errorf("GRE payload too large: %d", len(grePkt))
	}

	totalLen := ethHdrLen + ipv6HdrLen + len(grePkt)
	if len(dst) < totalLen {
		return 0, fmt.Errorf("destination buffer too small: %d < %d", len(dst), totalLen)
	}

	copy(dst[0:6], dstMAC)
	copy(dst[6:12], srcMAC)
	dst[12] = 0x86
	dst[13] = 0xdd

	// IPv6 header: Version=6, Traffic Class=0, Flow Label=0
	dst[14] = 0x60
	dst[15] = 0
	dst[16] = 0
	dst[17] = 0
	binary.BigEndian.PutUint16(dst[18:20], uint16(len(grePkt)))
	dst[20] = ipProtoGRE
	dst[21] = defaultHopLimit
	s16 := srcIP.As16()
	d16 := dstIP.As16()
	copy(dst[22:38], s16[:])
	copy(dst[38:54], d16[:])
	copy(dst[54:totalLen], grePkt)
	return totalLen, nil
}

// buildEthernetIPv6GREFrame encodes a complete Ethernet + IPv6 (next header = 47) + GRE frame.
func buildEthernetIPv6GREFrame(dstMAC, srcMAC net.HardwareAddr, srcIP, dstIP netip.Addr, grePkt []byte) ([]byte, error) {
	frame := make([]byte, ethHdrLen+ipv6HdrLen+len(grePkt))
	n, err := encodeEthernetIPv6GREInto(frame, dstMAC, srcMAC, srcIP, dstIP, grePkt)
	if err != nil {
		return nil, err
	}
	return frame[:n], nil
}

// SendTo sends a GRE packet (starting with the GRE header) to dstIP.
func (s *RawGRESocket) SendTo(dstIP netip.Addr, grePkt []byte) error {
	if !dstIP.IsValid() || !dstIP.Is6() {
		return fmt.Errorf("invalid destination IPv6: %v", dstIP)
	}
	if s.bpfFD >= 0 && len(s.routerMAC) == 6 && len(s.srcMAC) == 6 {
		need := ethHdrLen + ipv6HdrLen + len(grePkt)
		s.txMu.Lock()
		if cap(s.txBuf) < need {
			s.txBuf = make([]byte, need)
		}
		frame := s.txBuf[:need]
		nEnc, err := encodeEthernetIPv6GREInto(frame, s.routerMAC, s.srcMAC, s.localIP, dstIP, grePkt)
		if err != nil {
			s.txMu.Unlock()
			return err
		}
		n, err := syscall.Write(s.bpfFD, frame[:nEnc])
		s.txMu.Unlock()
		if err != nil {
			return fmt.Errorf("bpf write on %s: %w", s.ifaceName, err)
		}
		if n != nEnc {
			return fmt.Errorf("bpf short write on %s: %d/%d", s.ifaceName, n, nEnc)
		}
		return nil
	}

	sa := &syscall.SockaddrInet6{Addr: dstIP.As16()}
	if s.nextHop.IsValid() && s.nextHop.Is6() {
		if oob := buildSendCmsg(s.localIP, s.nextHop, s.ifIndex); len(oob) > 0 {
			return syscall.Sendmsg(s.fd, grePkt, oob, sa, 0)
		}
	}
	return syscall.Sendto(s.fd, grePkt, 0, sa)
}

// RecvFrom reads one incoming GRE packet with a timeout.
func (s *RawGRESocket) RecvFrom(buf []byte, timeout time.Duration) (int, netip.Addr, error) {
	if timeout > 0 && timeout != s.lastTimeout {
		tv := syscall.NsecToTimeval(timeout.Nanoseconds())
		_ = syscall.SetsockoptTimeval(s.fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
		s.lastTimeout = timeout
	}
	n, from, err := syscall.Recvfrom(s.fd, buf, 0)
	if err != nil {
		return 0, netip.Addr{}, err
	}
	var src netip.Addr
	if sa6, ok := from.(*syscall.SockaddrInet6); ok {
		src = netip.AddrFrom16(sa6.Addr)
	}
	return n, src, nil
}

func (s *RawGRESocket) Close() error {
	var errBPF error
	if s.bpfFD >= 0 {
		errBPF = syscall.Close(s.bpfFD)
		s.bpfFD = -1
	}
	return errors.Join(syscall.Close(s.fd), errBPF)
}

// GetGlobalIPv6 returns the preferred non-deprecated, non-tentative global unicast IPv6 address on ifaceName.
func GetGlobalIPv6(ifaceName string) (netip.Addr, error) {
	if runtime.GOOS == "freebsd" {
		out, err := exec.Command("/sbin/ifconfig", ifaceName, "inet6").CombinedOutput()
		if err != nil {
			return netip.Addr{}, fmt.Errorf("ifconfig %s inet6: %w", ifaceName, err)
		}
		if addr, ok := parseFreeBSDIfconfigGlobalIPv6(string(out)); ok {
			return addr, nil
		}
		return netip.Addr{}, fmt.Errorf("no valid non-deprecated global IPv6 address on %q", ifaceName)
	}

	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("interface %q: %w", ifaceName, err)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return netip.Addr{}, fmt.Errorf("addrs on %q: %w", ifaceName, err)
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil || ipNet.IP.To4() != nil {
			continue
		}
		addr, ok := netip.AddrFromSlice(ipNet.IP.To16())
		if !ok || !isGlobalUnicastIPv6(addr) {
			continue
		}
		return addr, nil
	}
	return netip.Addr{}, fmt.Errorf("no global IPv6 address on %q", ifaceName)
}

func isGlobalUnicastIPv6(addr netip.Addr) bool {
	if !addr.IsValid() || !addr.Is6() {
		return false
	}
	if addr.IsLinkLocalUnicast() || addr.IsLoopback() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	// Skip ULA (fc00::/7).
	b := addr.As16()
	return b[0]&0xfe != 0xfc
}

func parseFreeBSDIfconfigGlobalIPv6(out string) (netip.Addr, bool) {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "inet6" {
			continue
		}
		addrStr := fields[1]
		if idx := strings.IndexByte(addrStr, '%'); idx >= 0 {
			addrStr = addrStr[:idx]
		}
		addr, err := netip.ParseAddr(addrStr)
		if err != nil || !isGlobalUnicastIPv6(addr) {
			continue
		}
		flags := " " + strings.ToLower(strings.Join(fields[2:], " ")) + " "
		if strings.Contains(flags, " deprecated ") ||
			strings.Contains(flags, " tentative ") ||
			strings.Contains(flags, " duplicated ") ||
			strings.Contains(flags, " detached ") ||
			strings.Contains(flags, " anycast ") {
			continue
		}
		return addr, true
	}
	return netip.Addr{}, false
}
