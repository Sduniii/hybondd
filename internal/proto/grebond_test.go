package proto

import (
	"bytes"
	"encoding/hex"
	"net/netip"
	"testing"
	"time"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex decode failed: %v", err)
	}
	return b
}

// Frame 684 from haap-5g.pcap (only contains generic model/firmware CIN, no subscriber PII).
func TestGREAndSetupRequestFrame684(t *testing.T) {
	rawGRE := mustHex(t,
		"2000010100000000"+
			"100300285370656564706f72745f536d6172745f34525f5479705f425f3031303135335f355f305f3030315f"+
			"ff0000",
	)

	gp, err := DecodeGRE(rawGRE)
	if err != nil {
		t.Fatalf("DecodeGRE failed: %v", err)
	}
	if gp.Proto != GREProtoTelekomCtrl || !gp.HasKey || gp.Key != 0 || gp.HasSeq {
		t.Fatalf("unexpected GRE header: %+v", gp)
	}

	ctrl, err := DecodeControl(gp.Payload)
	if err != nil {
		t.Fatalf("DecodeControl failed: %v", err)
	}
	if ctrl.MsgType != MsgSetupRequest || ctrl.TunnelType != TunnelTypeLTE {
		t.Fatalf("unexpected msg/tunnel type: %d/%d", ctrl.MsgType, ctrl.TunnelType)
	}
	cinBytes, ok := ctrl.FindAttr(AttrCIN)
	if !ok || string(cinBytes) != "Speedport_Smart_4R_Typ_B_010153_5_0_001_" {
		t.Fatalf("unexpected CIN: %q (ok=%v)", string(cinBytes), ok)
	}

	reencoded := EncodeGRE(GREProtoTelekomCtrl, 0, false, 0, BuildLTESetupRequest("Speedport_Smart_4R_Typ_B_010153_5_0_001_").Encode())
	if !bytes.Equal(reencoded, rawGRE) {
		t.Fatalf("round-trip mismatch:\ngot:  %x\nwant: %x", reencoded, rawGRE)
	}
}

// Frame 685 from haap-5g.pcap (public HAAP bootstrap response).
func TestSetupAcceptFrame685(t *testing.T) {
	rawGRE := mustHex(t,
		"20000101eabcc1cf2002"+
			"001020030006220001000000000000000002"+
			"040004000072d1"+
			"09000400000000"+
			"0a00040000000a"+
			"0e00040000000a"+
			"0f00040000000a"+
			"10000400015180"+
			"140004eabcc1cf"+
			"18000400000003"+
			"19000400000003"+
			"1f0004000003e8"+
			"200004000000b4"+
			"41000400000000"+
			"ff0000",
	)

	gp, err := DecodeGRE(rawGRE)
	if err != nil {
		t.Fatalf("DecodeGRE failed: %v", err)
	}
	if gp.Key != 0xeabcc1cf {
		t.Fatalf("unexpected key: 0x%x", gp.Key)
	}

	ctrl, err := DecodeControl(gp.Payload)
	if err != nil {
		t.Fatalf("DecodeControl failed: %v", err)
	}
	if ctrl.MsgType != MsgSetupAccept {
		t.Fatalf("expected MsgSetupAccept, got %d", ctrl.MsgType)
	}
	p := ctrl.ParseSetupAccept()
	if !p.HasHAAPIPv6 || p.HAAPIPv6 != netip.MustParseAddr("2003:6:2200:100::2") {
		t.Fatalf("unexpected H-IPv6: %v", p.HAAPIPv6)
	}
	if !p.HasSessionID || p.SessionID != 29393 {
		t.Fatalf("unexpected SessionID: %d", p.SessionID)
	}
	if !p.HasBondingKey || p.BondingKey != 0xeabcc1cf {
		t.Fatalf("unexpected BondingKey: 0x%x", p.BondingKey)
	}
	if p.ActiveHelloInterval != 10 || p.HelloRetries != 10 || p.IdleTimeout != 86400 {
		t.Fatalf("unexpected timers: %+v", p)
	}
	if p.IdleHelloInterval != 1000 || p.NoTrafficInterval != 180 {
		t.Fatalf("unexpected idle/no-traffic timers: %+v", p)
	}
	if !bytes.Equal(EncodeGRE(GREProtoTelekomCtrl, gp.Key, false, 0, ctrl.Encode()), rawGRE) {
		t.Fatal("SetupAccept re-encode mismatch")
	}
}

