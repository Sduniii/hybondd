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
	DHCPv4MsgDiscover uint8 = 1
	DHCPv4MsgOffer    uint8 = 2
	DHCPv4MsgRequest  uint8 = 3
	DHCPv4MsgAck      uint8 = 5
	DHCPv4MsgNak      uint8 = 6
)

var dhcpMagicCookie = [4]byte{0x63, 0x82, 0x53, 0x63}

// Lease4 represents an IPv4 lease obtained inside the GRE tunnel.
type Lease4 struct {
	MsgType   uint8
	XID       uint32
	IP        netip.Addr
	Mask      netip.Addr
	PrefixLen int
	Router    netip.Addr
	ServerID  netip.Addr
	LeaseTime time.Duration
}

// BuildDiscoverPacket builds a raw IPv4+UDP+BOOTP/DHCPv4 Discover packet (GRE proto 0x0800).
func BuildDiscoverPacket(xid uint32, mac net.HardwareAddr, hostname string) []byte {
	opts := []byte{
		53, 1, DHCPv4MsgDiscover,
		50, 4, 0, 0, 0, 0,
	}
	if hostname != "" {
		if len(hostname) > 64 {
			hostname = hostname[:64]
		}
		opts = append(opts, 12, uint8(len(hostname)))
		opts = append(opts, hostname...)
	}
	opts = append(opts,
		55, 4, 1, 3, 6, 51,
		61, 7, 1,
	)
	opts = append(opts, mac[:6]...)
	opts = append(opts, 255)
	return buildDHCPv4Packet(xid, mac, netip.Addr{}, opts)
}

// BuildRequestPacket builds a raw IPv4+UDP+BOOTP/DHCPv4 Request packet.
func BuildRequestPacket(xid uint32, mac net.HardwareAddr, offeredIP, serverID netip.Addr, hostname string) []byte {
	o4 := offeredIP.As4()
	s4 := serverID.As4()
	opts := []byte{
		53, 1, DHCPv4MsgRequest,
		50, 4, o4[0], o4[1], o4[2], o4[3],
		54, 4, s4[0], s4[1], s4[2], s4[3],
	}
	if hostname != "" {
		if len(hostname) > 64 {
			hostname = hostname[:64]
		}
		opts = append(opts, 12, uint8(len(hostname)))
		opts = append(opts, hostname...)
	}
	opts = append(opts,
		55, 4, 1, 3, 6, 51,
		61, 7, 1,
	)
	opts = append(opts, mac[:6]...)
	opts = append(opts, 255)
	return buildDHCPv4Packet(xid, mac, netip.Addr{}, opts)
}

func buildDHCPv4Packet(xid uint32, mac net.HardwareAddr, srcIP netip.Addr, opts []byte) []byte {
	bootpLen := 240 + len(opts)
	if bootpLen < 300 {
		bootpLen = 300
	}
	udpLen := 8 + bootpLen
	totalLen := 20 + udpLen
	pkt := make([]byte, totalLen)

	// IPv4 Header
	pkt[0] = 0x45
	binary.BigEndian.PutUint16(pkt[2:4], uint16(totalLen))
	pkt[8] = 64 // TTL
	pkt[9] = 17 // UDP
	if srcIP.IsValid() && srcIP.Is4() {
		s := srcIP.As4()
		copy(pkt[12:16], s[:])
	}
	copy(pkt[16:20], []byte{255, 255, 255, 255})
	binary.BigEndian.PutUint16(pkt[10:12], ipChecksum(pkt[0:20]))

	// UDP Header (68 -> 67)
	binary.BigEndian.PutUint16(pkt[20:22], 68)
	binary.BigEndian.PutUint16(pkt[22:24], 67)
	binary.BigEndian.PutUint16(pkt[24:26], uint16(udpLen))

	// BOOTP/DHCP
	bootp := pkt[28:]
	bootp[0] = 1 // Boot Request
	bootp[1] = 1 // Ethernet
	bootp[2] = 6 // MAC len
	binary.BigEndian.PutUint32(bootp[4:8], xid)
	copy(bootp[28:34], mac[:6])
	copy(bootp[236:240], dhcpMagicCookie[:])
	copy(bootp[240:], opts)

	binary.BigEndian.PutUint16(pkt[26:28], udpChecksum4(pkt[12:16], pkt[16:20], pkt[20:]))
	return pkt
}

// ParseDHCPv4Packet parses an inner IPv4+UDP+DHCPv4 reply packet.
func ParseDHCPv4Packet(pkt []byte) (*Lease4, error) {
	if len(pkt) < 28 {
		return nil, errors.New("ipv4 packet too short for udp")
	}
	if pkt[0]>>4 != 4 {
		return nil, errors.New("not an ipv4 packet")
	}
	ihl := int(pkt[0]&0x0F) * 4
	if ihl < 20 || len(pkt) < ihl+8 {
		return nil, errors.New("invalid ipv4 header length")
	}
	if pkt[9] != 17 {
		return nil, fmt.Errorf("expected UDP (17), got %d", pkt[9])
	}
	srcPort := binary.BigEndian.Uint16(pkt[ihl : ihl+2])
	dstPort := binary.BigEndian.Uint16(pkt[ihl+2 : ihl+4])
	if srcPort != 67 || dstPort != 68 {
		return nil, fmt.Errorf("not dhcpv4 reply ports (%d -> %d)", srcPort, dstPort)
	}
	bootp := pkt[ihl+8:]
	if len(bootp) < 240 || bootp[0] != 2 {
		return nil, errors.New("not a dhcpv4 boot reply")
	}
	if [4]byte(bootp[236:240]) != dhcpMagicCookie {
		return nil, errors.New("missing dhcp magic cookie")
	}

	lease := &Lease4{
		XID:       binary.BigEndian.Uint32(bootp[4:8]),
		IP:        netip.AddrFrom4([4]byte(bootp[16:20])),
		LeaseTime: 24 * time.Hour,
	}

	opts := bootp[240:]
	for i := 0; i < len(opts); {
		code := opts[i]
		i++
		if code == 0 {
			continue
		}
		if code == 255 {
			break
		}
		if i >= len(opts) {
			break
		}
		olen := int(opts[i])
		i++
		if i+olen > len(opts) {
			break
		}
		val := opts[i : i+olen]
		i += olen
		switch code {
		case 53:
			if olen >= 1 {
				lease.MsgType = val[0]
			}
		case 1:
			if olen == 4 {
				lease.Mask = netip.AddrFrom4([4]byte(val))
				ones, _ := net.IPMask(val).Size()
				lease.PrefixLen = ones
			}
		case 3:
			if olen >= 4 {
				lease.Router = netip.AddrFrom4([4]byte(val[:4]))
			}
		case 51:
			if olen == 4 {
				lease.LeaseTime = time.Duration(binary.BigEndian.Uint32(val)) * time.Second
			}
		case 54:
			if olen == 4 {
				lease.ServerID = netip.AddrFrom4([4]byte(val))
			}
		}
	}
	if lease.MsgType == 0 {
		return nil, errors.New("missing dhcpv4 message type option 53")
	}
	return lease, nil
}

func ipChecksum(hdr []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(hdr); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(hdr[i : i+2]))
	}
	for sum > 0xFFFF {
		sum = (sum & 0xFFFF) + (sum >> 16)
	}
	return ^uint16(sum)
}

func udpChecksum4(src, dst, udp []byte) uint16 {
	var sum uint32
	for i := 0; i < 4; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(src[i : i+2]))
		sum += uint32(binary.BigEndian.Uint16(dst[i : i+2]))
	}
	sum += 17
	sum += uint32(len(udp))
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
