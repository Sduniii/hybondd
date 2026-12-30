package engine

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"telekom-hybrid/hybondd/internal/bonding"
	"telekom-hybrid/hybondd/internal/config"
	"telekom-hybrid/hybondd/internal/dhcp"
	"telekom-hybrid/hybondd/internal/netdev"
	"telekom-hybrid/hybondd/internal/proto"
)

const Version = "2026.12.0"

// Engine orchestrates LTE/DSL GRE bonding, inner DHCPv4/v6 provisioning, and packet forwarding.
type Engine struct {
	cfg      *config.Config
	log      *log.Logger
	tun      netdev.TunDevice
	mac      net.HardwareAddr
	sched    *bonding.Scheduler
	reorder  *bonding.ReorderBuffer
	status   *statusServer

	mu         sync.RWMutex
	sessionID  uint32
	bondingKey uint32
	haapData   netip.Addr
	haapPfx6   netip.Prefix
	acceptP    proto.SetupAcceptParams
	sessCtx        context.Context
	dslCancel      context.CancelFunc
	dslRecvDone    chan struct{}
	dslDrainCancel context.CancelFunc
	dslDrainDone   chan struct{}
	dslDrainSock   *netdev.RawGRESocket
	dslDrainKeep   *atomic.Bool
	lteSock        *netdev.RawGRESocket
	dslSock        *netdev.RawGRESocket
	dslLocalIP     netip.Addr

	lteHelloSent atomic.Int64
	dslHelloSent atomic.Int64
	lteTxPkts    atomic.Uint64
	lteTxBytes   atomic.Uint64
	lteRxPkts    atomic.Uint64
	lteRxBytes   atomic.Uint64
	dslTxPkts    atomic.Uint64
	dslTxBytes   atomic.Uint64
	dslRxPkts    atomic.Uint64
	dslRxBytes   atomic.Uint64

	dhcp4Ch chan *dhcp.Lease4
	dhcp6Ch chan *dhcp.Lease6PD
}

// New creates an Engine ready to run.
func New(cfg *config.Config, logger *log.Logger) (*Engine, error) {
	mac, err := cfg.ParsedClientMAC()
	if err != nil {
		return nil, err
	}
	e := &Engine{
		cfg:     cfg,
		log:     logger,
		mac:     mac,
		sched:   bonding.NewScheduler(cfg.DSL.CIRUpKbps),
		dhcp4Ch: make(chan *dhcp.Lease4, 8),
		dhcp6Ch: make(chan *dhcp.Lease6PD, 8),
	}
	e.sched.SetUpstreamPolicy(cfg.Bonding.UpstreamPolicy)
	return e, nil
}

