package dhcp

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
)

func TestDHCPv4RoundTripSynthetic(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0xaa, 0xbb, 0xcc, 0xdd, 0xee}
	disc := BuildDiscoverPacket(0x12345678, mac, "opnsense-hybondd")
	if len(disc) < 328 {
		t.Fatalf("unexpected discover len: %d", len(disc))
	}
	if disc[0]>>4 != 4 || disc[9] != 17 {
		t.Fatalf("invalid IPv4/UDP header")
	}

	// Build synthetic Offer (RFC 5737 documentation IP).
	offered := netip.MustParseAddr("198.51.100.42")
	srv := netip.MustParseAddr("198.51.100.1")
	req := BuildRequestPacket(0x12345678, mac, offered, srv, "opnsense-hybondd")
	if req[0]>>4 != 4 {
		t.Fatal("invalid request packet")
	}

	// Construct fake reply reusing buildDHCPv4Packet layout with Boot Reply = 2 and ports 67->68.
	opts := []byte{
		53, 1, DHCPv4MsgAck,
		1, 4, 255, 255, 255, 0,
		3, 4, 198, 51, 100, 1,
		51, 4, 0, 0, 14, 16, // 3600s
		54, 4, 198, 51, 100, 1,
		255,
	}
	pkt := buildDHCPv4Packet(0x12345678, mac, srv, opts)
	binary.BigEndian.PutUint16(pkt[20:22], 67)
	binary.BigEndian.PutUint16(pkt[22:24], 68)
	pkt[28] = 2 // Boot Reply
	o4 := offered.As4()
	copy(pkt[28+16:28+20], o4[:])

	lease, err := ParseDHCPv4Packet(pkt)
	if err != nil {
		t.Fatalf("ParseDHCPv4Packet failed: %v", err)
	}
	if lease.MsgType != DHCPv4MsgAck || lease.IP != offered || lease.Router != srv || lease.PrefixLen != 24 {
		t.Fatalf("unexpected lease: %+v", lease)
	}
}

func TestDHCPv6PDRoundTripSynthetic(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0x11, 0x22, 0x33, 0x44, 0x55}
	sol := BuildDHCPv6Solicit(0xabcdef, mac, 1)
	if sol[0]>>4 != 6 || sol[6] != 17 {
		t.Fatal("invalid IPv6/UDP Solicit")
	}

	pfx := netip.MustParsePrefix("2001:db8:abcd:ef00::/56")
	srvDUID := []byte{0x00, 0x03, 0x00, 0x01, 0x02, 0x00, 0x00, 0x00, 0x00, 0x01}

	var iapfx [25]byte
	binary.BigEndian.PutUint32(iapfx[0:4], 1800)
	binary.BigEndian.PutUint32(iapfx[4:8], 3600)
	iapfx[8] = 56
	a16 := pfx.Addr().As16()
	copy(iapfx[9:25], a16[:])
	iapd := make([]byte, 12)
	binary.BigEndian.PutUint32(iapd[0:4], 1)
	iapd = appendOpt6(iapd, 26, iapfx[:])

	replyMsg := []byte{DHCPv6MsgReply, 0xab, 0xcd, 0xef}
	replyMsg = appendOpt6(replyMsg, 2, srvDUID)
	replyMsg = appendOpt6(replyMsg, 25, iapd)

	srvLL := netip.MustParseAddr("fe80::1")
	pkt := buildUDP6Packet(srvLL, LinkLocalFromMAC(mac), 547, 546, replyMsg)

	lease, err := ParseDHCPv6Packet(pkt)
	if err != nil {
		t.Fatalf("ParseDHCPv6Packet failed: %v", err)
	}
	if lease.MsgType != DHCPv6MsgReply || lease.XID != 0xabcdef || lease.Prefix != pfx {
		t.Fatalf("unexpected DHCPv6-PD lease: %+v", lease)
	}
}
