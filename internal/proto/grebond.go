package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"
)

// Message types defined by RFC 8157 / Wireshark packet-grebonding.c (0x0101).
const (
	MsgSetupRequest  uint8 = 1
	MsgSetupAccept   uint8 = 2
	MsgSetupDeny     uint8 = 3
	MsgHello         uint8 = 4
	MsgTearDown      uint8 = 5
	MsgNotify        uint8 = 6
	MsgLinkDetection uint8 = 10
)

// Tunnel types (lower nibble of the control header byte).
const (
	TunnelTypeLTE    uint8 = 0 // LTE-GRE tunnel (Telekom specific)
	TunnelTypeRFCDSL uint8 = 1 // RFC 8157 first tunnel (DSL)
	TunnelTypeRFCLTE uint8 = 2 // RFC 8157 second tunnel (LTE)
	TunnelTypeDSL    uint8 = 8 // DSL tunnel (Telekom specific)
)

// TLV Attribute types.
const (
	AttrHIPv4               uint8 = 1
	AttrHIPv6               uint8 = 2
	AttrCIN                 uint8 = 3
	AttrSessionID           uint8 = 4
	AttrTime                uint8 = 5
	AttrBypassRate          uint8 = 6
	AttrDownstreamRate      uint8 = 7
	AttrFilterList          uint8 = 8
	AttrRTTThreshold        uint8 = 9
	AttrBypassInterval      uint8 = 10
	AttrOnlyFirstTunnel     uint8 = 11
	AttrOverflowSecond      uint8 = 12
	AttrIPv6PrefixHAAP      uint8 = 13
	AttrActiveHelloInterval uint8 = 14
	AttrHelloRetries        uint8 = 15
	AttrIdleTimeout         uint8 = 16
	AttrError               uint8 = 17
	AttrDSLFail             uint8 = 18
	AttrLTEFail             uint8 = 19
	AttrBondingKey          uint8 = 20
	AttrIPv6PrefixHost      uint8 = 21
	AttrConfiguredUp        uint8 = 22
	AttrConfiguredDown      uint8 = 23
	AttrRTTViolation        uint8 = 24
	AttrRTTCompliance       uint8 = 25
	AttrDiagnosticStartBond uint8 = 26
	AttrDiagnosticStartDSL  uint8 = 27
	AttrDiagnosticEnd       uint8 = 29
	AttrFilterListACK       uint8 = 30
	AttrIdleHelloInterval   uint8 = 31
	AttrNoTrafficInterval   uint8 = 32
	AttrActiveHelloState    uint8 = 33
	AttrIdleHelloState      uint8 = 34
	AttrTunnelVerification  uint8 = 35
	AttrDSLProto            uint8 = 53
	AttrBRASName            uint8 = 54
	AttrMaxReorderTime      uint8 = 56
	AttrUpstreamBurstTime   uint8 = 57
	AttrDSLSyncUp           uint8 = 59
	AttrUnknown65           uint8 = 65
	AttrFIN                 uint8 = 255
)

// FilterItemType values inside AttrFilterList (Type 8).
const (
	FilterTypeFQDN          uint16 = 1
	FilterTypeDSCP          uint16 = 2
	FilterTypeDstPort       uint16 = 3
	FilterTypeDstIP         uint16 = 4
	FilterTypeDstIPPort     uint16 = 5
	FilterTypeSrcPort       uint16 = 6
	FilterTypeSrcIP         uint16 = 7
	FilterTypeSrcIPPort     uint16 = 8
	FilterTypeSrcMAC        uint16 = 9
	FilterTypeProtocol      uint16 = 10
	FilterTypeSrcIPRange    uint16 = 11
	FilterTypeDstIPRange    uint16 = 12
	FilterTypeSrcIPRngPort  uint16 = 13
	FilterTypeDstIPRngPort  uint16 = 14
	FilterTypeCombination   uint16 = 15
)

// ControlAttribute is a single raw TLV inside a GRE bonding control message.
type ControlAttribute struct {
	Type  uint8
	Value []byte
}

// ControlMessage represents a decoded or outgoing GRE bonding control message.
type ControlMessage struct {
	MsgType    uint8
	TunnelType uint8
	Attrs      []ControlAttribute
}