// Run opens the TUN device, maintains the HAAP session(s), and blocks until ctx is canceled.
func (e *Engine) Run(ctx context.Context) error {
	tun, err := netdev.OpenTun(e.cfg.TunInterface, e.cfg.TunMTU)
	if err != nil {
		return fmt.Errorf("open tun %q: %w", e.cfg.TunInterface, err)
	}
	e.tun = tun
	defer tun.Close()

	e.reorder = bonding.NewReorderBuffer(
		e.cfg.Bonding.ReorderWindow,
		time.Duration(e.cfg.Bonding.ReorderTimeoutMs)*time.Millisecond,
		func(pkt []byte) {
			if err := e.tun.WritePacket(pkt); err != nil {
				e.log.Printf("tun write error: %v", err)
			}
		},
	)

	ss, err := newStatusServer(e.cfg.StatusSocket, StatusSnapshot{
		Version:        Version,
		State:          "initializing",
		Mode:           e.cfg.Mode,
		UpstreamPolicy: e.cfg.Bonding.UpstreamPolicy,
		TunInterface:   tun.Name(),
		LTE:          LegStatus{Enabled: true, Interface: e.cfg.LTE.Interface, TunnelType: proto.TunnelTypeLTE},
		DSL:          LegStatus{Enabled: e.cfg.Mode == config.ModeBonding && e.cfg.DSL.Enabled, Interface: e.cfg.DSL.Interface, TunnelType: e.cfg.DSL.TunnelType},
		UpdatedUTC:   time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		e.log.Printf("warning: unix status socket unavailable (%v)", err)
	} else {
		ss.setRefresh(func(s *StatusSnapshot) {
			s.LTE.TxPackets = e.lteTxPkts.Load()
			s.LTE.TxBytes = e.lteTxBytes.Load()
			s.LTE.RxPackets = e.lteRxPkts.Load()
			s.LTE.RxBytes = e.lteRxBytes.Load()
			s.DSL.TxPackets = e.dslTxPkts.Load()
			s.DSL.TxBytes = e.dslTxBytes.Load()
			s.DSL.RxPackets = e.dslRxPkts.Load()
			s.DSL.RxBytes = e.dslRxBytes.Load()
			if e.reorder != nil {
				rs := e.reorder.Stats()
				s.Reorder = &rs
			}
			s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
		})
		ss.setCommandHandler(func(cmd string) (any, error) {
			fields := strings.Fields(cmd)
			if len(fields) == 1 && fields[0] == "receiver" {
				st := netdev.PollReceiver(ctx, e.cfg.LTE.ReceiverHTTPURL)
				e.updateStatus(func(s *StatusSnapshot) {
					s.Receiver = &st
					s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
				})
				return st, nil
			}
			if len(fields) == 2 && fields[0] == "set-upstream-policy" {
				if err := e.SetUpstreamPolicy(fields[1]); err != nil {
					return nil, err
				}
				e.mu.RLock()
				res := map[string]any{
					"ok":              true,
					"mode":            e.cfg.Mode,
					"upstream_policy": e.cfg.Bonding.UpstreamPolicy,
					"session_id":      e.sessionID,
				}
				e.mu.RUnlock()
				return res, nil
			}
			if len(fields) == 2 && fields[0] == "set-mode" {
				if err := e.SetMode(fields[1]); err != nil {
					return nil, err
				}
				e.mu.RLock()
				res := map[string]any{
					"ok":            true,
					"mode":          e.cfg.Mode,
					"lte_connected": e.lteSock != nil && e.haapData.IsValid(),
					"dsl_connected": e.dslSock != nil,
					"session_id":    e.sessionID,
				}
				e.mu.RUnlock()
				return res, nil
			}
			return nil, fmt.Errorf("unknown control command %q", cmd)
		})
		e.status = ss
		defer ss.close()
	}

	e.log.Printf("hybondd %s started: mode=%s upstream=%s tun=%s mtu=%d lte=%s dsl=%v",
		Version, e.cfg.Mode, e.cfg.Bonding.UpstreamPolicy, tun.Name(), e.cfg.TunMTU, e.cfg.LTE.Interface,
		e.cfg.Mode == config.ModeBonding && e.cfg.DSL.Enabled)

	// Start TUN TX reader once; it drops packets cleanly until scheduler marks a leg up.
	go e.tunReadLoop(ctx)
	go e.reorderFlushLoop(ctx)
	if e.cfg.LTE.ReceiverHTTPURL != "" {
		go e.receiverPollLoop(ctx)
	}

	for {
		if ctx.Err() != nil {
			break
		}
		err := e.runSession(ctx)
		if ctx.Err() != nil {
			break
		}
		e.log.Printf("session ended (%v), reconnecting in 5s...", err)
		e.updateStatus(func(s *StatusSnapshot) {
			s.State = "reconnecting"
			s.LTE.Connected = false
			s.DSL.Connected = false
			s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
		})
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}

	return nil
}

func (e *Engine) runSession(ctx context.Context) error {
	e.reorder.Reset()
	e.sched.SetLegState(false, false)

	if err := netdev.EnsureSLAACNoRADR(e.cfg.LTE.Interface); err != nil {
		e.log.Printf("warning: configure no_radr SLAAC on %s: %v", e.cfg.LTE.Interface, err)
	}

	gw, lteRouterMAC, err := netdev.DiscoverIPv6Router(ctx, e.cfg.LTE.Interface)
	if err != nil {
		return fmt.Errorf("discover 5G IPv6 router on %s: %w", e.cfg.LTE.Interface, err)
	}
	lteNH := gw
	if e.cfg.LTE.GatewayIPv6 != "" {
		lteNH = netip.MustParseAddr(e.cfg.LTE.GatewayIPv6)
	}
	e.log.Printf("discovered 5G IPv6 router %s (mac=%s) on %s", lteNH, lteRouterMAC, e.cfg.LTE.Interface)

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

	e.mu.Lock()
	e.lteSock = lteSock
	e.mu.Unlock()

	e.updateStatus(func(s *StatusSnapshot) {
		s.State = "bootstrapping_lte"
		s.HAAPBootstrap = bootstrapIP.String()
		s.LTE.LocalIPv6 = lteLocal.String()
		s.LTE.RemoteIPv6 = bootstrapIP.String()
		s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
	})

	accept, err := e.establishLTELeg(ctx, lteSock, bootstrapIP)
	if err != nil {
		return err
	}

	sessCtx, cancelSess := context.WithCancel(ctx)
	defer cancelSess()

	e.mu.Lock()
	e.acceptP = accept
	e.sessionID = accept.SessionID
	e.bondingKey = accept.BondingKey
	e.haapData = accept.HAAPIPv6
	e.sessCtx = sessCtx
	wantDSL := e.cfg.Mode == config.ModeBonding && e.cfg.DSL.Enabled
	e.mu.Unlock()

	e.sched.SetLegState(false, true)
	e.updateStatus(func(s *StatusSnapshot) {
		s.State = "running"
		s.SessionID = accept.SessionID
		s.BondingKeyHex = fmt.Sprintf("0x%08x", accept.BondingKey)
		s.HAAPDataNode = accept.HAAPIPv6.String()
		s.LTE.Connected = true
		s.LTE.RemoteIPv6 = accept.HAAPIPv6.String()
		s.LTE.LastError = ""
		s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
	})

	e.log.Printf("LTE leg up: haap=%s session=%d key=0x%08x hello=%ds retries=%d",
		accept.HAAPIPv6, accept.SessionID, accept.BondingKey, accept.ActiveHelloInterval, accept.HelloRetries)

	errCh := make(chan error, 4)
	go func() { errCh <- e.recvLoop(sessCtx, lteSock, bonding.LegLTE) }()

	// Optional DSL leg in bonding mode.
	if wantDSL {
		if err := e.startDSLLeg(sessCtx, accept); err != nil {
			e.log.Printf("DSL leg setup failed (continuing on 5G leg): %v", err)
			e.updateStatus(func(s *StatusSnapshot) {
				s.DSL.Connected = false
				s.DSL.LastError = err.Error()
			})
		}
	}

	// Inner-tunnel provisioning (DHCPv6-PD + Notify Attr 21 + DHCPv4).
	go e.provisionInnerAddresses(sessCtx, lteSock, accept)

	// Hello keepalive & outer prefix-change monitor.
	go func() { errCh <- e.keepaliveAndPrefixMonitor(sessCtx, lteSock, lteLocal, accept) }()

	var sessionErr error
	select {
	case <-ctx.Done():
		sessionErr = ctx.Err()
	case err := <-errCh:
		sessionErr = err
	}
	cancelSess()
	e.stopDSLLeg(true)
	e.teardownGracefully()
	e.cancelDSLDrain()
	e.mu.Lock()
	e.lteSock = nil
	e.dslSock = nil
	e.sessCtx = nil
	e.dslCancel = nil
	e.dslRecvDone = nil
	e.mu.Unlock()
	return sessionErr
}

func (e *Engine) establishLTELeg(ctx context.Context, sock *netdev.RawGRESocket, bootstrapIP netip.Addr) (proto.SetupAcceptParams, error) {
	reqGRE := proto.EncodeGRE(proto.GREProtoTelekomCtrl, 0, false, 0, proto.BuildLTESetupRequest(e.cfg.CIN).Encode())
	buf := make([]byte, 2048)

	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			return proto.SetupAcceptParams{}, ctx.Err()
		}
		e.log.Printf("sending LTE Tunnel setup request -> %s (attempt %d)", bootstrapIP, attempt)
		if err := sock.SendTo(bootstrapIP, reqGRE); err != nil {
			return proto.SetupAcceptParams{}, fmt.Errorf("send LTE setup request: %w", err)
		}

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if ctx.Err() != nil {
				return proto.SetupAcceptParams{}, ctx.Err()
			}
			n, _, err := sock.RecvFrom(buf, time.Until(deadline))
			if err != nil {
				continue
			}
			gp, err := proto.DecodeGRE(buf[:n])
			if err != nil || (gp.Proto != proto.GREProtoTelekomCtrl && gp.Proto != proto.GREProtoRFC8157Ctrl) {
				continue
			}
			ctrl, err := proto.DecodeControl(gp.Payload)
			if err != nil {
				continue
			}
			switch ctrl.MsgType {
			case proto.MsgSetupAccept:
				p := ctrl.ParseSetupAccept()
				if !p.HasHAAPIPv6 || !p.HasBondingKey {
					return proto.SetupAcceptParams{}, errors.New("Tunnel setup accept missing H-IPv6 or BondingKey")
				}
				return p, nil
			case proto.MsgSetupDeny:
				code, _ := ctrl.Uint32Attr(proto.AttrError)
				msg := fmt.Sprintf("Tunnel setup deny: %d (%s)", code, proto.ErrorCodeName(code))
				e.log.Printf("%s", msg)
				e.updateStatus(func(s *StatusSnapshot) {
					s.LTE.LastError = msg
					s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
				})
				if code == 404 || code == 8 {
					// Stale session clearing on HAAP (~30-40s observed in haap-5g.pcap).
					select {
					case <-ctx.Done():
						return proto.SetupAcceptParams{}, ctx.Err()
					case <-time.After(6 * time.Second):
					}
					break
				}
				return proto.SetupAcceptParams{}, errors.New(msg)
			}
		}
		select {
		case <-ctx.Done():
			return proto.SetupAcceptParams{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func (e *Engine) startDSLLeg(parentCtx context.Context, accept proto.SetupAcceptParams) error {
	if reused := e.reclaimDSLDrain(); reused != nil {
		dslCtx, dslCancel := context.WithCancel(parentCtx)
		dslRecvDone := make(chan struct{})
		e.mu.Lock()
		e.dslSock = reused
		e.dslLocalIP = reused.LocalIP()
		e.dslCancel = dslCancel
		e.dslRecvDone = dslRecvDone
		pfx := e.haapPfx6
		e.mu.Unlock()
		e.sched.SetLegState(true, true)
		now := time.Now().UTC()
		helloGRE := proto.EncodeGRE(proto.GREProtoTelekomCtrl, accept.BondingKey, false, 0,
			proto.BuildHello(e.cfg.DSL.TunnelType, now, pfx).Encode())
		e.dslHelloSent.Store(now.UnixNano())
		_ = reused.SendTo(accept.HAAPIPv6, helloGRE)
		e.updateStatus(func(s *StatusSnapshot) {
			s.DSL.Enabled = true
			s.DSL.Connected = true
			s.DSL.LocalIPv6 = reused.LocalIP().String()
			s.DSL.RemoteIPv6 = accept.HAAPIPv6.String()
			s.DSL.LastError = ""
			s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
		})
		e.log.Printf("DSL leg resumed from active drain: interface=%s local=%s -> haap=%s",
			e.cfg.DSL.Interface, reused.LocalIP(), accept.HAAPIPv6)
		go func() {
			defer close(dslRecvDone)
			if err := e.recvLoop(dslCtx, reused, bonding.LegDSL); err != nil && dslCtx.Err() == nil {
				e.log.Printf("DSL leg ended (%v), continuing on 5G leg", err)
				e.stopDSLLeg(false)
			}
		}()
		return nil
	}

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
		return err
	}

	dslCtx, dslCancel := context.WithCancel(parentCtx)

	reqCtrl := proto.BuildDSLSetupRequest(proto.DSLSetupParams{
		TunnelType: e.cfg.DSL.TunnelType,
		SessionID:  accept.SessionID,
		CIN:        e.cfg.CIN,
		DownKbps:   uint32(e.cfg.DSL.CIRDownKbps),
		UpKbps:     uint32(e.cfg.DSL.CIRUpKbps),
		DSLProto:   uint32(e.cfg.DSL.DSLProto),
		BRASName:   e.cfg.DSL.BRASName,
	})
	reqGRE := proto.EncodeGRE(proto.GREProtoTelekomCtrl, accept.BondingKey, false, 0, reqCtrl.Encode())

	// Send DSL Tunnel setup request to the assigned HAAP data node (RFC 8157).
	if err := dslSock.SendTo(accept.HAAPIPv6, reqGRE); err != nil {
		dslCancel()
		_ = dslSock.Close()
		return fmt.Errorf("send DSL setup request: %w", err)
	}

	buf := make([]byte, 2048)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		n, _, err := dslSock.RecvFrom(buf, time.Until(deadline))
		if err != nil {
			continue
		}
		gp, err := proto.DecodeGRE(buf[:n])
		if err != nil || (gp.Proto != proto.GREProtoTelekomCtrl && gp.Proto != proto.GREProtoRFC8157Ctrl) {
			continue
		}
		ctrl, err := proto.DecodeControl(gp.Payload)
		if err != nil {
			continue
		}
		if ctrl.MsgType == proto.MsgSetupAccept {
			dslP := ctrl.ParseSetupAccept()
			dslRecvDone := make(chan struct{})
			e.mu.Lock()
			e.dslSock = dslSock
			e.dslLocalIP = dslLocal
			e.dslCancel = dslCancel
			e.dslRecvDone = dslRecvDone
			e.mu.Unlock()
			if dslP.ConfiguredUp > 0 {
				e.sched.UpdateRate(dslP.ConfiguredUp, dslP.UpstreamBurstTimeMs)
			}
			if dslP.MaxReorderTimeMs > 0 {
				timeoutMs := int(dslP.MaxReorderTimeMs)
				if timeoutMs < 20 {
					timeoutMs = 20
				}
				e.reorder.SetTimeout(time.Duration(timeoutMs) * time.Millisecond)
			}
			e.sched.SetLegState(true, true)
			e.updateStatus(func(s *StatusSnapshot) {
				s.DSL.Enabled = true
				s.DSL.Connected = true
				s.DSL.LocalIPv6 = dslLocal.String()
				s.DSL.RemoteIPv6 = accept.HAAPIPv6.String()
				s.DSL.LastError = ""
				s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
			})
			e.log.Printf("DSL leg up: interface=%s local=%s -> haap=%s configured_up=%d configured_down=%d max_reorder_ms=%d burst_ms=%d",
				e.cfg.DSL.Interface, dslLocal, accept.HAAPIPv6, dslP.ConfiguredUp, dslP.ConfiguredDown, dslP.MaxReorderTimeMs, dslP.UpstreamBurstTimeMs)
			go func() {
				defer close(dslRecvDone)
				if err := e.recvLoop(dslCtx, dslSock, bonding.LegDSL); err != nil && dslCtx.Err() == nil {
					e.log.Printf("DSL leg ended (%v), continuing on 5G leg", err)
					e.stopDSLLeg(false)
				}
			}()
			return nil
		}
		if ctrl.MsgType == proto.MsgSetupDeny {
			code, _ := ctrl.Uint32Attr(proto.AttrError)
			dslCancel()
			_ = dslSock.Close()
			return fmt.Errorf("DSL Tunnel setup deny: %d (%s)", code, proto.ErrorCodeName(code))
		}
	}
	dslCancel()
	_ = dslSock.Close()
	return errors.New("timeout waiting for DSL Tunnel setup accept")
}

