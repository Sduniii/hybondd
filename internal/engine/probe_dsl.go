package engine

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"telekom-hybrid/hybondd/internal/netdev"
	"telekom-hybrid/hybondd/internal/proto"
)

type dslProbeVariant struct {
	name string
	dst  netip.Addr
	key  uint32
	msg  *proto.ControlMessage
}

// ProbeDSL establishes a temporary 5G HAAP session, probes Telekom 1TR117 / RFC 8157
// DSL Tunnel setup request variants on dsl.interface, and tears down cleanly.
func (e *Engine) ProbeDSL(ctx context.Context) error {
	if err := netdev.EnsureSLAACNoRADR(e.cfg.LTE.Interface); err != nil {
		e.log.Printf("probe warning: configure no_radr SLAAC on %s: %v", e.cfg.LTE.Interface, err)
	}

	gw, lteRouterMAC, err := netdev.DiscoverIPv6Router(ctx, e.cfg.LTE.Interface)
	if err != nil {
		return fmt.Errorf("discover 5G IPv6 router on %s: %w", e.cfg.LTE.Interface, err)
	}
	lteNH := gw
	if e.cfg.LTE.GatewayIPv6 != "" {
		lteNH = netip.MustParseAddr(e.cfg.LTE.GatewayIPv6)
	}
	e.log.Printf("probe: discovered 5G router (mac=%s) on %s", lteRouterMAC, e.cfg.LTE.Interface)

	lteLocal, err := e.waitForGlobalIPv6(ctx, e.cfg.LTE.Interface)
	if err != nil {
		return err
	}
	bootstrapIP, err := e.resolveBootstrapIP(ctx)
	if err != nil {
		return err
	}

	var lteSock *netdev.RawGRESocket
	for attempt := 0; attempt < 6; attempt++ {
		lteSock, err = netdev.OpenRawGRESocket(e.cfg.LTE.Interface, lteLocal, lteNH, lteRouterMAC)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EADDRNOTAVAIL) || attempt == 5 {
			return fmt.Errorf("open LTE raw GRE socket: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	defer lteSock.Close()

	e.log.Printf("probe: establishing 5G HAAP session -> %s", bootstrapIP)
	accept, err := e.establishLTELeg(ctx, lteSock, bootstrapIP)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.acceptP = accept
	e.sessionID = accept.SessionID
	e.bondingKey = accept.BondingKey
	e.haapData = accept.HAAPIPv6
	e.lteSock = lteSock
	e.mu.Unlock()

	defer func() {
		e.teardownGracefully()
		e.mu.Lock()
		e.lteSock = nil
		e.dslSock = nil
		e.mu.Unlock()
	}()

	e.log.Printf("probe: LTE leg up haap=%s session=%d hello=%ds", accept.HAAPIPv6, accept.SessionID, accept.ActiveHelloInterval)

	dslLocal, err := netdev.GetGlobalIPv6(e.cfg.DSL.Interface)
	if err != nil {
		return fmt.Errorf("DSL interface %q global IPv6: %w", e.cfg.DSL.Interface, err)
	}
	var dslNH netip.Addr
	if e.cfg.DSL.GatewayIPv6 != "" {
		dslNH = netip.MustParseAddr(e.cfg.DSL.GatewayIPv6)
	}
	dslSock, err := netdev.OpenRawGRESocket(e.cfg.DSL.Interface, dslLocal, dslNH, nil)
	if err != nil {
		return fmt.Errorf("open DSL raw GRE socket: %w", err)
	}
	defer func() {
		e.mu.Lock()
		e.dslSock = nil
		e.mu.Unlock()
		_ = dslSock.Close()
	}()

	e.mu.Lock()
	e.dslSock = dslSock
	e.mu.Unlock()

	probeCtx, cancelProbe := context.WithCancel(ctx)
	defer cancelProbe()

	// Listen for asynchronous control messages arriving on the LTE leg during DSL probing.
	go e.probeLTEReader(probeCtx, lteSock)

	altBoot := netip.MustParseAddr("2003:6::1")
	downKbps := uint32(e.cfg.DSL.CIRDownKbps)
	upKbps := uint32(e.cfg.DSL.CIRUpKbps)
	dslProto := uint32(e.cfg.DSL.DSLProto)
	brasName := e.cfg.DSL.BRASName

	variants := []dslProbeVariant{
		{
			name: "spec-haap-cin-key",
			dst:  accept.HAAPIPv6,
			key:  accept.BondingKey,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeDSL,
				SessionID:  accept.SessionID,
				CIN:        e.cfg.CIN,
				DownKbps:   downKbps,
				UpKbps:     upKbps,
				DSLProto:   dslProto,
				BRASName:   brasName,
			}),
		},
		{
			name: "spec-haap-nocin-key",
			dst:  accept.HAAPIPv6,
			key:  accept.BondingKey,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeDSL,
				SessionID:  accept.SessionID,
				DownKbps:   downKbps,
				UpKbps:     upKbps,
				DSLProto:   dslProto,
				BRASName:   brasName,
			}),
		},
		{
			name: "spec-haap-cin-key0",
			dst:  accept.HAAPIPv6,
			key:  0,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeDSL,
				SessionID:  accept.SessionID,
				CIN:        e.cfg.CIN,
				DownKbps:   downKbps,
				UpKbps:     upKbps,
				DSLProto:   dslProto,
				BRASName:   brasName,
			}),
		},
		{
			name: "spec-haap-nocin-key0",
			dst:  accept.HAAPIPv6,
			key:  0,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeDSL,
				SessionID:  accept.SessionID,
				DownKbps:   downKbps,
				UpKbps:     upKbps,
				DSLProto:   dslProto,
				BRASName:   brasName,
			}),
		},
		{
			name: "spec-boot-cin-key",
			dst:  altBoot,
			key:  accept.BondingKey,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeDSL,
				SessionID:  accept.SessionID,
				CIN:        e.cfg.CIN,
				DownKbps:   downKbps,
				UpKbps:     upKbps,
				DSLProto:   dslProto,
				BRASName:   brasName,
			}),
		},
		{
			name: "spec-boot-cin-key0",
			dst:  altBoot,
			key:  0,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeDSL,
				SessionID:  accept.SessionID,
				CIN:        e.cfg.CIN,
				DownKbps:   downKbps,
				UpKbps:     upKbps,
				DSLProto:   dslProto,
				BRASName:   brasName,
			}),
		},
		{
			name: "rfc-t1-haap-key",
			dst:  accept.HAAPIPv6,
			key:  accept.BondingKey,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeRFCDSL,
				SessionID:  accept.SessionID,
				CIN:        e.cfg.CIN,
				DownKbps:   downKbps,
				UpKbps:     upKbps,
				DSLProto:   dslProto,
				BRASName:   brasName,
			}),
		},
		{
			name: "rfc-t1-boot-key0",
			dst:  altBoot,
			key:  0,
			msg: proto.BuildDSLSetupRequest(proto.DSLSetupParams{
				TunnelType: proto.TunnelTypeRFCDSL,
				SessionID:  accept.SessionID,
				CIN:        e.cfg.CIN,
			}),
		},
	}

	buf := make([]byte, 2048)
	for i, v := range variants {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pkt := proto.EncodeGRE(proto.GREProtoTelekomCtrl, v.key, false, 0, v.msg.Encode())
		e.log.Printf("probe [%d/%d] %s: dst=%s tunnelType=%d key=0x%08x attrs=[%s] (%dB)",
			i+1, len(variants), v.name, v.dst, v.msg.TunnelType, v.key, formatAttrSummary(v.msg.Attrs), len(pkt))
		if err := dslSock.SendTo(v.dst, pkt); err != nil {
			e.log.Printf("probe [%d/%d] %s: send error: %v", i+1, len(variants), v.name, err)
			continue
		}

		deadline := time.Now().Add(2500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n, from, err := dslSock.RecvFrom(buf, time.Until(deadline))
			if err != nil {
				continue
			}
			gp, err := proto.DecodeGRE(buf[:n])
			if err != nil {
				e.log.Printf("probe [%d/%d] %s: non-GRE packet (%dB) from %s: %v", i+1, len(variants), v.name, n, from, err)
				continue
			}
			if gp.Proto != proto.GREProtoTelekomCtrl && gp.Proto != proto.GREProtoRFC8157Ctrl {
				e.log.Printf("probe [%d/%d] %s: GRE proto=0x%04x key=0x%08x (%dB) from %s",
					i+1, len(variants), v.name, gp.Proto, gp.Key, n, from)
				continue
			}
			ctrl, err := proto.DecodeControl(gp.Payload)
			if err != nil {
				e.log.Printf("probe [%d/%d] %s: GRE ctrl decode error from %s: %v", i+1, len(variants), v.name, from, err)
				continue
			}
			errSuffix := ""
			if ctrl.MsgType == proto.MsgSetupDeny {
				code, _ := ctrl.Uint32Attr(proto.AttrError)
				errSuffix = fmt.Sprintf(" error=%d(%s)", code, proto.ErrorCodeName(code))
			}
			e.log.Printf("probe [%d/%d] %s: RX from %s proto=0x%04x key=0x%08x msg=%s tunnelType=%d attrs=[%s]%s",
				i+1, len(variants), v.name, from, gp.Proto, gp.Key,
				proto.MsgTypeName(ctrl.MsgType), ctrl.TunnelType, formatAttrSummary(ctrl.Attrs), errSuffix)
			if ctrl.MsgType == proto.MsgSetupAccept {
				td := proto.EncodeGRE(proto.GREProtoTelekomCtrl, accept.BondingKey, false, 0,
					proto.BuildTearDown(v.msg.TunnelType, 0).Encode())
				_ = dslSock.SendTo(v.dst, td)
				e.mu.Lock()
				e.dslSock = nil
				e.mu.Unlock()
				e.log.Printf("probe: SUCCESS on variant %q! Sent DSL Tunnel tear down.", v.name)
				return nil
			}
		}
		e.log.Printf("probe [%d/%d] %s: timeout (no GRE reply)", i+1, len(variants), v.name)
	}

	e.log.Printf("probe: completed all %d DSL variants without Tunnel setup accept", len(variants))
	return nil
}