// FilterItem represents one bypass/routing rule in AttrFilterList.
type FilterItem struct {
	Type        uint16
	Enabled     uint16
	Description string
	Value       string
}

// FilterList represents a parsed AttrFilterList (Type 8) payload.
type FilterList struct {
	Commit    uint32
	PacketID  uint16
	PacketSum uint16
	Items     []FilterItem
}

// SetupAcceptParams holds typed fields extracted from Tunnel setup accept.
type SetupAcceptParams struct {
	HAAPIPv6            netip.Addr
	HasHAAPIPv6         bool
	HAAPIPv4            netip.Addr
	HasHAAPIPv4         bool
	SessionID           uint32
	HasSessionID        bool
	BondingKey          uint32
	HasBondingKey       bool
	ActiveHelloInterval uint32
	HelloRetries        uint32
	IdleTimeout         uint32
	BypassInterval      uint32
	RTTThreshold        uint32
	RTTViolation        uint32
	RTTCompliance       uint32
	IdleHelloInterval   uint32
	NoTrafficInterval   uint32
	ConfiguredUp        uint32
	ConfiguredDown      uint32
	MaxReorderTimeMs    uint32
	UpstreamBurstTimeMs uint32
}

// MsgTypeName returns a human-readable message type name.
func MsgTypeName(t uint8) string {
	switch t {
	case MsgSetupRequest:
		return "Tunnel setup request"
	case MsgSetupAccept:
		return "Tunnel setup accept"
	case MsgSetupDeny:
		return "Tunnel setup deny"
	case MsgHello:
		return "Hello"
	case MsgTearDown:
		return "Tunnel tear down"
	case MsgNotify:
		return "Notify"
	case MsgLinkDetection:
		return "Link Detection"
	default:
		return fmt.Sprintf("Unknown(%d)", t)
	}
}

// ErrorCodeName returns the Telekom / RFC 8157 error description.
func ErrorCodeName(code uint32) string {
	switch code {
	case 1:
		return "HAAP not reachable over LTE"
	case 2:
		return "HAAP not reachable via DSL"
	case 3:
		return "LTE tunnel failed"
	case 4:
		return "DSL tunnel failed"
	case 5:
		return "DSL UID not allowed"
	case 6:
		return "UID not allowed"
	case 7:
		return "LTE and DSL User IDs do not match"
	case 8:
		return "Session with the same User ID already exists"
	case 9:
		return "Denied: CIN not permitted"
	case 10:
		return "Terminated for maintenance"
	case 11:
		return "HAAP Backend failure on LTE tunnel establishment"
	case 12:
		return "HAAP Backend failure on DSL tunnel establishment"
	case 401:
		return "DSL GRE tunnel to the HAAP failed (Telekom specific)"
	case 402:
		return "LTE GRE tunnel to the HAAP failed (Telekom specific)"
	case 403:
		return "Mismatch of LTE and DSL User IDs (Telekom specific)"
	case 404:
		return "Session with the same User ID already exists (Telekom specific)"
	case 405:
		return "Client uses a not permitted CIN (Telekom specific)"
	case 406:
		return "Communication error during the DSL Tunnel setup (Telekom specific)"
	case 407:
		return "Communication error during the LTE Tunnel setup (Telekom specific)"
	case 501:
		return "Terminated for maintenance (Telekom specific)"
	case 502:
		return "LTE terminated to update parameters (Telekom specific)"
	case 503:
		return "DSL terminated to update parameters (Telekom specific)"
	default:
		return fmt.Sprintf("Unknown error (%d)", code)
	}
}

// Encode serializes the control message and appends AttrFIN if absent.
func (m *ControlMessage) Encode() []byte {
	size := 1
	hasFIN := false
	for _, a := range m.Attrs {
		if a.Type == AttrFIN {
			hasFIN = true
		}
		size += 3 + len(a.Value)
	}
	if !hasFIN {
		size += 3
	}
	buf := make([]byte, 0, size)
	buf = append(buf, (m.MsgType<<4)|(m.TunnelType&0x0F))
	for _, a := range m.Attrs {
		buf = append(buf, a.Type)
		buf = binary.BigEndian.AppendUint16(buf, uint16(len(a.Value)))
		buf = append(buf, a.Value...)
	}
	if !hasFIN {
		buf = append(buf, AttrFIN, 0x00, 0x00)
	}
	return buf
}