func (e *Engine) cancelDSLDrain() {
	e.mu.Lock()
	cancel := e.dslDrainCancel
	done := e.dslDrainDone
	e.dslDrainCancel = nil
	e.dslDrainDone = nil
	e.dslDrainSock = nil
	e.dslDrainKeep = nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (e *Engine) reclaimDSLDrain() *netdev.RawGRESocket {
	e.mu.Lock()
	if e.dslDrainSock == nil || e.dslDrainKeep == nil {
		e.mu.Unlock()
		return nil
	}
	e.dslDrainKeep.Store(true)
	sock := e.dslDrainSock
	cancel := e.dslDrainCancel
	done := e.dslDrainDone
	e.dslDrainCancel = nil
	e.dslDrainDone = nil
	e.dslDrainSock = nil
	e.dslDrainKeep = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
	}
	return sock
}

// stopDSLLeg shifts TX traffic off DSL, optionally sends DSL Tunnel tear down,
// and drains late DSL downlink packets until HAAP's Hello timeout shifts downlink to LTE.
func (e *Engine) stopDSLLeg(sendTearDown bool) {
	e.mu.Lock()
	lteUp := e.lteSock != nil && e.haapData.IsValid()
	dslSock := e.dslSock
	dslCancel := e.dslCancel
	dslRecvDone := e.dslRecvDone
	haap := e.haapData
	key := e.bondingKey
	sessCtx := e.sessCtx
	e.dslSock = nil
	e.dslLocalIP = netip.Addr{}
	e.dslCancel = nil
	e.dslRecvDone = nil
	e.mu.Unlock()

	e.sched.SetLegState(false, lteUp)
	if dslCancel != nil {
		dslCancel()
	}
	if dslSock != nil {
		if sendTearDown && haap.IsValid() && key != 0 {
			td := proto.EncodeGRE(proto.GREProtoTelekomCtrl, key, false, 0, proto.BuildTearDown(e.cfg.DSL.TunnelType, 0).Encode())
			if err := dslSock.SendTo(haap, td); err != nil {
				e.log.Printf("DSL Tunnel tear down send error: %v", err)
			} else {
				e.log.Printf("sent DSL Tunnel tear down -> %s", haap)
			}
		}
		if sendTearDown && sessCtx != nil && sessCtx.Err() == nil {
			e.cancelDSLDrain()
			drainCtx, drainCancel := context.WithCancel(sessCtx)
			doneCh := make(chan struct{})
			keepOpen := &atomic.Bool{}
			e.mu.Lock()
			if e.sessCtx == sessCtx && sessCtx.Err() == nil {
				e.dslDrainCancel = drainCancel
				e.dslDrainDone = doneCh
				e.dslDrainSock = dslSock
				e.dslDrainKeep = keepOpen
				e.mu.Unlock()
				go e.drainDSLSock(drainCtx, dslSock, key, dslRecvDone, doneCh, keepOpen)
			} else {
				e.mu.Unlock()
				drainCancel()
				if dslRecvDone != nil {
					select {
					case <-dslRecvDone:
					case <-time.After(250 * time.Millisecond):
					}
				}
				_ = dslSock.Close()
			}
		} else {
			if dslRecvDone != nil {
				select {
				case <-dslRecvDone:
				case <-time.After(250 * time.Millisecond):
				}
			}
			_ = dslSock.Close()
		}
	}
	e.updateStatus(func(s *StatusSnapshot) {
		s.DSL.Connected = false
		s.DSL.MissedHellos = 0
		s.DSL.LastError = ""
		s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
	})
}

