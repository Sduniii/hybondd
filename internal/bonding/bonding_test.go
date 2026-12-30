package bonding

import (
	"net/netip"
	"testing"
	"time"

	"telekom-hybrid/hybondd/internal/proto"
)

func TestSchedulerOverflowAndFailover(t *testing.T) {
	now := time.Unix(1000, 0)
	s := NewScheduler(1000) // 125 KB/s -> burst ~6250 bytes
	s.nowFn = func() time.Time { return now }
	s.SetLegState(true, true)

	pkt := make([]byte, 1400)
	pkt[0] = 0x45

	dslCount, lteCount := 0, 0
	for i := 0; i < 10; i++ {
		leg, ok := s.SelectLeg(pkt)
		if !ok {
			t.Fatal("expected valid leg")
		}
		if leg == LegDSL {
			dslCount++
		} else {
			lteCount++
		}
	}
	if dslCount == 0 || lteCount == 0 {
		t.Fatalf("expected split across DSL (%d) and LTE (%d)", dslCount, lteCount)
	}

	// DSL failure -> immediate failover to LTE.
	s.SetLegState(false, true)
	leg, ok := s.SelectLeg(pkt)
	if !ok || leg != LegLTE {
		t.Fatalf("expected LTE failover, got leg=%d ok=%v", leg, ok)
	}

	// Bypass rule (DSCP 46 -> DSL even when bucket empty).
	s.SetLegState(true, true)
	s.UpdateFilterList(&proto.FilterList{
		Items: []proto.FilterItem{{Type: proto.FilterTypeDSCP, Enabled: 1, Value: "46"}},
	})
	pkt[1] = 46 << 2
	leg, ok = s.SelectLeg(pkt)
	if !ok || leg != LegDSL {
		t.Fatalf("expected bypass DSCP 46 on DSL, got %d", leg)
	}
	_ = netip.Prefix{}
}

func TestReorderBufferOutOfOrderAndWraparound(t *testing.T) {
	now := time.Unix(2000, 0)
	var out []byte
	rb := NewReorderBuffer(32, 40*time.Millisecond, func(b []byte) {
		out = append(out, b[0])
	})
	rb.nowFn = func() time.Time { return now }

	// Start near uint32 wraparound.
	rb.Push(0xFFFFFFFE, []byte{1})
	rb.Push(0x00000001, []byte{4})
	rb.Push(0x00000000, []byte{3})
	rb.Push(0xFFFFFFFF, []byte{2})

	if string(out) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("unexpected reordered output across wraparound: %v", out)
	}
}

func TestReorderBufferTimeoutFlushOnLoss(t *testing.T) {
	now := time.Unix(3000, 0)
	var out []byte
	rb := NewReorderBuffer(32, 40*time.Millisecond, func(b []byte) {
		out = append(out, b[0])
	})
	rb.nowFn = func() time.Time { return now }

	rb.Push(10, []byte{10})
	// Seq 11 is lost.
	rb.Push(12, []byte{12})
	rb.Push(13, []byte{13})
	if len(out) != 1 {
		t.Fatalf("expected only seq 10 delivered before timeout, got %v", out)
	}

	now = now.Add(50 * time.Millisecond)
	rb.FlushExpired()
	if string(out) != string([]byte{10, 12, 13}) {
		t.Fatalf("expected gap flush to deliver [10,12,13], got %v", out)
	}
}

func TestSchedulerUpdateRateAndReorderSetTimeout(t *testing.T) {
	now := time.Unix(4000, 0)
	s := NewScheduler(40000)
	s.nowFn = func() time.Time { return now }
	s.UpdateRate(12000, 25) // 1.5 MB/s, 25ms -> 37500 B burst
	if s.rateBps != 1500000 || s.maxBurst != 37500 {
		t.Fatalf("unexpected rate/burst: rateBps=%v maxBurst=%v", s.rateBps, s.maxBurst)
	}
	s.UpdateRate(1000, 5) // clamped min 15ms -> 1875 < 3000 -> floor 3000
	if s.maxBurst != 3000 || s.tokens > s.maxBurst {
		t.Fatalf("unexpected clamped floor: maxBurst=%v tokens=%v", s.maxBurst, s.tokens)
	}

	var out []byte
	rb := NewReorderBuffer(32, 40*time.Millisecond, func(b []byte) {
		out = append(out, b[0])
	})
	rb.nowFn = func() time.Time { return now }
	rb.SetTimeout(60 * time.Millisecond)
	rb.Push(1, []byte{1})
	rb.Push(3, []byte{3})

	now = now.Add(50 * time.Millisecond)
	rb.FlushExpired()
	if len(out) != 1 {
		t.Fatalf("expected gap retained at 50ms < 60ms, got %v", out)
	}
	now = now.Add(15 * time.Millisecond)
	rb.FlushExpired()
	if string(out) != string([]byte{1, 3}) {
		t.Fatalf("expected gap flushed at 65ms >= 60ms, got %v", out)
	}
}