// DecodeControl parses a GRE bonding control payload (GRE proto 0x0101 / 0xB7EA).
func DecodeControl(payload []byte) (*ControlMessage, error) {
	if len(payload) < 1 {
		return nil, errors.New("empty control message")
	}
	msg := &ControlMessage{
		MsgType:    payload[0] >> 4,
		TunnelType: payload[0] & 0x0F,
	}
	idx := 1
	for idx < len(payload) {
		if idx+3 > len(payload) {
			return nil, fmt.Errorf("truncated tlv header at offset %d", idx)
		}
		t := payload[idx]
		l := int(binary.BigEndian.Uint16(payload[idx+1 : idx+3]))
		idx += 3
		if idx+l > len(payload) {
			return nil, fmt.Errorf("truncated tlv value for attr %d (need %d, have %d)", t, l, len(payload)-idx)
		}
		val := make([]byte, l)
		copy(val, payload[idx:idx+l])
		msg.Attrs = append(msg.Attrs, ControlAttribute{Type: t, Value: val})
		idx += l
		if t == AttrFIN {
			break
		}
	}
	return msg, nil
}

// FindAttr returns the first attribute matching t.
func (m *ControlMessage) FindAttr(t uint8) ([]byte, bool) {
	for _, a := range m.Attrs {
		if a.Type == t {
			return a.Value, true
		}
	}
	return nil, false
}

// Uint32Attr returns a 4-byte big-endian uint32 attribute value.
func (m *ControlMessage) Uint32Attr(t uint8) (uint32, bool) {
	v, ok := m.FindAttr(t)
	if !ok || len(v) != 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(v), true
}

// PrefixAttr decodes a 17-byte IPv6 prefix TLV (16-byte address + 1-byte prefix length).
func (m *ControlMessage) PrefixAttr(t uint8) (netip.Prefix, bool) {
	v, ok := m.FindAttr(t)
	if !ok || len(v) != 17 {
		return netip.Prefix{}, false
	}
	var raw [16]byte
	copy(raw[:], v[:16])
	addr := netip.AddrFrom16(raw)
	return netip.PrefixFrom(addr, int(v[16])), true
}

// ParseSetupAccept extracts typed parameters from a Tunnel setup accept message.
func (m *ControlMessage) ParseSetupAccept() SetupAcceptParams {
	p := SetupAcceptParams{
		ActiveHelloInterval: 10,
		HelloRetries:        10,
		IdleTimeout:         86400,
	}
	if v, ok := m.FindAttr(AttrHIPv6); ok && len(v) == 16 {
		var raw [16]byte
		copy(raw[:], v)
		p.HAAPIPv6 = netip.AddrFrom16(raw)
		p.HasHAAPIPv6 = true
	}
	if v, ok := m.FindAttr(AttrHIPv4); ok && len(v) == 4 {
		var raw [4]byte
		copy(raw[:], v)
		p.HAAPIPv4 = netip.AddrFrom4(raw)
		p.HasHAAPIPv4 = true
	}
	if v, ok := m.Uint32Attr(AttrSessionID); ok {
		p.SessionID = v
		p.HasSessionID = true
	}
	if v, ok := m.Uint32Attr(AttrBondingKey); ok {
		p.BondingKey = v
		p.HasBondingKey = true
	}
	if v, ok := m.Uint32Attr(AttrActiveHelloInterval); ok && v > 0 {
		p.ActiveHelloInterval = v
	}
	if v, ok := m.Uint32Attr(AttrHelloRetries); ok && v > 0 {
		p.HelloRetries = v
	}
	if v, ok := m.Uint32Attr(AttrIdleTimeout); ok {
		p.IdleTimeout = v
	}
	if v, ok := m.Uint32Attr(AttrBypassInterval); ok {
		p.BypassInterval = v
	}
	if v, ok := m.Uint32Attr(AttrRTTThreshold); ok {
		p.RTTThreshold = v
	}
	if v, ok := m.Uint32Attr(AttrRTTViolation); ok {
		p.RTTViolation = v
	}
	if v, ok := m.Uint32Attr(AttrRTTCompliance); ok {
		p.RTTCompliance = v
	}
	if v, ok := m.Uint32Attr(AttrIdleHelloInterval); ok {
		p.IdleHelloInterval = v
	}
	if v, ok := m.Uint32Attr(AttrNoTrafficInterval); ok {
		p.NoTrafficInterval = v
	}
	if v, ok := m.Uint32Attr(AttrConfiguredUp); ok {
		p.ConfiguredUp = v
	}
	if v, ok := m.Uint32Attr(AttrConfiguredDown); ok {
		p.ConfiguredDown = v
	}
	if v, ok := m.Uint32Attr(AttrMaxReorderTime); ok {
		p.MaxReorderTimeMs = v
	}
	if v, ok := m.Uint32Attr(AttrUpstreamBurstTime); ok {
		p.UpstreamBurstTimeMs = v
	}
	return p
}

