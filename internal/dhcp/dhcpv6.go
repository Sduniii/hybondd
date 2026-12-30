package dhcp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

const (
	DHCPv6MsgSolicit   uint8 = 1
	DHCPv6MsgAdvertise uint8 = 2
	DHCPv6MsgRequest   uint8 = 3
	DHCPv6MsgReply     uint8 = 7
)

var allDHCPv6Relays = netip.MustParseAddr("ff02::1:2")

// Lease6PD holds a delegated IPv6 prefix obtained via DHCPv6-PD inside the GRE tunnel.
type Lease6PD struct {
	MsgType           uint8
	XID               uint32
	ServerDUID        []byte
	IAID              uint32
	Prefix            netip.Prefix
	PreferredLifetime time.Duration
	ValidLifetime     time.Duration
}

// LinkLocalFromMAC derives an RFC 4291 EUI-64 link-local IPv6 address from a 6-byte MAC.
func LinkLocalFromMAC(mac net.HardwareAddr) netip.Addr {
	var raw [16]byte
	raw[0] = 0xfe
	raw[1] = 0x80
	raw[8] = mac[0] ^ 0x02
	raw[9] = mac[1]
	raw[10] = mac[2]
	raw[11] = 0xff
	raw[12] = 0xfe
	raw[13] = mac[3]
	raw[14] = mac[4]
	raw[15] = mac[5]
	return netip.AddrFrom16(raw)
}

// BuildDUIDLL builds a DUID-LL (Type 3, Hardware Ethernet) matching Speedport's format.
func BuildDUIDLL(mac net.HardwareAddr) []byte {
	out := make([]byte, 10)
	binary.BigEndian.PutUint16(out[0:2], 3) // DUID-LL
	binary.BigEndian.PutUint16(out[2:4], 1) // Ethernet
	copy(out[4:10], mac[:6])
	return out
}

// BuildDHCPv6Solicit builds an inner IPv6+UDP+DHCPv6 Solicit (IA_PD) packet.
func BuildDHCPv6Solicit(xid uint32, mac net.HardwareAddr, iaid uint32) []byte {
	duid := BuildDUIDLL(mac)
	msg := make([]byte, 0, 64)
	msg = append(msg, DHCPv6MsgSolicit, byte(xid>>16), byte(xid>>8), byte(xid))
	// Option 1: Client ID
	msg = appendOpt6(msg, 1, duid)
	// Option 8: Elapsed Time = 0
	msg = appendOpt6(msg, 8, []byte{0, 0})
	// Option 6: ORO (DNS recursive name server 23)
	msg = appendOpt6(msg, 6, []byte{0, 23})
	// Option 25: IA_PD (IAID + T1 + T2)
	var iapd [12]byte
	binary.BigEndian.PutUint32(iapd[0:4], iaid)
	msg = appendOpt6(msg, 25, iapd[:])

	return buildUDP6Packet(LinkLocalFromMAC(mac), allDHCPv6Relays, 546, 547, msg)
}

// BuildDHCPv6Request builds an inner IPv6+UDP+DHCPv6 Request (IA_PD) packet.
func BuildDHCPv6Request(xid uint32, mac net.HardwareAddr, serverDUID []byte, iaid uint32, pfx netip.Prefix) []byte {
	duid := BuildDUIDLL(mac)
	msg := make([]byte, 0, 112)
	msg = append(msg, DHCPv6MsgRequest, byte(xid>>16), byte(xid>>8), byte(xid))
	msg = appendOpt6(msg, 1, duid)
	msg = appendOpt6(msg, 2, serverDUID)
	msg = appendOpt6(msg, 8, []byte{0, 0})
	msg = appendOpt6(msg, 6, []byte{0, 23})

	// Option 25: IA_PD containing Option 26 IA_Prefix
	var iapfx [25]byte
	binary.BigEndian.PutUint32(iapfx[0:4], 1800)
	binary.BigEndian.PutUint32(iapfx[4:8], 3600)
	iapfx[8] = uint8(pfx.Bits())
	a16 := pfx.Addr().As16()
	copy(iapfx[9:25], a16[:])

	iapd := make([]byte, 12, 12+4+len(iapfx))
	binary.BigEndian.PutUint32(iapd[0:4], iaid)
	iapd = appendOpt6(iapd, 26, iapfx[:])
	msg = appendOpt6(msg, 25, iapd)

	return buildUDP6Packet(LinkLocalFromMAC(mac), allDHCPv6Relays, 546, 547, msg)
}

