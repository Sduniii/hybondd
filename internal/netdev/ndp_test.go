package netdev

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func TestBuildRouterSolicitation(t *testing.T) {
	t.Run("without MAC", func(t *testing.T) {
		pkt := buildRouterSolicitation(nil)
		want := []byte{133, 0, 0, 0, 0, 0, 0, 0}
		if !bytes.Equal(pkt, want) {
			t.Fatalf("got %x, want %x", pkt, want)
		}
	})

	t.Run("with 6-byte MAC", func(t *testing.T) {
		mac := net.HardwareAddr{0x02, 0x11, 0x22, 0x33, 0x44, 0x55}
		pkt := buildRouterSolicitation(mac)
		want := []byte{
			133, 0, 0, 0, 0, 0, 0, 0,
			1, 1, 0x02, 0x11, 0x22, 0x33, 0x44, 0x55,
		}
		if !bytes.Equal(pkt, want) {
			t.Fatalf("got %x, want %x", pkt, want)
		}
	})
}

func TestIsValidRouterAdv(t *testing.T) {
	validRA := make([]byte, 16)
	validRA[0] = 134
	validRA[1] = 0
	binary.BigEndian.PutUint16(validRA[6:8], 1800)

	zeroLifetime := append([]byte(nil), validRA...)
	binary.BigEndian.PutUint16(zeroLifetime[6:8], 0)

	wrongTypeRS := append([]byte(nil), validRA...)
	wrongTypeRS[0] = 133

	wrongTypeNS := append([]byte(nil), validRA...)
	wrongTypeNS[0] = 135

	wrongCode := append([]byte(nil), validRA...)
	wrongCode[1] = 1

	tests := []struct {
		name string
		pkt  []byte
		want bool
	}{
		{name: "valid RA lifetime 1800", pkt: validRA, want: true},
		{name: "zero router lifetime", pkt: zeroLifetime, want: false},
		{name: "wrong type RS", pkt: wrongTypeRS, want: false},
		{name: "wrong type NS", pkt: wrongTypeNS, want: false},
		{name: "non-zero code", pkt: wrongCode, want: false},
		{name: "short packet", pkt: validRA[:15], want: false},
		{name: "empty packet", pkt: nil, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isValidRouterAdv(tc.pkt); got != tc.want {
				t.Fatalf("isValidRouterAdv() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseRouterAdvSourceMAC(t *testing.T) {
	wantMAC := net.HardwareAddr{0x3c, 0xf0, 0x83, 0x3c, 0x3e, 0x33}

	t.Run("SLLAO first option", func(t *testing.T) {
		pkt := make([]byte, 24)
		pkt[0] = 134
		pkt[16] = 1
		pkt[17] = 1
		copy(pkt[18:24], wantMAC)
		got := parseRouterAdvSourceMAC(pkt)
		if !bytes.Equal(got, wantMAC) {
			t.Fatalf("got %x, want %x", got, wantMAC)
		}
	})

	t.Run("SLLAO after MTU and Prefix options", func(t *testing.T) {
		pkt := make([]byte, 16+8+32+8)
		pkt[0] = 134
		// Option MTU (type 5, len 1 * 8 = 8)
		pkt[16] = 5
		pkt[17] = 1
		// Option Prefix Info (type 3, len 4 * 8 = 32)
		pkt[24] = 3
		pkt[25] = 4
		// Option SLLAO (type 1, len 1 * 8 = 8)
		pkt[56] = 1
		pkt[57] = 1
		copy(pkt[58:64], wantMAC)
		got := parseRouterAdvSourceMAC(pkt)
		if !bytes.Equal(got, wantMAC) {
			t.Fatalf("got %x, want %x", got, wantMAC)
		}
	})

	t.Run("no SLLAO option", func(t *testing.T) {
		pkt := make([]byte, 24)
		pkt[0] = 134
		pkt[16] = 5
		pkt[17] = 1
		if got := parseRouterAdvSourceMAC(pkt); got != nil {
			t.Fatalf("expected nil, got %x", got)
		}
	})

	t.Run("malformed zero-length option", func(t *testing.T) {
		pkt := make([]byte, 24)
		pkt[0] = 134
		pkt[16] = 1
		pkt[17] = 0
		if got := parseRouterAdvSourceMAC(pkt); got != nil {
			t.Fatalf("expected nil on zero-length option, got %x", got)
		}
	})
}
