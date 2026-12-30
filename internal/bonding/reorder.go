package bonding

import (
	"sync"
	"time"
)

type slot struct {
	occupied  bool
	seq       uint32
	arrivedAt time.Time
	data      []byte
}

// ReorderStats exposes live ReorderBuffer packet accounting and jitter metrics.
type ReorderStats struct {
	Delivered        uint64 `json:"delivered"`
	Reordered        uint64 `json:"reordered"`
	TimeoutSkips     uint64 `json:"timeout_skips"`
	WindowOverflows  uint64 `json:"window_overflows"`
	LateDelivered    uint64 `json:"late_delivered"`
	DroppedDuplicate uint64 `json:"dropped_duplicate"`
	MaxSkew          uint32 `json:"max_skew"`
	Window           uint32 `json:"window"`
	TimeoutMs        int64  `json:"timeout_ms"`
}

// ReorderBuffer reorders incoming GRE data packets across heterogeneous DSL & LTE paths.
type ReorderBuffer struct {
	mu          sync.Mutex
	window      uint32
	timeout     time.Duration
	slots       []slot
	seenSeq     []uint32
	seenValid   []bool
	initialized bool
	nextSeq     uint32
	lastAdvance time.Time
	stats       ReorderStats
	deliver     func([]byte)
	nowFn       func() time.Time
}

// NewReorderBuffer creates a fixed-window sequence reorder buffer.
func NewReorderBuffer(window int, timeout time.Duration, deliver func([]byte)) *ReorderBuffer {
	if window < 16 {
		window = 256
	}
	if timeout <= 0 {
		timeout = 50 * time.Millisecond
	}
	seenLen := window * 2
	return &ReorderBuffer{
		window:    uint32(window),
		timeout:   timeout,
		slots:     make([]slot, window),
		seenSeq:   make([]uint32, seenLen),
		seenValid: make([]bool, seenLen),
		deliver:   deliver,
		nowFn:     time.Now,
	}
}

// SetTimeout updates the reordering timeout (typically from HAAP MaxReorderTimeMs).
func (rb *ReorderBuffer) SetTimeout(d time.Duration) {
	if d <= 0 {
		return
	}
	rb.mu.Lock()
	rb.timeout = d
	rb.mu.Unlock()
}

// Stats returns a thread-safe snapshot of reorder buffer counters and configuration.
func (rb *ReorderBuffer) Stats() ReorderStats {
	rb.mu.Lock()
	st := rb.stats
	st.Window = rb.window
	st.TimeoutMs = rb.timeout.Milliseconds()
	rb.mu.Unlock()
	return st
}

// Reset clears buffered packets and resets expected sequence state on new bonding key.
func (rb *ReorderBuffer) Reset() {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	for i := range rb.slots {
		rb.slots[i].occupied = false
		rb.slots[i].seq = 0
		rb.slots[i].arrivedAt = time.Time{}
		rb.slots[i].data = rb.slots[i].data[:0]
	}
	clear(rb.seenValid)
	rb.initialized = false
	rb.nextSeq = 0
}

func (rb *ReorderBuffer) markDeliveredLocked(seq uint32) {
	idx := seq % uint32(len(rb.seenSeq))
	rb.seenSeq[idx] = seq
	rb.seenValid[idx] = true
}

func (rb *ReorderBuffer) wasDeliveredLocked(seq uint32) bool {
	idx := seq % uint32(len(rb.seenSeq))
	return rb.seenValid[idx] && rb.seenSeq[idx] == seq
}

func (rb *ReorderBuffer) deliverLocked(seq uint32, pkt []byte) {
	rb.markDeliveredLocked(seq)
	rb.stats.Delivered++
	rb.deliver(pkt)
}