// ParseFilterList decodes an AttrFilterList (Type 8) TLV payload.
func ParseFilterList(val []byte) (*FilterList, error) {
	if len(val) < 8 {
		return nil, fmt.Errorf("filter list too short: %d bytes", len(val))
	}
	fl := &FilterList{
		Commit:    binary.BigEndian.Uint32(val[0:4]),
		PacketID:  binary.BigEndian.Uint16(val[4:6]),
		PacketSum: binary.BigEndian.Uint16(val[6:8]),
	}
	idx := 8
	for idx < len(val) {
		if idx+4 > len(val) {
			return nil, fmt.Errorf("truncated filter item header at offset %d", idx)
		}
		itemType := binary.BigEndian.Uint16(val[idx : idx+2])
		itemLen := int(binary.BigEndian.Uint16(val[idx+2 : idx+4]))
		idx += 4
		if itemLen < 4 || idx+itemLen > len(val) {
			return nil, fmt.Errorf("invalid filter item length %d at offset %d", itemLen, idx)
		}
		body := val[idx : idx+itemLen]
		idx += itemLen
		enabled := binary.BigEndian.Uint16(body[0:2])
		descLen := int(binary.BigEndian.Uint16(body[2:4]))
		if 4+descLen > len(body) {
			return nil, fmt.Errorf("invalid filter desc length %d (body %d)", descLen, len(body))
		}
		desc := string(body[4 : 4+descLen])
		value := string(body[4+descLen:])
		fl.Items = append(fl.Items, FilterItem{
			Type:        itemType,
			Enabled:     enabled,
			Description: desc,
			Value:       value,
		})
	}
	return fl, nil
}

// Uint32AttrVal encodes a uint32 as 4 big-endian bytes.
func Uint32AttrVal(v uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return b[:]
}

// PrefixAttrVal encodes an IPv6 prefix as 16 address bytes + 1 prefix length byte.
func PrefixAttrVal(p netip.Prefix) []byte {
	var b [17]byte
	a16 := p.Addr().As16()
	copy(b[:16], a16[:])
	b[16] = uint8(p.Bits())
	return b[:]
}

// TimeAttrVal encodes timestamp as 4-byte seconds + 4-byte microseconds.
func TimeAttrVal(t time.Time) []byte {
	var b [8]byte
	sec := uint32(t.Unix())
	usec := uint32(t.Nanosecond() / 1000)
	binary.BigEndian.PutUint32(b[0:4], sec)
	binary.BigEndian.PutUint32(b[4:8], usec)
	return b[:]
}

// BuildLTESetupRequest builds the initial 5G/LTE Tunnel setup request (TunnelType=0).
func BuildLTESetupRequest(cin string) *ControlMessage {
	return &ControlMessage{
		MsgType:    MsgSetupRequest,
		TunnelType: TunnelTypeLTE,
		Attrs: []ControlAttribute{
			{Type: AttrCIN, Value: []byte(cin)},
			{Type: AttrFIN},
		},
	}
}