// Frame 710 from haap-5g.pcap (Telekom bypass filter list, no subscriber PII).
func TestFilterListFrame710(t *testing.T) {
	rawGRE := mustHex(t,
		"20000101eabcc1cf6008"+
			"018d65fd8e1f00010001"+
			"0002000f00010009564f4943455f5254503436"+
			"0002000f00010009564f4943455f5349503438"+
			"0001002400010010564f49505f5354554e5f5345525645527374756e2e742d6f6e6c696e652e6465"+
			"000500200001000741414b2d4d324d34362e32392e3130302e34302f33323a3434333030"+
			"0004002400010011424e475f57616c6c65645f47617264656e34362e32392e3130302e34332f3332"+
			"000400260001001354562e53455256494345535f43454e5452414c36322e3135352e3234382e302f3233"+
			"000400200001000d54562e554354565f4d4544494138372e3134312e3232302e302f3234"+
			"0004001f0001000c54562e4643435f4d4544494138372e3134312e3231362e302f3233"+
			"0004001e0001000b54562e49522d4d4544494136322e3135352e3235302e302f3233"+
			"000400220001000f54562e53455256494345535f4e657738302e3135372e3234302e302f3231"+
			"0004002e0001001b54562e4643432d4d656469612f6661696c6f7665722f564c414e3838372e3134312e3231382e302f3233"+
			"ff0000",
	)

	gp, err := DecodeGRE(rawGRE)
	if err != nil {
		t.Fatalf("DecodeGRE failed: %v", err)
	}
	ctrl, err := DecodeControl(gp.Payload)
	if err != nil {
		t.Fatalf("DecodeControl failed: %v", err)
	}
	rawFL, ok := ctrl.FindAttr(AttrFilterList)
	if !ok {
		t.Fatal("missing AttrFilterList")
	}
	fl, err := ParseFilterList(rawFL)
	if err != nil {
		t.Fatalf("ParseFilterList failed: %v", err)
	}
	if fl.Commit != 1711115807 || fl.PacketID != 1 || fl.PacketSum != 1 {
		t.Fatalf("unexpected filter list header: %+v", fl)
	}
	if len(fl.Items) != 11 {
		t.Fatalf("expected 11 items, got %d", len(fl.Items))
	}
	if fl.Items[0].Description != "VOICE_RTP" || fl.Items[0].Value != "46" || fl.Items[0].Type != FilterTypeDSCP {
		t.Fatalf("unexpected item 0: %+v", fl.Items[0])
	}
	if fl.Items[2].Description != "VOIP_STUN_SERVER" || fl.Items[2].Value != "stun.t-online.de" {
		t.Fatalf("unexpected item 2: %+v", fl.Items[2])
	}
	if fl.Items[10].Description != "TV.FCC-Media/failover/VLAN8" || fl.Items[10].Value != "87.141.218.0/23" {
		t.Fatalf("unexpected item 10: %+v", fl.Items[10])
	}
}

// Frame 714 from haap-5g.pcap (Filter list ACK).
func TestFilterListAckFrame714(t *testing.T) {
	rawGRE := mustHex(t, "20000101eabcc1cf601e000565fd8e1f00ff0000")
	gp, err := DecodeGRE(rawGRE)
	if err != nil {
		t.Fatalf("DecodeGRE failed: %v", err)
	}
	ctrl, err := DecodeControl(gp.Payload)
	if err != nil {
		t.Fatalf("DecodeControl failed: %v", err)
	}
	if ctrl.MsgType != MsgNotify {
		t.Fatalf("expected Notify, got %d", ctrl.MsgType)
	}
	rebuilt := EncodeGRE(GREProtoTelekomCtrl, 0xeabcc1cf, false, 0, BuildFilterListAck(TunnelTypeLTE, 1711115807, 0).Encode())
	if !bytes.Equal(rebuilt, rawGRE) {
		t.Fatalf("FilterListACK mismatch:\ngot:  %x\nwant: %x", rebuilt, rawGRE)
	}
}

// Frame 1541 from haap-5g.pcap (Tunnel setup deny, Error 404).
func TestSetupDenyFrame1541(t *testing.T) {
	rawGRE := mustHex(t, "20000101000000003011000400000194ff0000")
	gp, err := DecodeGRE(rawGRE)
	if err != nil {
		t.Fatalf("DecodeGRE failed: %v", err)
	}
	ctrl, err := DecodeControl(gp.Payload)
	if err != nil {
		t.Fatalf("DecodeControl failed: %v", err)
	}
	if ctrl.MsgType != MsgSetupDeny {
		t.Fatalf("expected MsgSetupDeny, got %d", ctrl.MsgType)
	}
	code, ok := ctrl.Uint32Attr(AttrError)
	if !ok || code != 404 {
		t.Fatalf("expected error 404, got %d (ok=%v)", code, ok)
	}
}