func (e *Engine) drainDSLSock(ctx context.Context, sock *netdev.RawGRESocket, expectedKey uint32, prevRecvDone, done chan struct{}, keepOpen *atomic.Bool) {
	defer func() {
		e.mu.Lock()
		keep := keepOpen.Load()
		if e.dslDrainDone == done {
			e.dslDrainCancel = nil
			e.dslDrainDone = nil
			e.dslDrainSock = nil
			e.dslDrainKeep = nil
		}
		e.mu.Unlock()
		if !keep {
			_ = sock.Close()
		}
		close(done)
	}()

	if prevRecvDone != nil {
		select {
		case <-prevRecvDone:
		case <-ctx.Done():
			return
		}
	}

	buf := make([]byte, 4096)
	startTime := time.Now()
	lastDataRx := startTime
	var drainedPkts uint64
	for {
		if ctx.Err() != nil {
			return
		}
		if time.Since(startTime) >= 115*time.Second || time.Since(lastDataRx) >= 15*time.Second {
			e.log.Printf("DSL drain complete (%d late rx packets)", drainedPkts)
			return
		}
		n, _, err := sock.RecvFrom(buf, 150*time.Millisecond)
		if err != nil {
			continue
		}
		gp, err := proto.DecodeGRE(buf[:n])
		if err != nil {
			continue
		}
		if gp.HasKey && expectedKey != 0 && gp.Key != expectedKey {
			continue
		}
		if gp.Proto != proto.EtherTypeIPv4 && gp.Proto != proto.EtherTypeIPv6 {
			// Ignore control/Hello messages so HAAP times out the DSL leg cleanly.
			continue
		}
		e.dslRxPkts.Add(1)
		e.dslRxBytes.Add(uint64(len(gp.Payload)))
		drainedPkts++
		lastDataRx = time.Now()
		if !gp.HasSeq {
			_ = e.tun.WritePacket(gp.Payload)
			continue
		}
		e.reorder.Push(gp.Seq, gp.Payload)
	}
}

