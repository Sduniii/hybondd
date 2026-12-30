package bonding

import (
	"encoding/binary"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"telekom-hybrid/hybondd/internal/proto"
)

// Leg identifies the outgoing physical/tunnel leg.
type Leg uint8

const (
	LegLTE Leg = iota
	LegDSL
)

const (
	PolicyDSLFirst = "dsl-first"
	Policy5GFirst  = "5g-first"
)

// BypassRule holds parsed matching criteria from HAAP AttrFilterList.
type BypassRule struct {
	Type  uint16
	DSCP  uint8
	Net   netip.Prefix
	Port  uint16
	HasIP bool
}

// Scheduler assigns monotonic GRE sequence numbers and routes TX packets across DSL & LTE.
type Scheduler struct {
	seq      atomic.Uint32
	mu       sync.Mutex
	policy   string
	tokens   float64
	maxBurst float64
	rateBps  float64
	lastRef  time.Time
	dslUp    bool
	lteUp    bool
	rules    []BypassRule
	nowFn    func() time.Time
}

// NewScheduler creates a TX scheduler. cirUpKbps <= 0 disables token-bucket DSL preference.
func NewScheduler(cirUpKbps int) *Scheduler {
	bps := float64(cirUpKbps) * 1000.0 / 8.0
	burst := bps * 0.05 // 50 ms burst allowance
	if burst < 3000 && bps > 0 {
		burst = 3000
	}
	now := time.Now()
	return &Scheduler{
		policy:   PolicyDSLFirst,
		tokens:   burst,
		maxBurst: burst,
		rateBps:  bps,
		lastRef:  now,
		nowFn:    time.Now,
	}
}

// SetUpstreamPolicy switches TX preference between dsl-first (CIR overflow) and 5g-first.
func (s *Scheduler) SetUpstreamPolicy(policy string) {
	if policy != Policy5GFirst {
		policy = PolicyDSLFirst
	}
	s.mu.Lock()
	s.policy = policy
	s.mu.Unlock()
}

// UpstreamPolicy returns the configured TX preference.
func (s *Scheduler) UpstreamPolicy() string {
	s.mu.Lock()
	p := s.policy
	s.mu.Unlock()
	return p
}

// SetLegState updates availability of DSL and LTE tunnel legs.
func (s *Scheduler) SetLegState(dslUp, lteUp bool) {
	s.mu.Lock()
	s.dslUp = dslUp
	s.lteUp = lteUp
	s.mu.Unlock()
}

// UpdateRate dynamically updates DSL upstream CIR and burst tolerance from HAAP SetupAccept.
func (s *Scheduler) UpdateRate(cirUpKbps, burstMs uint32) {
	if cirUpKbps == 0 {
		return
	}
	bps := float64(cirUpKbps) * 1000.0 / 8.0
	if burstMs == 0 {
		burstMs = 50
	} else if burstMs < 15 {
		burstMs = 15
	} else if burstMs > 200 {
		burstMs = 200
	}
	burst := bps * (float64(burstMs) / 1000.0)
	if burst < 3000 {
		burst = 3000
	}

	s.mu.Lock()
	s.rateBps = bps
	s.maxBurst = burst
	if s.tokens > s.maxBurst {
		s.tokens = s.maxBurst
	}
	s.mu.Unlock()
}