func appendOpt6(dst []byte, code uint16, val []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, code)
	dst = binary.BigEndian.AppendUint16(dst, uint16(len(val)))
	return append(dst, val...)
}

func buildUDP6Packet(src, dst netip.Addr, srcPort, dstPort uint16, payload []byte) []byte {
	udpLen := 8 + len(payload)
	pkt := make([]byte, 40+udpLen)
	pkt[0] = 0x60
	binary.BigEndian.PutUint16(pkt[4:6], uint16(udpLen))
	pkt[6] = 17 // UDP
	pkt[7] = 64 // Hop Limit
	s16 := src.As16()
	d16 := dst.As16()
	copy(pkt[8:24], s16[:])
	copy(pkt[24:40], d16[:])

	binary.BigEndian.PutUint16(pkt[40:42], srcPort)
	binary.BigEndian.PutUint16(pkt[42:44], dstPort)
	binary.BigEndian.PutUint16(pkt[44:46], uint16(udpLen))
	copy(pkt[48:], payload)

	binary.BigEndian.PutUint16(pkt[46:48], udpChecksum6(s16[:], d16[:], pkt[40:]))
	return pkt
}

// ParseDHCPv6Packet parses an inner IPv6+UDP+DHCPv6 Advertise or Reply packet.
func ParseDHCPv6Packet(pkt []byte) (*Lease6PD, error) {
	if len(pkt) < 48 {
		return nil, errors.New("ipv6 packet too short for udp")
	}
	if pkt[0]>>4 != 6 {
		return nil, errors.New("not an ipv6 packet")
	}
	if pkt[6] != 17 {
		return nil, fmt.Errorf("expected UDP (17), got %d", pkt[6])
	}
	srcPort := binary.BigEndian.Uint16(pkt[40:42])
	dstPort := binary.BigEndian.Uint16(pkt[42:44])
	if srcPort != 547 || dstPort != 546 {
		return nil, fmt.Errorf("not dhcpv6 server->client ports (%d -> %d)", srcPort, dstPort)
	}
	msg := pkt[48:]
	if len(msg) < 4 {
		return nil, errors.New("dhcpv6 message too short")
	}
	xid := uint32(msg[1])<<16 | uint32(msg[2])<<8 | uint32(msg[3])
	lease := &Lease6PD{
		MsgType: msg[0],
		XID:     xid,
	}

	opts := msg[4:]
	for i := 0; i+4 <= len(opts); {
		code := binary.BigEndian.Uint16(opts[i : i+2])
		olen := int(binary.BigEndian.Uint16(opts[i+2 : i+4]))
		i += 4
		if i+olen > len(opts) {
			break
		}
		val := opts[i : i+olen]
		i += olen
		switch code {
		case 2: // Server ID
			lease.ServerDUID = append([]byte(nil), val...)
		case 25: // IA_PD
			if olen >= 12 {
				lease.IAID = binary.BigEndian.Uint32(val[0:4])
				sub := val[12:]
				for j := 0; j+4 <= len(sub); {
					sc := binary.BigEndian.Uint16(sub[j : j+2])
					sl := int(binary.BigEndian.Uint16(sub[j+2 : j+4]))
					j += 4
					if j+sl > len(sub) {
						break
					}
					sv := sub[j : j+sl]
					j += sl
					if sc == 26 && sl >= 25 {
						lease.PreferredLifetime = time.Duration(binary.BigEndian.Uint32(sv[0:4])) * time.Second
						lease.ValidLifetime = time.Duration(binary.BigEndian.Uint32(sv[4:8])) * time.Second
						plen := int(sv[8])
						var raw [16]byte
						copy(raw[:], sv[9:25])
						lease.Prefix = netip.PrefixFrom(netip.AddrFrom16(raw), plen)
					}
				}
			}
		}
	}
	return lease, nil
}

func udpChecksum6(src, dst, udp []byte) uint16 {
	var sum uint32
	for i := 0; i < 16; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(src[i : i+2]))
		sum += uint32(binary.BigEndian.Uint16(dst[i : i+2]))
	}
	sum += uint32(len(udp))
	sum += 17
	for i := 0; i+1 < len(udp); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(udp[i : i+2]))
	}
	if len(udp)%2 == 1 {
		sum += uint32(udp[len(udp)-1]) << 8
	}
	for sum > 0xFFFF {
		sum = (sum & 0xFFFF) + (sum >> 16)
	}
	cs := ^uint16(sum)
	if cs == 0 {
		return 0xFFFF
	}
	return cs
}