// SetMode switches the running daemon between 5g-only and bonding without dropping the LTE session.
func (e *Engine) SetMode(mode string) error {
	if mode != config.Mode5GOnly && mode != config.ModeBonding {
		return fmt.Errorf("invalid mode %q: expected %q or %q", mode, config.Mode5GOnly, config.ModeBonding)
	}

	e.mu.Lock()
	e.cfg.Mode = mode
	e.cfg.DSL.Enabled = (mode == config.ModeBonding)
	sessCtx := e.sessCtx
	accept := e.acceptP
	hasDSL := e.dslSock != nil
	lteUp := e.lteSock != nil && e.haapData.IsValid()
	e.mu.Unlock()

	e.updateStatus(func(s *StatusSnapshot) {
		s.Mode = mode
		s.DSL.Enabled = (mode == config.ModeBonding)
		s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
	})
	e.log.Printf("live mode switch -> %s (lteUp=%v, hasDSL=%v)", mode, lteUp, hasDSL)

	if !lteUp || sessCtx == nil {
		return nil
	}
	if mode == config.Mode5GOnly {
		e.stopDSLLeg(true)
		return nil
	}
	if hasDSL {
		e.sched.SetLegState(true, true)
		return nil
	}
	if err := e.startDSLLeg(sessCtx, accept); err != nil {
		e.updateStatus(func(s *StatusSnapshot) {
			s.DSL.Connected = false
			s.DSL.LastError = err.Error()
			s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
		})
		return err
	}
	return nil
}

// SetUpstreamPolicy switches live bonding TX preference between dsl-first and 5g-first.
func (e *Engine) SetUpstreamPolicy(policy string) error {
	if policy != config.UpstreamDSLFirst && policy != config.Upstream5GFirst {
		return fmt.Errorf("invalid upstream_policy %q: expected %q or %q",
			policy, config.UpstreamDSLFirst, config.Upstream5GFirst)
	}
	e.mu.Lock()
	e.cfg.Bonding.UpstreamPolicy = policy
	e.mu.Unlock()
	e.sched.SetUpstreamPolicy(policy)
	e.updateStatus(func(s *StatusSnapshot) {
		s.UpstreamPolicy = policy
		s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
	})
	e.log.Printf("live upstream_policy switch -> %s", policy)
	return nil
}

func (e *Engine) provisionInnerAddresses(ctx context.Context, sock *netdev.RawGRESocket, accept proto.SetupAcceptParams) {
	configuredAny := false
	if e.cfg.Bonding.EnableInnerDHCPv6PD {
		if pfx, err := e.runInnerDHCPv6PD(ctx, sock, accept); err != nil {
			e.log.Printf("inner DHCPv6-PD failed: %v", err)
		} else {
			e.mu.Lock()
			e.haapPfx6 = pfx
			e.mu.Unlock()
			e.log.Printf("inner DHCPv6-PD assigned prefix %s", pfx)
			notifyGRE := proto.EncodeGRE(proto.GREProtoTelekomCtrl, accept.BondingKey, false, 0,
				proto.BuildNotifyPrefix(proto.TunnelTypeLTE, pfx).Encode())
			_ = sock.SendTo(accept.HAAPIPv6, notifyGRE)
			if e.cfg.Bonding.ConfigureTunAddresses {
				if err := e.tun.ConfigurePrefix6(pfx); err != nil {
					e.log.Printf("configure tun IPv6 error: %v", err)
				} else {
					configuredAny = true
				}
			}
			e.updateStatus(func(s *StatusSnapshot) {
				s.AssignedPrefix6 = pfx.String()
				s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
			})
		}
	}

	if e.cfg.Bonding.EnableInnerDHCPv4 {
		if lease, err := e.runInnerDHCPv4(ctx, sock, accept); err != nil {
			e.log.Printf("inner DHCPv4 failed: %v", err)
		} else {
			e.log.Printf("inner DHCPv4 assigned %s/%d gw=%s lease=%s", lease.IP, lease.PrefixLen, lease.Router, lease.LeaseTime)
			if e.cfg.Bonding.ConfigureTunAddresses {
				if err := e.tun.ConfigureIPv4(lease.IP, lease.Mask, lease.Router); err != nil {
					e.log.Printf("configure tun IPv4 error: %v", err)
				} else {
					configuredAny = true
				}
			}
			e.updateStatus(func(s *StatusSnapshot) {
				s.AssignedIPv4 = fmt.Sprintf("%s/%d", lease.IP, lease.PrefixLen)
				s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
			})
		}
	}

	if configuredAny {
		if _, err := os.Stat("/usr/local/sbin/configctl"); err == nil {
			// Wait briefly for FreeBSD IPv6 DAD to clear tentative state on hyb0, then refresh routes/dpinger/pf.
			go func() {
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
				rCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				if out, err := exec.CommandContext(rCtx, "/usr/local/sbin/configctl", "interface", "routes", "configure").CombinedOutput(); err != nil {
					e.log.Printf("configctl interface routes configure warning: %v (%s)", err, strings.TrimSpace(string(out)))
				} else {
					e.log.Printf("reconfigured OPNsense routes, dpinger and pf for %s", e.tun.Name())
				}
			}()
		}
	}
}

