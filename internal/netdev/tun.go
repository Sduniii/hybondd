package netdev

import (
	"fmt"
	"net/netip"
	"sync"
)

// TunDevice represents a cross-platform L3 TUN device carrying IPv4 and IPv6 packets.
type TunDevice interface {
	Name() string
	ReadPacket(buf []byte) (int, error)
	WritePacket(pkt []byte) error
	ConfigureIPv4(ip, mask, peer netip.Addr) error
	ConfigurePrefix6(pfx netip.Prefix) error
	Close() error
}

// MemoryTun is an in-memory TunDevice useful for unit tests.
type MemoryTun struct {
	name string
	mu   sync.Mutex
	inCh chan []byte
	out  [][]byte
}

func NewMemoryTun(name string) *MemoryTun {
	return &MemoryTun{name: name, inCh: make(chan []byte, 64)}
}

func (m *MemoryTun) Name() string { return m.name }

func (m *MemoryTun) ReadPacket(buf []byte) (int, error) {
	pkt, ok := <-m.inCh
	if !ok {
		return 0, fmt.Errorf("closed")
	}
	n := copy(buf, pkt)
	return n, nil
}

func (m *MemoryTun) WritePacket(pkt []byte) error {
	m.mu.Lock()
	cp := make([]byte, len(pkt))
	copy(cp, pkt)
	m.out = append(m.out, cp)
	m.mu.Unlock()
	return nil
}

func (m *MemoryTun) ConfigureIPv4(_, _, _ netip.Addr) error { return nil }
func (m *MemoryTun) ConfigurePrefix6(_ netip.Prefix) error  { return nil }
func (m *MemoryTun) Close() error {
	close(m.inCh)
	return nil
}
