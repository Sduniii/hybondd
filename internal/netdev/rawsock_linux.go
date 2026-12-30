//go:build linux

package netdev

import (
	"net"
	"net/netip"
	"syscall"
)

func configureRawGREPlatform(fd int, ifIndex int) error {
	iface, err := net.InterfaceByIndex(ifIndex)
	if err != nil {
		return err
	}
	return syscall.BindToDevice(fd, iface.Name)
}

func openBPFTX(_ string, _, _ net.HardwareAddr) (int, error) {
	return -1, nil
}

func buildSendCmsg(_ netip.Addr, _ netip.Addr, _ uint32) []byte {
	return nil
}
