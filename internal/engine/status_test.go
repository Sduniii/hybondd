package engine

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"testing"
)

func TestStatusServerStatusAndCommands(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "hybondd.sock")
	ss, err := newStatusServer(sock, StatusSnapshot{
		Version: Version,
		State:   "running",
		Mode:    "bonding",
	})
	if err != nil {
		t.Fatalf("newStatusServer failed: %v", err)
	}
	defer ss.close()

	ss.setRefresh(func(s *StatusSnapshot) {
		s.LTE.TxPackets = 42
	})
	ss.setCommandHandler(func(cmd string) (any, error) {
		if cmd == "set-mode 5g-only" {
			return map[string]any{"ok": true, "mode": "5g-only"}, nil
		}
		return nil, fmt.Errorf("unknown command %q", cmd)
	})

	t.Run("explicit status command", func(t *testing.T) {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
		_, _ = c.Write([]byte("status\n"))
		raw, _ := io.ReadAll(c)
		var snap StatusSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatalf("unmarshal status: %v (%s)", err, string(raw))
		}
		if snap.State != "running" || snap.LTE.TxPackets != 42 {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}
	})

	t.Run("legacy no-write client fallback", func(t *testing.T) {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
		raw, _ := io.ReadAll(c)
		var snap StatusSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatalf("unmarshal legacy status: %v (%s)", err, string(raw))
		}
		if snap.Mode != "bonding" {
			t.Fatalf("unexpected mode: %q", snap.Mode)
		}
	})

	t.Run("set-mode command", func(t *testing.T) {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
		_, _ = c.Write([]byte("set-mode 5g-only\n"))
		raw, _ := io.ReadAll(c)
		var resp map[string]any
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("unmarshal resp: %v", err)
		}
		if resp["ok"] != true || resp["mode"] != "5g-only" {
			t.Fatalf("unexpected control resp: %+v", resp)
		}
	})

	t.Run("invalid command returns ok=false", func(t *testing.T) {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
		_, _ = c.Write([]byte("bogus\n"))
		raw, _ := io.ReadAll(c)
		var resp map[string]any
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("unmarshal error resp: %v", err)
		}
		if resp["ok"] != false || resp["error"] == "" {
			t.Fatalf("unexpected error resp: %+v", resp)
		}
	})
}
