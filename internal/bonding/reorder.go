package bonding

import (
	"sync"
	"time"
)

type slot struct {
	occupied bool
	seq      uint32
	data     []byte
}

// ReorderBuffer reorders incoming GRE data packets across heterogeneous DSL & LTE paths.
type ReorderBuffer struct {
	mu          sync.Mutex
	window      uint32
	timeout     time.Duration
	slots       []slot
	initialized bool
	nextSeq     uint32
	lastAdvance time.Time
	deliver     func([]byte)
	nowFn       func() time.Time
}

// NewReorderBuffer creates a fixed-window sequence reorder buffer.
func NewReorderBuffer(window int, timeout time.Duration, deliver func([]byte)) *ReorderBuffer {
	if window < 16 {
		window = 256
	}
	if timeout <= 0 {
		timeout = 40 * time.Millisecond
	}
	return &ReorderBuffer{
		window:  uint32(window),
		timeout: timeout,
		slots:   make([]slot, window),
		deliver: deliver,
		nowFn:   time.Now,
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

// Reset clears buffered packets and resets expected sequence state on new bonding key.
func (rb *ReorderBuffer) Reset() {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	for i := range rb.slots {
		rb.slots[i].occupied = false
		rb.slots[i].seq = 0
		rb.slots[i].data = rb.slots[i].data[:0]
	}
	rb.initialized = false
	rb.nextSeq = 0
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
		rb.deliver(pkt)
		return
	}

	diff := int32(seq - rb.nextSeq)
	if diff < 0 {
		// Late/duplicate packet behind expected window; drop duplicate or deliver if very old gap?
		// Dropping stale packets prevents TCP spurious retransmits; if jump is huge (> window*4), resync.
		if -diff > int32(rb.window*4) {
			rb.flushAllLocked()
			rb.nextSeq = seq + 1
			rb.lastAdvance = now
			rb.deliver(pkt)
		}
		return
	}

	if diff == 0 {
		rb.deliver(pkt)
		rb.nextSeq++
		rb.lastAdvance = now
		rb.drainContiguousLocked()
		return
	}

	if uint32(diff) >= rb.window {
		// Window overflow: advance past the oldest gap so buffer never stalls.
		target := seq - rb.window + 1
		rb.advanceToLocked(target)
		rb.lastAdvance = now
	}

	idx := seq % rb.window
	rb.slots[idx].data = append(rb.slots[idx].data[:0], pkt...)
	rb.slots[idx].occupied = true
	rb.slots[idx].seq = seq
}

// FlushExpired releases packets stalled behind a lost gap older than timeout.
func (rb *ReorderBuffer) FlushExpired() {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	if !rb.initialized {
		return
	}
	now := rb.nowFn()
	if now.Sub(rb.lastAdvance) < rb.timeout {
		return
	}
	// Find lowest occupied seq ahead of nextSeq and skip the missing gap.
	var bestSeq uint32
	found := false
	for _, sl := range rb.slots {
		if !sl.occupied {
			continue
		}
		if !found || int32(sl.seq-bestSeq) < 0 {
			bestSeq = sl.seq
			found = true
		}
	}
	if !found {
		return
	}
	rb.advanceToLocked(bestSeq)
	rb.drainContiguousLocked()
	rb.lastAdvance = now
}

func (rb *ReorderBuffer) drainContiguousLocked() {
	for {
		idx := rb.nextSeq % rb.window
		sl := &rb.slots[idx]
		if !sl.occupied || sl.seq != rb.nextSeq {
			break
		}
		rb.deliver(sl.data)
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
			rb.deliver(sl.data)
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
			rb.deliver(sl.data)
			sl.occupied = false
			sl.seq = 0
			sl.data = sl.data[:0]
		}
	}
}