// Push inserts a packet with GRE sequence number seq and delivers contiguous frames.
func (rb *ReorderBuffer) Push(seq uint32, pkt []byte) {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	now := rb.nowFn()
	if !rb.initialized {
		rb.initialized = true
		rb.nextSeq = seq + 1
		rb.lastAdvance = now
		rb.deliverLocked(seq, pkt)
		return
	}

	diff := int32(seq - rb.nextSeq)
	if diff < 0 {
		// Huge sequence jump (> window*4) indicates a peer reset: flush and resync.
		if -diff > int32(rb.window*4) {
			rb.flushAllLocked()
			clear(rb.seenValid)
			rb.nextSeq = seq + 1
			rb.lastAdvance = now
			rb.deliverLocked(seq, pkt)
			return
		}
		// Packet arrived late after a timeout skip: deliver once if not yet seen,
		// preventing unnecessary TCP packet loss under 5G jitter.
		if -diff <= int32(rb.window) {
			if rb.wasDeliveredLocked(seq) {
				rb.stats.DroppedDuplicate++
				return
			}
			rb.stats.LateDelivered++
			rb.deliverLocked(seq, pkt)
			return
		}
		rb.stats.DroppedDuplicate++
		return
	}

	if diff == 0 {
		rb.deliverLocked(seq, pkt)
		rb.nextSeq++
		rb.lastAdvance = now
		rb.drainContiguousLocked()
		return
	}

	if uint32(diff) > rb.stats.MaxSkew {
		rb.stats.MaxSkew = uint32(diff)
	}
	rb.stats.Reordered++

	if uint32(diff) >= rb.window {
		// Window overflow: advance past the oldest gap so buffer never stalls.
		rb.stats.WindowOverflows++
		target := seq - rb.window + 1
		rb.advanceToLocked(target)
		rb.lastAdvance = now
	}

	idx := seq % rb.window
	if rb.slots[idx].occupied && rb.slots[idx].seq == seq {
		rb.stats.DroppedDuplicate++
		return
	}
	rb.slots[idx].data = append(rb.slots[idx].data[:0], pkt...)
	rb.slots[idx].occupied = true
	rb.slots[idx].seq = seq
	rb.slots[idx].arrivedAt = now
}

// FlushExpired releases all packets stalled behind lost gaps older than timeout.
func (rb *ReorderBuffer) FlushExpired() {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	if !rb.initialized {
		return
	}
	now := rb.nowFn()
	for {
		var bestSeq uint32
		var bestArrived time.Time
		found := false
		for _, sl := range rb.slots {
			if !sl.occupied {
				continue
			}
			if !found || int32(sl.seq-bestSeq) < 0 {
				bestSeq = sl.seq
				bestArrived = sl.arrivedAt
				found = true
			}
		}
		if !found || now.Sub(bestArrived) < rb.timeout {
			return
		}
		rb.stats.TimeoutSkips++
		rb.advanceToLocked(bestSeq)
		rb.drainContiguousLocked()
		rb.lastAdvance = now
	}
}

func (rb *ReorderBuffer) drainContiguousLocked() {
	for {
		idx := rb.nextSeq % rb.window
		sl := &rb.slots[idx]
		if !sl.occupied || sl.seq != rb.nextSeq {
			break
		}
		rb.deliverLocked(sl.seq, sl.data)
		sl.occupied = false
		sl.seq = 0
		sl.data = sl.data[:0]
		rb.nextSeq++
	}
}

func (rb *ReorderBuffer) advanceToLocked(target uint32) {
	for int32(target-rb.nextSeq) > 0 {
		idx := rb.nextSeq % rb.window
		sl := &rb.slots[idx]
		if sl.occupied && sl.seq == rb.nextSeq {
			rb.deliverLocked(sl.seq, sl.data)
			sl.occupied = false
			sl.seq = 0
			sl.data = sl.data[:0]
		}
		rb.nextSeq++
	}
}

func (rb *ReorderBuffer) flushAllLocked() {
	for i := range rb.slots {
		sl := &rb.slots[i]
		if sl.occupied {
			rb.deliverLocked(sl.seq, sl.data)
			sl.occupied = false
			sl.seq = 0
			sl.data = sl.data[:0]
		}
	}
}