func TestPrefixNotifyAndHelloSyntheticRFC3849(t *testing.T) {
	// Synthetic RFC 3849 documentation prefix only.
	pfx := netip.MustParsePrefix("2001:db8:1234:5600::/56")
	notify := BuildNotifyPrefix(TunnelTypeLTE, pfx)
	decNotify, err := DecodeControl(notify.Encode())
	if err != nil {
		t.Fatalf("DecodeControl notify failed: %v", err)
	}
	gotPfx, ok := decNotify.PrefixAttr(AttrIPv6PrefixHost)
	if !ok || gotPfx != pfx {
		t.Fatalf("prefix mismatch: got %v, want %v", gotPfx, pfx)
	}

	ts := time.Unix(1798622974, 525000).UTC()
	hello := BuildHello(TunnelTypeLTE, ts, pfx)
	decHello, err := DecodeControl(hello.Encode())
	if err != nil {
		t.Fatalf("DecodeControl hello failed: %v", err)
	}
	gotHAAP, ok := decHello.PrefixAttr(AttrIPv6PrefixHAAP)
	if !ok || gotHAAP != pfx {
		t.Fatalf("hello prefix mismatch: got %v, want %v", gotHAAP, pfx)
	}
	timeVal, ok := decHello.FindAttr(AttrTime)
	if !ok || len(timeVal) != 8 {
		t.Fatalf("missing/invalid Time attr: len=%d", len(timeVal))
	}
}

func TestBuildDSLSetupRequestTelekomSpec(t *testing.T) {
	msg := BuildDSLSetupRequest(DSLSetupParams{
		TunnelType: TunnelTypeDSL,
		SessionID:  29393,
		CIN:        "Speedport_Smart_4R_Typ_B_010153_5_0_001_",
		DownKbps:   100000,
		UpKbps:     40000,
		DSLProto:   4,
		BRASName:   "BERJ01",
	})

	dec, err := DecodeControl(msg.Encode())
	if err != nil {
		t.Fatalf("DecodeControl DSL setup failed: %v", err)
	}
	if dec.MsgType != MsgSetupRequest || dec.TunnelType != TunnelTypeDSL {
		t.Fatalf("unexpected msg/tunnel type: %d/%d", dec.MsgType, dec.TunnelType)
	}

	checks := []struct {
		attr    uint8
		wantLen int
		wantU32 uint32
		hasU32  bool
	}{
		{AttrSessionID, 4, 29393, true},
		{AttrCIN, 40, 0, false},
		{AttrDownstreamRate, 4, 100000, true},
		{AttrDSLSyncUp, 4, 40000, true},
		{AttrDSLProto, 4, 4, true},
		{AttrBRASName, 32, 0, false},
	}
	for _, c := range checks {
		v, ok := dec.FindAttr(c.attr)
		if !ok {
			t.Fatalf("missing attr %d", c.attr)
		}
		if len(v) != c.wantLen {
			t.Fatalf("attr %d length = %d, want %d", c.attr, len(v), c.wantLen)
		}
		if c.hasU32 {
			u, ok := dec.Uint32Attr(c.attr)
			if !ok || u != c.wantU32 {
				t.Fatalf("attr %d uint32 = %d (ok=%v), want %d", c.attr, u, ok, c.wantU32)
			}
		}
	}
	bras, _ := dec.FindAttr(AttrBRASName)
	if !bytes.HasPrefix(bras, []byte("BERJ01\x00")) {
		t.Fatalf("unexpected BRASName value: %x", bras)
	}
}

func TestBuildTearDownIncludesAttrError(t *testing.T) {
	msg := BuildTearDown(TunnelTypeDSL, 0)
	dec, err := DecodeControl(msg.Encode())
	if err != nil {
		t.Fatalf("DecodeControl TearDown failed: %v", err)
	}
	if dec.MsgType != MsgTearDown || dec.TunnelType != TunnelTypeDSL {
		t.Fatalf("unexpected type/tunnel: %d/%d", dec.MsgType, dec.TunnelType)
	}
	code, ok := dec.Uint32Attr(AttrError)
	if !ok || code != 0 {
		t.Fatalf("expected mandatory AttrError=0, got %d (ok=%v)", code, ok)
	}
}