func (e *Engine) runInnerDHCPv6PD(ctx context.Context, sock *netdev.RawGRESocket, accept proto.SetupAcceptParams) (netip.Prefix, error) {
	xid := randomUint32() & 0x00FFFFFF
	const iaid = 1
	sol := dhcp.BuildDHCPv6Solicit(xid, e.mac, iaid)
	greSol := proto.EncodeGRE(proto.EtherTypeIPv6, accept.BondingKey, false, 0, sol)

	var adv *dhcp.Lease6PD
	for try := 0; try < 3; try++ {
		if err := sock.SendTo(accept.HAAPIPv6, greSol); err != nil {
			return netip.Prefix{}, err
		}
		select {
		case <-ctx.Done():
			return netip.Prefix{}, ctx.Err()
		case l := <-e.dhcp6Ch:
			if l.XID == xid && l.MsgType == dhcp.DHCPv6MsgAdvertise && l.Prefix.IsValid() {
				adv = l
			}
		case <-time.After(2 * time.Second):
		}
		if adv != nil {
			break
		}
	}
	if adv == nil {
		return netip.Prefix{}, errors.New("no DHCPv6 Advertise received")
	}

	xidReq := randomUint32() & 0x00FFFFFF
	req := dhcp.BuildDHCPv6Request(xidReq, e.mac, adv.ServerDUID, iaid, adv.Prefix)
	greReq := proto.EncodeGRE(proto.EtherTypeIPv6, accept.BondingKey, false, 0, req)
	for try := 0; try < 3; try++ {
		if err := sock.SendTo(accept.HAAPIPv6, greReq); err != nil {
			return netip.Prefix{}, err
		}
		select {
		case <-ctx.Done():
			return netip.Prefix{}, ctx.Err()
		case l := <-e.dhcp6Ch:
			if l.XID == xidReq && l.MsgType == dhcp.DHCPv6MsgReply && l.Prefix.IsValid() {
				return l.Prefix, nil
			}
		case <-time.After(2 * time.Second):
		}
	}
	return netip.Prefix{}, errors.New("no DHCPv6 Reply received")
}

func (e *Engine) runInnerDHCPv4(ctx context.Context, sock *netdev.RawGRESocket, accept proto.SetupAcceptParams) (*dhcp.Lease4, error) {
	xid := randomUint32()
	disc := dhcp.BuildDiscoverPacket(xid, e.mac, "opnsense-hybondd")
	greDisc := proto.EncodeGRE(proto.EtherTypeIPv4, accept.BondingKey, false, 0, disc)

	var offer *dhcp.Lease4
	for try := 0; try < 3; try++ {
		if err := sock.SendTo(accept.HAAPIPv6, greDisc); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case l := <-e.dhcp4Ch:
			if l.XID == xid && l.MsgType == dhcp.DHCPv4MsgOffer && l.IP.IsValid() {
				offer = l
			}
		case <-time.After(2 * time.Second):
		}
		if offer != nil {
			break
		}
	}
	if offer == nil {
		return nil, errors.New("no inner DHCPv4 Offer received")
	}

	req := dhcp.BuildRequestPacket(xid, e.mac, offer.IP, offer.ServerID, "opnsense-hybondd")
	greReq := proto.EncodeGRE(proto.EtherTypeIPv4, accept.BondingKey, false, 0, req)
	for try := 0; try < 3; try++ {
		if err := sock.SendTo(accept.HAAPIPv6, greReq); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case l := <-e.dhcp4Ch:
			if l.XID == xid && l.MsgType == dhcp.DHCPv4MsgAck && l.IP.IsValid() {
				return l, nil
			}
		case <-time.After(2 * time.Second):
		}
	}
	return nil, errors.New("no inner DHCPv4 ACK received")
}

func (e *Engine) recvLoop(ctx context.Context, sock *netdev.RawGRESocket, leg bonding.Leg) error {
	buf := make([]byte, 4096)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, _, err := sock.RecvFrom(buf, 150*time.Millisecond)
		if err != nil {
			continue
		}
		gp, err := proto.DecodeGRE(buf[:n])
		if err != nil {
			continue
		}
		e.mu.RLock()
		expectedKey := e.bondingKey
		e.mu.RUnlock()
		if gp.HasKey && expectedKey != 0 && gp.Key != expectedKey {
			continue
		}

		switch gp.Proto {
		case proto.GREProtoTelekomCtrl, proto.GREProtoRFC8157Ctrl:
			ctrl, err := proto.DecodeControl(gp.Payload)
			if err != nil {
				continue
			}
			e.handleControlMsg(sock, leg, ctrl)
		case proto.EtherTypeIPv4:
			if leg == bonding.LegLTE {
				e.lteRxPkts.Add(1)
				e.lteRxBytes.Add(uint64(len(gp.Payload)))
			} else {
				e.dslRxPkts.Add(1)
				e.dslRxBytes.Add(uint64(len(gp.Payload)))
			}
			if !gp.HasSeq {
				if l, err := dhcp.ParseDHCPv4Packet(gp.Payload); err == nil {
					select {
					case e.dhcp4Ch <- l:
					default:
					}
					continue
				}
				_ = e.tun.WritePacket(gp.Payload)
				continue
			}
			e.reorder.Push(gp.Seq, gp.Payload)
		case proto.EtherTypeIPv6:
			if leg == bonding.LegLTE {
				e.lteRxPkts.Add(1)
				e.lteRxBytes.Add(uint64(len(gp.Payload)))
			} else {
				e.dslRxPkts.Add(1)
				e.dslRxBytes.Add(uint64(len(gp.Payload)))
			}
			if !gp.HasSeq {
				if l, err := dhcp.ParseDHCPv6Packet(gp.Payload); err == nil {
					select {
					case e.dhcp6Ch <- l:
					default:
					}
					continue
				}
				_ = e.tun.WritePacket(gp.Payload)
				continue
			}
			e.reorder.Push(gp.Seq, gp.Payload)
		}
	}
}

