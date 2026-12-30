# Changelog

All notable changes to `hybondd` and `os-hybondd` are documented in this file.

## [2026.12.0] - 2026-12-30

### Added
- Native FreeBSD/OPNsense GRE Tunnel Bonding daemon (`hybondd`) implementing RFC 8157 (`0x0101`) & Telekom `1TR117` (`TunnelType = 0` LTE/5G over dedicated interface + `TunnelType = 8` VDSL over PPPoE).
- FreeBSD `/dev/bpf` Ethernet+IPv6 direct TX bypass so the 5G leg can share the exact same HAAP destination IPv6 as the PPPoE/DSL leg without FIB 0 routing conflicts.
- Non-intrusive `vtnet`/5G receiver setup (`accept_rtadv no_radr`) + ICMPv6 RS/RA discovery keeping OPNsense default routes and Unbound DNS untouched.
- Inner-tunnel DHCPv6-PD (`/56` + `Notify Attr 21`) and DHCPv4 provisioning on dynamically allocated `hyb0` (`O_NONBLOCK` `/dev/tun` for clean `< 1 s` shutdown).
- High-throughput data path: cached `SO_RCVTIMEO`, zero-alloc BPF/TUN packet buffers, zero-alloc `ReorderBuffer` ring slots (`5 ms` flush ticker), supporting EN-DC packet reordering.
- Zero-downtime live mode switching (`bonding` ↔ `5g-only`) via Unix control socket with background `drainDSLSock` + `reclaimDSLDrain`.
- Configurable `bonding.upstream_policy` (`dsl-first` CIR overflow vs `5g-first` 5G-primary upload with DSL bypass/failover), live-switchable via `-set-upstream-policy` and WebGUI.
- 24h PPPoE/DSL IPv6 prefix-change & missed-Hello watchdog (`keepaliveAndPrefixMonitor`) with automatic DSL leg reconnect while keeping the 5G session alive.
- Privacy-redacted 4G/5G receiver RF telemetry (`-receiver` JSON & `-align` 2s live alignment CLI with peak SINR/RSRP tracking).
- Native OPNsense 26.1+ MVC WebGUI plugin (`os-hybondd`): *Services → Telekom 5G Hybrid* (Status, Live-Switch, Alignment View, Settings, Logs), Dashboard Widget (`BaseTableWidget`), Configd actions/templates, and dynamic `binat on hyb0 inet6` NPTv6 firewall plugin hook (`hybondd_firewall`).
- Reproducible FreeBSD `pkg` repository builder (`scripts/build-opnsense-pkg.sh`) and installation/uninstallation scripts.
