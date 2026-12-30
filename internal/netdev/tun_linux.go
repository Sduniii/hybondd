//go:build linux

package netdev

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	linuxTUNSETIFF = 0x400454ca
	linuxIFFTUN    = 0x0001
	linuxIFFNOPI   = 0x1000
)

type linuxIfreq struct {
	Name  [16]byte
	Flags uint16
	Pad   [22]byte
}

type linuxTun struct {
	f         *os.File
	ifaceName string
}

// OpenTun opens a Linux /dev/net/tun device with IFF_TUN|IFF_NO_PI.
func OpenTun(desiredName string, mtu int) (TunDevice, error) {
	f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}
	var req linuxIfreq
	copy(req.Name[:], desiredName)
	req.Flags = linuxIFFTUN | linuxIFFNOPI
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), linuxTUNSETIFF, uintptr(unsafe.Pointer(&req)))
	if errno != 0 {
		f.Close()
		return nil, fmt.Errorf("ioctl TUNSETIFF: %w", errno)
	}
	actualName := strings.TrimRight(string(req.Name[:]), "\x00")
	_ = runIP("link", "set", "dev", actualName, "mtu", strconv.Itoa(mtu), "up")
	return &linuxTun{f: f, ifaceName: actualName}, nil
}

func (t *linuxTun) Name() string { return t.ifaceName }

func (t *linuxTun) ReadPacket(buf []byte) (int, error) {
	return t.f.Read(buf)
}

func (t *linuxTun) WritePacket(pkt []byte) error {
	if len(pkt) < 1 {
		return errors.New("empty packet")
	}
	_, err := t.f.Write(pkt)
	return err
}

func (t *linuxTun) ConfigureIPv4(ip, _, _ netip.Addr) error {
	if !ip.IsValid() || !ip.Is4() {
		return fmt.Errorf("invalid IPv4 address: %v", ip)
	}
	return runIP("addr", "replace", ip.String()+"/32", "dev", t.ifaceName)
}

func (t *linuxTun) ConfigurePrefix6(pfx netip.Prefix) error {
	if !pfx.IsValid() || !pfx.Addr().Is6() {
		return fmt.Errorf("invalid IPv6 prefix: %v", pfx)
	}
	a16 := pfx.Addr().As16()
	a16[15] |= 0x01
	addr := netip.AddrFrom16(a16)
	return runIP("-6", "addr", "replace", addr.String()+"/64", "dev", t.ifaceName)
}

func (t *linuxTun) Close() error {
	return t.f.Close()
}

func runIP(args ...string) error {
	cmd := exec.Command("ip", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ip %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
