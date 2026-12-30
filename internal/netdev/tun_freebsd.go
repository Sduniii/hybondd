//go:build freebsd

package netdev

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	// FreeBSD _IOW('t', 96, int) = 0x80047460
	freebsdTUNSIFHEAD = 0x80047460
	freebsdAFINET     = 2
	freebsdAFINET6    = 28
)

type freebsdTun struct {
	f         *os.File
	origName  string
	ifaceName string
	mtu       int

	rdBuf []byte
	wrMu  sync.Mutex
	wrBuf []byte
}

// OpenTun allocates a fresh FreeBSD tun interface via `ifconfig tun create`,
// enables 4-byte AF header mode, and renames it to desiredName.
func OpenTun(desiredName string, mtu int) (TunDevice, error) {
	out, err := exec.Command("/sbin/ifconfig", "tun", "create").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("ifconfig tun create: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	origName := strings.TrimSpace(string(out))
	if origName == "" {
		return nil, errors.New("ifconfig tun create returned empty interface name")
	}

	devPath := fmt.Sprintf("/dev/%s", origName)
	fd, err := syscall.Open(devPath, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = runIfconfig(origName, "destroy")
		return nil, fmt.Errorf("open %s: %w", devPath, err)
	}

	enable := int32(1)
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), freebsdTUNSIFHEAD, uintptr(unsafe.Pointer(&enable)))
	if errno != 0 {
		_ = syscall.Close(fd)
		_ = runIfconfig(origName, "destroy")
		return nil, fmt.Errorf("ioctl TUNSIFHEAD on %s: %w", origName, errno)
	}
	f := os.NewFile(uintptr(fd), devPath)

	curName := origName
	if desiredName != "" && desiredName != origName {
		if err := runIfconfig(origName, "name", desiredName); err != nil {
			f.Close()
			_ = runIfconfig(origName, "destroy")
			return nil, fmt.Errorf("rename %s -> %s: %w", origName, desiredName, err)
		}
		curName = desiredName
	}

	if err := runIfconfig(curName, "mtu", strconv.Itoa(mtu), "up"); err != nil {
		f.Close()
		_ = runIfconfig(curName, "destroy")
		return nil, fmt.Errorf("bring up %s: %w", curName, err)
	}

	return &freebsdTun{
		f:         f,
		origName:  origName,
		ifaceName: curName,
		mtu:       mtu,
		rdBuf:     make([]byte, 2052),
		wrBuf:     make([]byte, 2052),
	}, nil
}

func (t *freebsdTun) Name() string { return t.ifaceName }

func (t *freebsdTun) ReadPacket(buf []byte) (int, error) {
	need := len(buf) + 4
	if cap(t.rdBuf) < need {
		t.rdBuf = make([]byte, need)
	}
	tmp := t.rdBuf[:need]
	n, err := t.f.Read(tmp)
	if err != nil {
		return 0, err
	}
	if n <= 4 {
		return 0, errors.New("short tun read (missing 4-byte AF header)")
	}
	copy(buf, tmp[4:n])
	return n - 4, nil
}

func (t *freebsdTun) WritePacket(pkt []byte) error {
	if len(pkt) < 1 {
		return errors.New("empty packet")
	}
	var af uint32
	switch pkt[0] >> 4 {
	case 4:
		af = freebsdAFINET
	case 6:
		af = freebsdAFINET6
	default:
		return fmt.Errorf("unknown ip version %d", pkt[0]>>4)
	}
	need := 4 + len(pkt)
	t.wrMu.Lock()
	if cap(t.wrBuf) < need {
		t.wrBuf = make([]byte, need)
	}
	frame := t.wrBuf[:need]
	binary.BigEndian.PutUint32(frame[0:4], af)
	copy(frame[4:], pkt)
	_, err := t.f.Write(frame)
	t.wrMu.Unlock()
	return err
}

func (t *freebsdTun) ConfigureIPv4(ip, mask, peer netip.Addr) error {
	if !ip.IsValid() || !ip.Is4() {
		return fmt.Errorf("invalid IPv4 address: %v", ip)
	}
	args := []string{t.ifaceName, "inet", ip.String()}
	if peer.IsValid() && peer.Is4() {
		args = append(args, peer.String())
	} else {
		args = append(args, ip.String())
	}
	if mask.IsValid() && mask.Is4() {
		args = append(args, "netmask", mask.String())
	}
	args = append(args, "up")
	return runIfconfig(args...)
}

func (t *freebsdTun) ConfigurePrefix6(pfx netip.Prefix) error {
	if !pfx.IsValid() || !pfx.Addr().Is6() {
		return fmt.Errorf("invalid IPv6 prefix: %v", pfx)
	}
	// Assign ::1 out of the delegated /56 prefix on the tunnel interface.
	a16 := pfx.Addr().As16()
	a16[15] |= 0x01
	addr := netip.AddrFrom16(a16)
	if err := runIfconfig(t.ifaceName, "inet6", "-ifdisabled", fmt.Sprintf("%s/64", addr.String()), "up"); err != nil {
		return err
	}
	// Ensure a deterministic link-local peer host route (fe80::2%iface) for OPNsense HYB_GW6 route-to & dpinger.
	peerLL := fmt.Sprintf("fe80::2%%%s", t.ifaceName)
	_ = runCmdTimeout(3*time.Second, "/sbin/route", "-n", "delete", "-inet6", "-host", peerLL)
	_ = runCmdTimeout(3*time.Second, "/sbin/route", "-n", "add", "-inet6", "-host", peerLL, "-interface", t.ifaceName)
	return nil
}

func (t *freebsdTun) Close() error {
	err := t.f.Close()
	_ = runIfconfigTimeout(3*time.Second, t.ifaceName, "down")
	_ = runIfconfigTimeout(3*time.Second, t.ifaceName, "destroy")
	return err
}

func runIfconfig(args ...string) error {
	return runIfconfigTimeout(5*time.Second, args...)
}

func runIfconfigTimeout(timeout time.Duration, args ...string) error {
	return runCmdTimeout(timeout, "/sbin/ifconfig", args...)
}

func runCmdTimeout(timeout time.Duration, bin string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w (%s)", bin, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
