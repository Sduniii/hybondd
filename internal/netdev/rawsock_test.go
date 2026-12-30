package netdev

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
)

func TestBuildEthernetIPv6GREFrame(t *testing.T) {
	dstMAC := net.HardwareAddr{0x3c, 0xf0, 0x83, 0x3c, 0x3e, 0x33}
	srcMAC := net.HardwareAddr{0xbc, 0x24, 0x11, 0x40, 0x10, 0xa4}
	srcIP := netip.MustParseAddr("2001:db8:1::1")
	dstIP := netip.MustParseAddr("2001:db8:2::1")
	grePayload := []byte{0x20, 0x00, 0x01, 0x01, 0x00, 0x00, 0x00, 0x00, 0xaa, 0xbb}

	frame, err := buildEthernetIPv6GREFrame(dstMAC, srcMAC, srcIP, dstIP, grePayload)
	if err != nil {
		t.Fatalf("buildEthernetIPv6GREFrame() error: %v", err)
	}
	if len(frame) != 14+40+len(grePayload) {
		t.Fatalf("frame length = %d, want %d", len(frame), 14+40+len(grePayload))
	}
	if !bytes.Equal(frame[0:6], dstMAC) {
		t.Fatalf("dstMAC = %x, want %x", frame[0:6], dstMAC)
	}
	if !bytes.Equal(frame[6:12], srcMAC) {
		t.Fatalf("srcMAC = %x, want %x", frame[6:12], srcMAC)
	}
	if binary.BigEndian.Uint16(frame[12:14]) != 0x86dd {
		t.Fatalf("ethertype = 0x%04x, want 0x86dd", binary.BigEndian.Uint16(frame[12:14]))
	}
	if frame[14]>>4 != 6 {
		t.Fatalf("IP version = %d, want 6", frame[14]>>4)
	}
	if gotLen := binary.BigEndian.Uint16(frame[18:20]); gotLen != uint16(len(grePayload)) {
		t.Fatalf("payload length = %d, want %d", gotLen, len(grePayload))
	}
	if frame[20] != 47 {
		t.Fatalf("next header = %d, want 47", frame[20])
	}
	if frame[21] != 64 {
		t.Fatalf("hop limit = %d, want 64", frame[21])
	}
	s16 := srcIP.As16()
	d16 := dstIP.As16()
	if !bytes.Equal(frame[22:38], s16[:]) {
		t.Fatalf("srcIP mismatch")
	}
	if !bytes.Equal(frame[38:54], d16[:]) {
		t.Fatalf("dstIP mismatch")
	}
	if !bytes.Equal(frame[54:], grePayload) {
		t.Fatalf("GRE payload mismatch")
	}
}

func TestParseFreeBSDIfconfigGlobalIPv6SkipsDeprecatedAndTentative(t *testing.T) {
	sample := `vtnet4: flags=1008843<UP,BROADCAST,RUNNING,SIMPLEX,MULTICAST,LOWER_UP> metric 0 mtu 1500
	inet6 fe80::1234:56ff:fe78:9abc%vtnet4 prefixlen 64 scopeid 0x5
	inet6 fd00:1234::10 prefixlen 64 autoconf
	inet6 2001:db8:aaaa:1111::1 prefixlen 64 deprecated autoconf pltime 1800 vltime 14400
	inet6 2001:db8:bbbb:2222::2 prefixlen 64 autoconf tentative pltime 1800 vltime 14400
	inet6 2001:db8:cccc:3333::3 prefixlen 64 autoconf pltime 1800 vltime 14400
	nd6 options=63<PERFORMNUD,ACCEPT_RTADV,AUTO_LINKLOCAL,NO_RADR>`

	addr, ok := parseFreeBSDIfconfigGlobalIPv6(sample)
	if !ok {
		t.Fatal("expected valid global IPv6 address")
	}
	want := netip.MustParseAddr("2001:db8:cccc:3333::3")
	if addr != want {
		t.Fatalf("got %s, want %s", addr, want)
	}
}