func (e *Engine) handleControlMsg(sock *netdev.RawGRESocket, leg bonding.Leg, ctrl *proto.ControlMessage) {
	switch ctrl.MsgType {
	case proto.MsgHello:
		now := time.Now()
		var sentNs int64
		if leg == bonding.LegLTE {
			sentNs = e.lteHelloSent.Load()
		} else {
			sentNs = e.dslHelloSent.Load()
		}
		var rttMs int64
		if sentNs > 0 {
			rttMs = (now.UnixNano() - sentNs) / int64(time.Millisecond)
		}
		e.updateStatus(func(s *StatusSnapshot) {
			if leg == bonding.LegLTE {
				s.LTE.MissedHellos = 0
				s.LTE.LastRTTMs = rttMs
				s.LTE.LastHelloUTC = now.UTC().Format(time.RFC3339)
			} else {
				s.DSL.MissedHellos = 0
				s.DSL.LastRTTMs = rttMs
				s.DSL.LastHelloUTC = now.UTC().Format(time.RFC3339)
			}
			s.UpdatedUTC = now.UTC().Format(time.RFC3339)
		})
	case proto.MsgNotify:
		if rawFL, ok := ctrl.FindAttr(proto.AttrFilterList); ok {
			if fl, err := proto.ParseFilterList(rawFL); err == nil {
				e.sched.UpdateFilterList(fl)
				e.log.Printf("received Filter list commit=%d (%d rules)", fl.Commit, len(fl.Items))
				e.mu.RLock()
				haap := e.haapData
				key := e.bondingKey
				e.mu.RUnlock()
				ackGRE := proto.EncodeGRE(proto.GREProtoTelekomCtrl, key, false, 0,
					proto.BuildFilterListAck(ctrl.TunnelType, fl.Commit, 0).Encode())
				_ = sock.SendTo(haap, ackGRE)
				e.updateStatus(func(s *StatusSnapshot) {
					s.FilterCommit = fl.Commit
					s.FilterCount = len(fl.Items)
					s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
				})
			}
		}
	case proto.MsgTearDown:
		code, _ := ctrl.Uint32Attr(proto.AttrError)
		e.log.Printf("HAAP sent Tunnel tear down on leg=%d error=%d (%s)", leg, code, proto.ErrorCodeName(code))
	}
}

func (e *Engine) keepaliveAndPrefixMonitor(ctx context.Context, lteSock *netdev.RawGRESocket, initialLTEIP netip.Addr, accept proto.SetupAcceptParams) error {
	interval := time.Duration(accept.ActiveHelloInterval) * time.Second
	if interval < 2*time.Second {
		interval = 10 * time.Second
	}
	helloTicker := time.NewTicker(interval)
	prefixTicker := time.NewTicker(2 * time.Second)
	defer helloTicker.Stop()
	defer prefixTicker.Stop()

	var dslReconnectRetryAt time.Time
	dslMissLimit := accept.HelloRetries / 2
	if dslMissLimit < 5 {
		dslMissLimit = 5
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-prefixTicker.C:
			curIP, err := netdev.GetGlobalIPv6(e.cfg.LTE.Interface)
			if err == nil && curIP != initialLTEIP {
				e.log.Printf("outer 5G IPv6 changed on %s (%s -> %s), tearing down session", e.cfg.LTE.Interface, initialLTEIP, curIP)
				return errors.New("outer 5G IPv6 prefix changed")
			}

			e.mu.RLock()
			wantDSL := e.cfg.Mode == config.ModeBonding && e.cfg.DSL.Enabled
			dslSock := e.dslSock
			dslIP := e.dslLocalIP
			draining := e.dslDrainSock != nil
			acceptCopy := e.acceptP
			e.mu.RUnlock()

			if wantDSL {
				if dslSock != nil && dslIP.IsValid() {
					curDSLIP, dslErr := netdev.GetGlobalIPv6(e.cfg.DSL.Interface)
					if dslErr != nil || curDSLIP != dslIP {
						e.log.Printf("outer DSL IPv6 changed/lost on %s (%s -> %v), restarting DSL leg", e.cfg.DSL.Interface, dslIP, curDSLIP)
						e.stopDSLLeg(false)
						dslReconnectRetryAt = time.Now().Add(3 * time.Second)
					}
				} else if dslSock == nil && !draining && time.Now().After(dslReconnectRetryAt) {
					if _, dslErr := netdev.GetGlobalIPv6(e.cfg.DSL.Interface); dslErr == nil {
						if err := e.startDSLLeg(ctx, acceptCopy); err != nil {
							e.log.Printf("DSL auto-reconnect failed: %v", err)
							e.updateStatus(func(s *StatusSnapshot) {
								s.DSL.Connected = false
								s.DSL.LastError = err.Error()
								s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
							})
							dslReconnectRetryAt = time.Now().Add(15 * time.Second)
						}
					} else {
						dslReconnectRetryAt = time.Now().Add(5 * time.Second)
					}
				}
			}
		case <-helloTicker.C:
			e.mu.RLock()
			pfx := e.haapPfx6
			key := e.bondingKey
			haap := e.haapData
			dslSock := e.dslSock
			e.mu.RUnlock()

			now := time.Now().UTC()
			e.lteHelloSent.Store(now.UnixNano())
			helloLTE := proto.EncodeGRE(proto.GREProtoTelekomCtrl, key, false, 0,
				proto.BuildHello(proto.TunnelTypeLTE, now, pfx).Encode())
			if err := lteSock.SendTo(haap, helloLTE); err != nil {
				return fmt.Errorf("send LTE Hello: %w", err)
			}
			if dslSock != nil {
				e.dslHelloSent.Store(now.UnixNano())
				helloDSL := proto.EncodeGRE(proto.GREProtoTelekomCtrl, key, false, 0,
					proto.BuildHello(e.cfg.DSL.TunnelType, now, pfx).Encode())
				_ = dslSock.SendTo(haap, helloDSL)
			}

			var tooManyMissed, dslMissedOut bool
			e.updateStatus(func(s *StatusSnapshot) {
				s.LTE.TxPackets = e.lteTxPkts.Load()
				s.LTE.TxBytes = e.lteTxBytes.Load()
				s.LTE.RxPackets = e.lteRxPkts.Load()
				s.LTE.RxBytes = e.lteRxBytes.Load()
				s.DSL.TxPackets = e.dslTxPkts.Load()
				s.DSL.TxBytes = e.dslTxBytes.Load()
				s.DSL.RxPackets = e.dslRxPkts.Load()
				s.DSL.RxBytes = e.dslRxBytes.Load()
				s.LTE.MissedHellos++
				if s.LTE.MissedHellos > accept.HelloRetries {
					tooManyMissed = true
				}
				if dslSock != nil {
					s.DSL.MissedHellos++
					if s.DSL.MissedHellos >= dslMissLimit {
						dslMissedOut = true
					}
				}
				s.UpdatedUTC = now.Format(time.RFC3339)
			})
			if tooManyMissed {
				return fmt.Errorf("exceeded %d missed LTE hellos", accept.HelloRetries)
			}
			if dslMissedOut {
				e.log.Printf("DSL leg missed %d hellos, failing over to 5G and scheduling reconnect", dslMissLimit)
				e.stopDSLLeg(false)
				dslReconnectRetryAt = time.Now().Add(15 * time.Second)
			}
		}
	}
}

