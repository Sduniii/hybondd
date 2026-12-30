package engine

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"telekom-hybrid/hybondd/internal/bonding"
	"telekom-hybrid/hybondd/internal/netdev"
)

// LegStatus summarizes one GRE leg's control & data counters.
type LegStatus struct {
	Enabled      bool   `json:"enabled"`
	Connected    bool   `json:"connected"`
	Interface    string `json:"interface"`
	LocalIPv6    string `json:"local_ipv6,omitempty"`
	RemoteIPv6   string `json:"remote_ipv6,omitempty"`
	TunnelType   uint8  `json:"tunnel_type"`
	LastHelloUTC string `json:"last_hello_utc,omitempty"`
	LastRTTMs    int64  `json:"last_rtt_ms,omitempty"`
	MissedHellos uint32 `json:"missed_hellos"`
	TxPackets    uint64 `json:"tx_packets"`
	TxBytes      uint64 `json:"tx_bytes"`
	RxPackets    uint64 `json:"rx_packets"`
	RxBytes      uint64 `json:"rx_bytes"`
	LastError    string `json:"last_error,omitempty"`
}

// StatusSnapshot is served over the Unix status socket.
type StatusSnapshot struct {
	Version         string                 `json:"version"`
	State           string                 `json:"state"`
	Mode            string                 `json:"mode"`
	UpstreamPolicy  string                 `json:"upstream_policy,omitempty"`
	TunInterface    string                 `json:"tun_interface"`
	SessionID       uint32                 `json:"session_id"`
	BondingKeyHex   string                 `json:"bonding_key,omitempty"`
	HAAPBootstrap   string                 `json:"haap_bootstrap,omitempty"`
	HAAPDataNode    string                 `json:"haap_data_node,omitempty"`
	AssignedIPv4    string                 `json:"assigned_ipv4,omitempty"`
	AssignedPrefix6 string                 `json:"assigned_prefix6,omitempty"`
	FilterCommit    uint32                 `json:"filter_commit,omitempty"`
	FilterCount     int                    `json:"filter_count"`
	LTE             LegStatus              `json:"lte"`
	DSL             LegStatus              `json:"dsl"`
	Reorder         *bonding.ReorderStats  `json:"reorder,omitempty"`
	Receiver        *netdev.ReceiverStatus `json:"receiver,omitempty"`
	UpdatedUTC      string                 `json:"updated_utc"`
}

type statusServer struct {
	path      string
	listener  net.Listener
	mu        sync.RWMutex
	snap      StatusSnapshot
	refreshFn func(*StatusSnapshot)
	cmdFn     func(string) (any, error)
}

func newStatusServer(path string, initial StatusSnapshot) (*statusServer, error) {
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0660)
	s := &statusServer{
		path:     path,
		listener: ln,
		snap:     initial,
	}
	go s.serve()
	return s, nil
}

func (s *statusServer) setRefresh(fn func(*StatusSnapshot)) {
	s.mu.Lock()
	s.refreshFn = fn
	s.mu.Unlock()
}

func (s *statusServer) setCommandHandler(fn func(string) (any, error)) {
	s.mu.Lock()
	s.cmdFn = fn
	s.mu.Unlock()
}

func (s *statusServer) update(fn func(*StatusSnapshot)) {
	s.mu.Lock()
	fn(&s.snap)
	s.mu.Unlock()
}

func (s *statusServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *statusServer) handleConn(conn net.Conn) {
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
	r := bufio.NewReaderSize(conn, 256)
	line, _ := r.ReadString('\n')
	_ = conn.SetReadDeadline(time.Time{})
	cmd := strings.TrimSpace(line)

	if cmd == "" || cmd == "status" {
		s.mu.Lock()
		if s.refreshFn != nil {
			s.refreshFn(&s.snap)
		}
		data, _ := json.MarshalIndent(s.snap, "", "  ")
		s.mu.Unlock()
		_, _ = conn.Write(append(data, '\n'))
		return
	}

	s.mu.RLock()
	handler := s.cmdFn
	s.mu.RUnlock()

	if handler == nil {
		data, _ := json.Marshal(map[string]any{"ok": false, "error": "control handler unavailable"})
		_, _ = conn.Write(append(data, '\n'))
		return
	}

	res, err := handler(cmd)
	if err != nil {
		data, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		_, _ = conn.Write(append(data, '\n'))
		return
	}
	data, _ := json.Marshal(res)
	_, _ = conn.Write(append(data, '\n'))
}

func (s *statusServer) close() {
	if s.listener != nil {
		_ = s.listener.Close()
	}
	_ = os.Remove(s.path)
}