func (e *Engine) probeLTEReader(ctx context.Context, lteSock *netdev.RawGRESocket) {
	buf := make([]byte, 2048)
	for ctx.Err() == nil {
		n, from, err := lteSock.RecvFrom(buf, 500*time.Millisecond)
		if err != nil {
			continue
		}
		gp, err := proto.DecodeGRE(buf[:n])
		if err != nil {
			continue
		}
		if gp.Proto != proto.GREProtoTelekomCtrl && gp.Proto != proto.GREProtoRFC8157Ctrl {
			continue
		}
		ctrl, err := proto.DecodeControl(gp.Payload)
		if err != nil {
			continue
		}
		errSuffix := ""
		if code, ok := ctrl.Uint32Attr(proto.AttrError); ok {
			errSuffix = fmt.Sprintf(" error=%d(%s)", code, proto.ErrorCodeName(code))
		}
		if dslFail, ok := ctrl.Uint32Attr(proto.AttrDSLFail); ok {
			errSuffix += fmt.Sprintf(" dslFail=%d", dslFail)
		}
		e.log.Printf("probe [LTE-RX] from %s msg=%s tunnelType=%d attrs=[%s]%s",
			from, proto.MsgTypeName(ctrl.MsgType), ctrl.TunnelType, formatAttrSummary(ctrl.Attrs), errSuffix)
	}
}

func formatAttrSummary(attrs []proto.ControlAttribute) string {
	parts := make([]string, 0, len(attrs))
	for _, a := range attrs {
		parts = append(parts, fmt.Sprintf("%d:%dB", a.Type, len(a.Value)))
	}
	return strings.Join(parts, ",")
}
