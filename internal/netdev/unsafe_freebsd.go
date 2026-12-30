//go:build freebsd

package netdev

import "unsafe"

func unsafePointer(p *byte) unsafe.Pointer {
	return unsafe.Pointer(p)
}