func (e *Engine) tunReadLoop(ctx context.Context) {
	buf := make([]byte, 2048)
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := e.tun.ReadPacket(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		pkt := buf[:n]
		if n < 20 {
			continue
		}
		var etherType uint16
		switch pkt[0] >> 4 {
		case 4:
			etherType = proto.EtherTypeIPv4
		case 6:
			etherType = proto.EtherTypeIPv6
		default:
			continue
		}

		leg, ok := e.sched.SelectLeg(pkt)
		if !ok {
			continue
		}

		e.mu.RLock()
		key := e.bondingKey
		haap := e.haapData
		sock := e.lteSock
		if leg == bonding.LegDSL && e.dslSock != nil {
			sock = e.dslSock
		} else {
			leg = bonding.LegLTE
		}
		e.mu.RUnlock()
		if sock == nil || !haap.IsValid() {
			continue
		}

		seq := e.sched.NextSeq()
		grePkt := proto.EncodeGRE(etherType, key, true, seq, pkt)
		if err := sock.SendTo(haap, grePkt); err == nil {
			if leg == bonding.LegLTE {
				e.lteTxPkts.Add(1)
				e.lteTxBytes.Add(uint64(n))
			} else {
				e.dslTxPkts.Add(1)
				e.dslTxBytes.Add(uint64(n))
			}
		}
	}
}

func (e *Engine) reorderFlushLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if e.reorder != nil {
				e.reorder.FlushExpired()
			}
		}
	}
}

func (e *Engine) receiverPollLoop(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	poll := func() {
		st := netdev.PollReceiver(ctx, e.cfg.LTE.ReceiverHTTPURL)
		e.updateStatus(func(s *StatusSnapshot) {
			s.Receiver = &st
			s.UpdatedUTC = time.Now().UTC().Format(time.RFC3339)
		})
	}
	poll()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			poll()
		}
	}
}

func (e *Engine) teardownGracefully() {
	e.mu.RLock()
	key := e.bondingKey
	haap := e.haapData
	lte := e.lteSock
	dsl := e.dslSock
	e.mu.RUnlock()

	if dsl != nil && haap.IsValid() && key != 0 {
		td := proto.EncodeGRE(proto.GREProtoTelekomCtrl, key, false, 0, proto.BuildTearDown(e.cfg.DSL.TunnelType, 0).Encode())
		if err := dsl.SendTo(haap, td); err != nil {
			e.log.Printf("DSL Tunnel tear down send error: %v", err)
		} else {
			e.log.Printf("sent DSL Tunnel tear down -> %s", haap)
		}
	}
	if lte != nil && haap.IsValid() && key != 0 {
		td := proto.EncodeGRE(proto.GREProtoTelekomCtrl, key, false, 0, proto.BuildTearDown(proto.TunnelTypeLTE, 0).Encode())
		if err := lte.SendTo(haap, td); err != nil {
			e.log.Printf("LTE Tunnel tear down send error: %v", err)
		} else {
			e.log.Printf("sent LTE Tunnel tear down -> %s", haap)
		}
	}
}

func (e *Engine) waitForGlobalIPv6(ctx context.Context, iface string) (netip.Addr, error) {
	for {
		addr, err := netdev.GetGlobalIPv6(iface)
		if err == nil {
			return addr, nil
		}
		e.log.Printf("waiting for global IPv6 on %s (%v)...", iface, err)
		select {
		case <-ctx.Done():
			return netip.Addr{}, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (e *Engine) resolveBootstrapIP(ctx context.Context) (netip.Addr, error) {
	if e.cfg.HAAPBootstrapIP != "" {
		return netip.ParseAddr(e.cfg.HAAPBootstrapIP)
	}
	if e.cfg.HAAPBootstrapHost != "" {
		rCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupNetIP(rCtx, "ip6", e.cfg.HAAPBootstrapHost)
		if err == nil && len(ips) > 0 {
			return ips[0], nil
		}
		e.log.Printf("DNS lookup for %s failed (%v)", e.cfg.HAAPBootstrapHost, err)
	}
	return netip.Addr{}, errors.New("no HAAP bootstrap IPv6 available")
}

func (e *Engine) updateStatus(fn func(*StatusSnapshot)) {
	if e.status != nil {
		e.status.update(fn)
	}
}

func randomUint32() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}