func TestReorderBufferZeroAllocReuse(t *testing.T) {
	now := time.Unix(5000, 0)
	delivered := 0
	rb := NewReorderBuffer(16, 40*time.Millisecond, func(b []byte) {
		if len(b) > 0 {
			delivered++
		}
	})
	rb.nowFn = func() time.Time { return now }

	pkt := make([]byte, 128)
	// Initialize expected sequence with packet 0, then warm all 16 ring slots via out-of-order batches.
	rb.Push(0, pkt)
	for round := 0; round < 4; round++ {
		base := uint32(1 + round*16)
		for i := 1; i < 16; i++ {
			pkt[0] = byte(base) + byte(i)
			rb.Push(base+uint32(i), pkt)
		}
		pkt[0] = byte(base)
		rb.Push(base, pkt)
	}
	if delivered != 65 {
		t.Fatalf("expected 65 delivered packets, got %d", delivered)
	}

	// Steady-state out-of-order Push should incur 0 allocations once slot backing slices exist.
	allocs := testing.AllocsPerRun(50, func() {
		rb.Push(66, pkt)
		rb.Push(65, pkt)
		rb.Push(68, pkt)
		rb.Push(67, pkt)
	})
	if allocs > 0 {
		t.Fatalf("expected 0 allocs during steady-state reorder slot reuse, got %v", allocs)
	}
}

func TestSchedulerUpstreamPolicy5GFirst(t *testing.T) {
	now := time.Unix(6000, 0)
	s := NewScheduler(40000)
	s.nowFn = func() time.Time { return now }
	s.SetLegState(true, true)

	pkt := make([]byte, 1400)
	pkt[0] = 0x45

	// Default dsl-first sends initial packet via DSL.
	leg, ok := s.SelectLeg(pkt)
	if !ok || leg != LegDSL {
		t.Fatalf("expected dsl-first default to choose LegDSL, got %d ok=%v", leg, ok)
	}

	// Switch to 5g-first: bulk upload traffic (> 128 B) goes straight to LTE even
	// with full DSL token bucket, while tiny latency-sensitive packets (<= 128 B,
	// e.g. TCP ACKs / ICMP probes) stay on DSL when available.
	s.SetUpstreamPolicy(Policy5GFirst)
	if got := s.UpstreamPolicy(); got != Policy5GFirst {
		t.Fatalf("expected policy %q, got %q", Policy5GFirst, got)
	}
	for i := 0; i < 5; i++ {
		leg, ok = s.SelectLeg(pkt)
		if !ok || leg != LegLTE {
			t.Fatalf("expected 5g-first bulk packet to choose LegLTE, got %d ok=%v", leg, ok)
		}
	}
	ackPkt := make([]byte, 64)
	ackPkt[0] = 0x45
	leg, ok = s.SelectLeg(ackPkt)
	if !ok || leg != LegDSL {
		t.Fatalf("expected 5g-first small packet (<= 128 B) to choose LegDSL, got %d ok=%v", leg, ok)
	}

	// DSL failure under 5g-first fails even small packets over cleanly to LTE.
	s.SetLegState(false, true)
	leg, ok = s.SelectLeg(ackPkt)
	if !ok || leg != LegLTE {
		t.Fatalf("expected small packet failover to LegLTE when DSL is down, got %d ok=%v", leg, ok)
	}
	s.SetLegState(true, true)

	// Bypass rules (DSCP 46) must still honor DSL when DSL is up.
	s.UpdateFilterList(&proto.FilterList{
		Items: []proto.FilterItem{{Type: proto.FilterTypeDSCP, Enabled: 1, Value: "46"}},
	})
	pkt[1] = 46 << 2
	leg, ok = s.SelectLeg(pkt)
	if !ok || leg != LegDSL {
		t.Fatalf("expected bypass DSCP 46 on LegDSL even under 5g-first, got %d ok=%v", leg, ok)
	}

	// Failover to DSL if LTE drops under 5g-first.
	pkt[1] = 0
	s.SetLegState(true, false)
	leg, ok = s.SelectLeg(pkt)
	if !ok || leg != LegDSL {
		t.Fatalf("expected fallback to LegDSL when LTE is down, got %d ok=%v", leg, ok)
	}

	// Restore both legs and switch back to dsl-first.
	s.SetLegState(true, true)
	s.SetUpstreamPolicy(PolicyDSLFirst)
	leg, ok = s.SelectLeg(pkt)
	if !ok || leg != LegDSL {
		t.Fatalf("expected LegDSL after switching back to dsl-first, got %d ok=%v", leg, ok)
	}
}

