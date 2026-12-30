//go:build linux

package netdev

// EnsureSLAACNoRADR is a no-op on Linux; SLAAC policy is handled outside hybondd.
func EnsureSLAACNoRADR(_ string) error {
	return nil
}
