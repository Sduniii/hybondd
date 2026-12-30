//go:build freebsd

package netdev

// EnsureSLAACNoRADR configures the FreeBSD interface to accept IPv6 Router
// Advertisements for SLAAC addressing while ignoring default router entries.
func EnsureSLAACNoRADR(ifaceName string) error {
	return runIfconfig(ifaceName, "inet6", "-ifdisabled", "auto_linklocal", "accept_rtadv", "no_radr", "up")
}