// UpdateFilterList compiles enabled AttrFilterList items into fast match rules.
func (s *Scheduler) UpdateFilterList(fl *proto.FilterList) {
	var compiled []BypassRule
	if fl != nil {
		for _, item := range fl.Items {
			if item.Enabled == 0 {
				continue
			}
			switch item.Type {
			case proto.FilterTypeDSCP:
				var d int
				for _, ch := range item.Value {
					if ch >= '0' && ch <= '9' {
						d = d*10 + int(ch-'0')
					}
				}
				if d >= 0 && d <= 63 {
					compiled = append(compiled, BypassRule{Type: item.Type, DSCP: uint8(d)})
				}
			case proto.FilterTypeDstIP:
				if pfx, err := netip.ParsePrefix(item.Value); err == nil {
					compiled = append(compiled, BypassRule{Type: item.Type, Net: pfx, HasIP: true})
				}
			case proto.FilterTypeDstIPPort:
				// Format e.g. "46.29.100.40/32:44300"
				for i := len(item.Value) - 1; i >= 0; i-- {
					if item.Value[i] == ':' {
						if pfx, err := netip.ParsePrefix(item.Value[:i]); err == nil {
							var port int
							for _, ch := range item.Value[i+1:] {
								if ch >= '0' && ch <= '9' {
									port = port*10 + int(ch-'0')
								}
							}
							if port > 0 && port <= 65535 {
								compiled = append(compiled, BypassRule{Type: item.Type, Net: pfx, Port: uint16(port), HasIP: true})
							}
						}
						break
					}
				}
			}
		}
	}
	s.mu.Lock()
	s.rules = compiled
	s.mu.Unlock()
}

// NextSeq returns the next monotonic 32-bit GRE sequence number (starting at 0).
func (s *Scheduler) NextSeq() uint32 {
	return s.seq.Add(1) - 1
}

// SelectLeg chooses DSL or LTE for an outgoing IP packet using bypass rules + CIR token bucket.
func (s *Scheduler) SelectLeg(pkt []byte) (Leg, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.dslUp && !s.lteUp {
		return LegLTE, false
	}
	if !s.dslUp {
		return LegLTE, true
	}
	if !s.lteUp {
		return LegDSL, true
	}
	if matchesBypassLocked(s.rules, pkt) {
		return LegDSL, true
	}
	if s.policy == Policy5GFirst {
		// Keep tiny latency-sensitive packets (TCP ACKs, ICMP/dpinger, DNS <= 128 B)
		// on the low-latency DSL leg so 5G uplink bufferbloat never chokes downloads
		// or gateway monitoring; route bulk upload packets (> 128 B) via 5G.
		if len(pkt) <= 128 {
			return LegDSL, true
		}
		return LegLTE, true
	}
	if s.rateBps <= 0 {
		return LegLTE, true
	}

	now := s.nowFn()
	elapsed := now.Sub(s.lastRef).Seconds()
	if elapsed > 0 {
		s.tokens += elapsed * s.rateBps
		if s.tokens > s.maxBurst {
			s.tokens = s.maxBurst
		}
		s.lastRef = now
	}
	cost := float64(len(pkt))
	if s.tokens >= cost {
		s.tokens -= cost
		return LegDSL, true
	}
	return LegLTE, true
}

func matchesBypassLocked(rules []BypassRule, pkt []byte) bool {
	if len(rules) == 0 || len(pkt) < 20 {
		return false
	}
	ver := pkt[0] >> 4
	if ver == 4 {
		dscp := pkt[1] >> 2
		dst := netip.AddrFrom4([4]byte(pkt[16:20]))
		var dstPort uint16
		ihl := int(pkt[0]&0x0F) * 4
		if (pkt[9] == 6 || pkt[9] == 17) && len(pkt) >= ihl+4 {
			dstPort = binary.BigEndian.Uint16(pkt[ihl+2 : ihl+4])
		}
		for _, r := range rules {
			switch r.Type {
			case proto.FilterTypeDSCP:
				if dscp == r.DSCP {
					return true
				}
			case proto.FilterTypeDstIP:
				if r.HasIP && r.Net.Contains(dst) {
					return true
				}
			case proto.FilterTypeDstIPPort:
				if r.HasIP && r.Net.Contains(dst) && dstPort == r.Port {
					return true
				}
			}
		}
	} else if ver == 6 && len(pkt) >= 40 {
		tc := ((pkt[0] & 0x0F) << 4) | (pkt[1] >> 4)
		dscp := tc >> 2
		for _, r := range rules {
			if r.Type == proto.FilterTypeDSCP && dscp == r.DSCP {
				return true
			}
		}
	}
	return false
}