// DSLSetupParams configures a Telekom 1TR117 / RFC 8157 DSL Tunnel setup request.
type DSLSetupParams struct {
	TunnelType uint8
	SessionID  uint32
	CIN        string
	DownKbps   uint32
	UpKbps     uint32
	DSLProto   uint32
	BRASName   string
}

// BuildDSLSetupRequest builds the DSL Tunnel setup request referencing SessionID.
func BuildDSLSetupRequest(p DSLSetupParams) *ControlMessage {
	var attrs []ControlAttribute
	if p.SessionID > 0 {
		attrs = append(attrs, ControlAttribute{Type: AttrSessionID, Value: Uint32AttrVal(p.SessionID)})
	}
	if p.CIN != "" {
		attrs = append(attrs, ControlAttribute{Type: AttrCIN, Value: []byte(p.CIN)})
	}
	if p.DownKbps > 0 {
		attrs = append(attrs, ControlAttribute{Type: AttrDownstreamRate, Value: Uint32AttrVal(p.DownKbps)})
	}
	if p.UpKbps > 0 {
		attrs = append(attrs, ControlAttribute{Type: AttrDSLSyncUp, Value: Uint32AttrVal(p.UpKbps)})
	}
	if p.DSLProto > 0 {
		attrs = append(attrs, ControlAttribute{Type: AttrDSLProto, Value: Uint32AttrVal(p.DSLProto)})
	}
	if p.BRASName != "" {
		bras := make([]byte, 32)
		copy(bras, p.BRASName)
		attrs = append(attrs, ControlAttribute{Type: AttrBRASName, Value: bras})
	}
	attrs = append(attrs, ControlAttribute{Type: AttrFIN})
	return &ControlMessage{
		MsgType:    MsgSetupRequest,
		TunnelType: p.TunnelType,
		Attrs:      attrs,
	}
}

// BuildHello builds a GRE bonding Hello keepalive message.
func BuildHello(tunnelType uint8, now time.Time, haapPrefix netip.Prefix) *ControlMessage {
	attrs := []ControlAttribute{
		{Type: AttrTime, Value: TimeAttrVal(now)},
	}
	if haapPrefix.IsValid() && haapPrefix.Addr().Is6() {
		attrs = append(attrs, ControlAttribute{
			Type:  AttrIPv6PrefixHAAP,
			Value: PrefixAttrVal(haapPrefix),
		})
	}
	attrs = append(attrs, ControlAttribute{Type: AttrFIN})
	return &ControlMessage{
		MsgType:    MsgHello,
		TunnelType: tunnelType,
		Attrs:      attrs,
	}
}

// BuildNotifyPrefix builds a Notify (6) reporting the assigned host IPv6 prefix (Attr 21).
func BuildNotifyPrefix(tunnelType uint8, prefix netip.Prefix) *ControlMessage {
	return &ControlMessage{
		MsgType:    MsgNotify,
		TunnelType: tunnelType,
		Attrs: []ControlAttribute{
			{Type: AttrIPv6PrefixHost, Value: PrefixAttrVal(prefix)},
			{Type: AttrFIN},
		},
	}
}

// BuildFilterListAck builds a Notify (6) acknowledging a Filter List Commit (Attr 30).
func BuildFilterListAck(tunnelType uint8, commit uint32, ackCode uint8) *ControlMessage {
	val := make([]byte, 5)
	binary.BigEndian.PutUint32(val[0:4], commit)
	val[4] = ackCode
	return &ControlMessage{
		MsgType:    MsgNotify,
		TunnelType: tunnelType,
		Attrs: []ControlAttribute{
			{Type: AttrFilterListACK, Value: val},
			{Type: AttrFIN},
		},
	}
}

// BuildTearDown builds a Tunnel tear down (5) control message.
func BuildTearDown(tunnelType uint8, errCode uint32) *ControlMessage {
	return &ControlMessage{
		MsgType:    MsgTearDown,
		TunnelType: tunnelType,
		Attrs: []ControlAttribute{
			{Type: AttrError, Value: Uint32AttrVal(errCode)},
			{Type: AttrFIN},
		},
	}
}
