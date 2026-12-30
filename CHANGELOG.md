# Changelog

All notable changes to `hybondd` and `os-hybondd` are documented in this file.

## [2026.12.1] - 2026-12-30

### Changed & Fixed
- **`5g-first` ACK/probe protection:** Keep tiny latency-sensitive packets (`<= 128 B`, e.g., TCP ACKs, `dpinger` ICMP probes, DNS) on the low-latency DSL leg while routing bulk upload frames (`> 128 B`) via 5G, preventing cellular uplink bufferbloat from stalling downloads or triggering false gateway failovers.
- **DSS-aware 5G signal grading:** Use `SSB-RSRP` + `CQI` fallback in `computeSignalGrade5G()` when `NR2100` DSS reports negative `SSB-SINR` despite clean data-channel quality (`CQI >= 11` & `RSRP >= -90 dBm` -> `good`).
- **Bounded-delay `FlushExpired()` & `ReorderBuffer` hardening:** Track per-slot arrival timestamps so a single `FlushExpired()` pass drains all expired sequence gaps instead of compounding `N × timeout` head-of-line latency during 5G micro-fades; deliver late-arriving packets after timeout skips using a zero-alloc seen-sequence ring (`window * 2`) to filter true duplicates.
- **Higher reorder window default:** Raised default `reorder_window` to `2048` (keeping `50 ms` HAAP `MaxReorderTimeMs` timeout) across `config.go` and `os-hybondd` defaults.
- **Live reorder telemetry:** Exposed `reorder` stats (`delivered`, `reordered`, `timeout_skips`, `window_overflows`, `late_delivered`, `dropped_duplicate`, `max_skew`, `window`, `timeout_ms`) in `hybondd -status`.
- **Documentation:** Documented setting `MSS = 1420` on OPNsense `HYB_BOND` (`max-mss 1380` / `1360`), `5g-first` upload tuning, and reorder telemetry troubleshooting in [README.md](README.md) and [speedport-replacement-and-5g-tuning.md](docs/speedport-replacement-and-5g-tuning.md).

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
