package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	GREFlagKey uint16 = 0x2000
	GREFlagSeq uint16 = 0x1000

	EtherTypeIPv4       uint16 = 0x0800
	EtherTypeIPv6       uint16 = 0x86DD
	GREProtoTelekomCtrl uint16 = 0x0101
	GREProtoRFC8157Ctrl uint16 = 0xB7EA
)

// GREPacket represents a parsed GREv0 header and payload.
type GREPacket struct {
	Flags    uint16
	Proto    uint16
	HasKey   bool
	Key      uint32
	HasSeq   bool
	Seq      uint32
	Payload  []byte
}

// EncodeGRE serializes a GREv0 packet with Key and optional Sequence Number.
func EncodeGRE(proto uint16, key uint32, hasSeq bool, seq uint32, payload []byte) []byte {
	flags := GREFlagKey
	hdrLen := 8
	if hasSeq {
		flags |= GREFlagSeq
		hdrLen = 12
	}
	out := make([]byte, hdrLen+len(payload))
	binary.BigEndian.PutUint16(out[0:2], flags)
	binary.BigEndian.PutUint16(out[2:4], proto)
	binary.BigEndian.PutUint32(out[4:8], key)
	if hasSeq {
		binary.BigEndian.PutUint32(out[8:12], seq)
	}
	copy(out[hdrLen:], payload)
	return out
}

// DecodeGRE parses a GREv0 packet. Checksum and routing extensions are rejected.
func DecodeGRE(pkt []byte) (*GREPacket, error) {
	if len(pkt) < 4 {
		return nil, fmt.Errorf("gre packet too short: %d bytes", len(pkt))
	}
	flags := binary.BigEndian.Uint16(pkt[0:2])
	version := flags & 0x0007
	if version != 0 {
		return nil, fmt.Errorf("unsupported gre version: %d", version)
	}
	if flags&0xC000 != 0 { // Checksum or Routing bit
		return nil, fmt.Errorf("unsupported gre flags: 0x%04x", flags)
	}
	proto := binary.BigEndian.Uint16(pkt[2:4])
	offset := 4
	gp := &GREPacket{
		Flags: flags,
		Proto: proto,
	}
	if flags&GREFlagKey != 0 {
		if len(pkt) < offset+4 {
			return nil, errors.New("truncated gre key field")
		}
		gp.HasKey = true
		gp.Key = binary.BigEndian.Uint32(pkt[offset : offset+4])
		offset += 4
	}
	if flags&GREFlagSeq != 0 {
		if len(pkt) < offset+4 {
			return nil, errors.New("truncated gre sequence field")
		}
		gp.HasSeq = true
		gp.Seq = binary.BigEndian.Uint32(pkt[offset : offset+4])
		offset += 4
	}
	gp.Payload = pkt[offset:]
	return gp, nil
}