func TestReorderBufferLateDeliveryAndDuplicateDeduplication(t *testing.T) {
	now := time.Unix(7000, 0)
	var out []byte
	rb := NewReorderBuffer(32, 40*time.Millisecond, func(b []byte) {
		out = append(out, b[0])
	})
	rb.nowFn = func() time.Time { return now }

	rb.Push(1, []byte{1})
	// Duplicate of in-order delivered seq 1 must be dropped.
	rb.Push(1, []byte{1})

	// Seq 2 delayed past 40ms timeout while seq 3 & 4 arrive.
	rb.Push(3, []byte{3})
	rb.Push(4, []byte{4})
	now = now.Add(50 * time.Millisecond)
	rb.FlushExpired()
	if string(out) != string([]byte{1, 3, 4}) {
		t.Fatalf("expected [1,3,4] after timeout skip, got %v", out)
	}

	// Late seq 2 finally arrives: should be delivered once (not dropped), and duplicate dropped.
	rb.Push(2, []byte{2})
	rb.Push(2, []byte{2})
	rb.Push(3, []byte{3})
	if string(out) != string([]byte{1, 3, 4, 2}) {
		t.Fatalf("expected late seq 2 delivered once without duplicates, got %v", out)
	}

	st := rb.Stats()
	if st.Delivered != 4 || st.Reordered != 2 || st.TimeoutSkips != 1 || st.LateDelivered != 1 || st.DroppedDuplicate != 3 || st.MaxSkew != 2 {
		t.Fatalf("unexpected ReorderStats: %+v", st)
	}
	if st.Window != 32 || st.TimeoutMs != 40 {
		t.Fatalf("unexpected ReorderStats config: %+v", st)
	}
}

func TestReorderBufferCascadingLossBoundedDelay(t *testing.T) {
	now := time.Unix(8000, 0)
	var out []byte
	rb := NewReorderBuffer(64, 50*time.Millisecond, func(b []byte) {
		out = append(out, b[0])
	})
	rb.nowFn = func() time.Time { return now }

	rb.Push(1, []byte{1})
	// Drop 10 alternating packets (2, 4, ..., 20) while pushing 3, 5, ..., 21 at t=1..10ms.
	for i := 1; i <= 10; i++ {
		now = now.Add(time.Millisecond)
		seq := uint32(1 + i*2)
		rb.Push(seq, []byte{byte(seq)})
	}
	if len(out) != 1 {
		t.Fatalf("expected only seq 1 delivered before timeout, got %v", out)
	}

	// One FlushExpired() at t=60ms (>= 50ms after the last arrival) must drain ALL 10 gaps
	// in a single pass with bounded delay <= 60ms rather than 10 * 50ms = 500ms.
	now = time.Unix(8000, 0).Add(60 * time.Millisecond)
	rb.FlushExpired()

	expected := []byte{1, 3, 5, 7, 9, 11, 13, 15, 17, 19, 21}
	if string(out) != string(expected) {
		t.Fatalf("expected all 11 packets flushed in one pass %v, got %v", expected, out)
	}
	st := rb.Stats()
	if st.TimeoutSkips != 10 {
		t.Fatalf("expected TimeoutSkips == 10, got %+v", st)
	}
}
