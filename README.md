# hybondd & os-hybondd — Telekom 5G Hybrid for OPNsense (Version 2026.12.1)

Native FreeBSD/OPNsense GRE Tunnel Bonding daemon (`hybondd`) and OPNsense 26.1+ MVC WebGUI plugin (`os-hybondd`) for **Telekom 5G Hybrid** (RFC 8157 GRE `0x0101` + Telekom `1TR117`).

Terminate Telekom DSL + 5G Hybrid bonding directly on your OPNsense firewall **without** placing a Telekom Speedport router in front of it—keeping your existing `pppoe0` default routes, Unbound DNS, WireGuard/VPN, reverse proxy, and port forwards untouched.

> [!NOTE]
> **Legal & Trademark Notice**
> This is an **unofficial open-source community project** and is **not** affiliated with, endorsed by, or supported by Deutsche Telekom AG.
> *Telekom* and *Speedport* are registered trademarks of Deutsche Telekom AG.
> `hybondd` is a clean-room implementation based on the public standards **RFC 8157** (*Huawei's GRE Tunnel Bonding Protocol*) and Telekom's public technical interface specification **1TR117**. No proprietary vendor firmware, binaries, or private keys are included. Licensed under the **BSD-2-Clause** license; use at your own risk.

---

## Features

- **Dual-Leg GRE Tunnel Bonding (`hyb0`)**
  - **DSL leg (`TunnelType = 8`)** over `pppoe0` (VDSL2 Supervectoring / Telekom DSL)
  - **5G/LTE leg (`TunnelType = 0`)** over a dedicated interface (e.g., `vtnet4` / VLAN) directly to the Telekom `5G-EmpfaengerSE` (`DT5GR2A`), sharing the exact same HAAP destination IPv6 via a FreeBSD `/dev/bpf` Ethernet+IPv6 TX bypass without FIB 0 routing conflicts
- **Zero-Downtime Live Mode Switching (`bonding` ↔ `5g-only`)**
  - Seamless switching via the WebGUI or CLI without dropping active TCP sessions or tearing down the HAAP tunnel (`drainDSLSock` + `reclaimDSLDrain`)
- **Configurable Upload Scheduling (`upstream_policy`)**
  - `dsl-first` *(default)*: Telekom CIR-first upstream scheduling (prioritizes DSL until CIR saturation, then overflows onto 5G)
  - `5g-first`: Prioritizes the 5G leg for uploads (`5G > DSL`), automatically bypassing onto DSL if the 5G leg goes down
  - Switchable at runtime via WebGUI or CLI without restarting the daemon
- **Non-Intrusive Receiver Discovery & 24h Watchdog**
  - Uses `accept_rtadv no_radr` + dedicated ICMPv6 RS/RA discovery on the 5G interface so OPNsense default routes and Unbound DNS are never overwritten
  - `keepaliveAndPrefixMonitor` automatically detects Telekom's 24h PPPoE/DSL IPv6 prefix rotation and missed Hellos, reconnecting only the DSL leg while keeping the 5G session alive
- **Full IPv4 & IPv6 Support (incl. NPTv6 PBR)**
  - Inner-tunnel DHCPv4 and DHCPv6-PD (`/56` prefix + HAAP `Notify Attr 21`) on `hyb0`
  - Built-in OPNsense firewall plugin hook (`hybondd_firewall`) generating a dynamic `binat on hyb0 inet6` NPTv6 rule for Policy-Based Routing (PBR) from internal IPv6 subnets
- **OPNsense 26.1+ MVC Plugin (`os-hybondd`)**
  - *Services → Telekom 5G Hybrid*: Live status cards, one-click `bonding`/`5g-only` and `dsl-first`/`5g-first` switches, 2-second 5G Alignment Mode, settings, and live logs
  - Native Dashboard Widget (*Telekom 5G Hybrid*) showing tunnel state, virtual IPs, live RF metrics (5G/LTE band, SSB-RSRP, SSB-RSRQ, SSB-SINR, CQI), and peak alignment values

---

## Architecture

```text
  LAN Clients (Policy-Based Routing: e.g. HYB_FAILOVER / HYB_FAILOVER6)
         │
         ▼
  ┌──────────────────────────────────────────────────────────┐
  │ OPNsense Firewall + hybondd                              │
  │                                                          │
  │  ┌─────────── hyb0 (Inner Tunnel: DHCPv4 + /56 PD) ───┐  │
  │  │  • Bonding & ReorderBuffer (5 ms flush)             │  │
  │  │  • upstream_policy: dsl-first / 5g-first            │  │
  │  └──┬─────────────────────────────┬────────────────────┘  │
  │     │ TunnelType = 8              │ TunnelType = 0        │
  │     │ (Standard UDP/IPv6 Socket)  │ (/dev/bpf TX Bypass)  │
  └─────┼─────────────────────────────┼───────────────────────┘
        ▼                             ▼
  pppoe0 (VDSL2 DSL)            vtnet4 / VLAN (5G Receiver)
  Normal default route          Dedicated RF interface (192.168.225.x)
  & Unbound DNS remain here     No default route override
        │                             │
        └──────────► HAAP ◄───────────┘
              (e.g. 2003:6:2000::1)
```

---

## Installation on OPNsense 26.1+

### Option 1: OPNsense `pkg` Repository *(Recommended)*

Run the following as `root` on your OPNsense firewall (SSH or console):

```sh
fetch -o /usr/local/etc/pkg/repos/hybondd.conf https://sduniii.github.io/hybondd/hybondd.conf
pkg update
pkg install -y os-hybondd
```

To uninstall later:

```sh
pkg delete -y os-hybondd
rm -f /usr/local/etc/pkg/repos/hybondd.conf
```

### Option 2: Direct Installation via SSH Script

From a build host with SSH key access to OPNsense:

```sh
./deploy/install-plugin.sh root@192.168.1.1 ~/.ssh/id_ed25519
```

To uninstall:

```sh
./deploy/uninstall-plugin.sh root@192.168.1.1 ~/.ssh/id_ed25519
```

---

## OPNsense Setup Guide

### 1. Physical & VLAN Wiring (`5G-EmpfaengerSE`)
- Connect the Telekom `5G-EmpfaengerSE` via its original 24V passive PoE injector.
- **Important:** Plug the **non-PoE LAN port** of the injector into a dedicated switch/NIC port (e.g., an untagged access VLAN such as VLAN `199` on your switch with PoE disabled) and pass that interface into OPNsense (e.g., `vtnet4`).

### 2. OPNsense Interfaces (*Interfaces → Assignments*)
1. **5G Receiver Interface** (e.g., `WAN_5G` on `vtnet4`):
   - IPv4 Configuration Type: **Static IPv4** → `192.168.225.100/24` *(upstream gateway: None; receiver web UI sits at `192.168.225.1`)*
   - IPv6 Configuration Type: **None** *(must stay `None` so OPNsense `rtsold` does not override your default route or DNS; `hybondd` handles RS/RA safely on its own)*
   - Enable **Block bogon networks** as desired; **uncheck** *Block private networks* if you want direct access to the receiver UI at `192.168.225.1`
2. **Hybrid Bonding Interface** (`HYB_BOND` on `hyb0` — assign after `hybondd` creates `hyb0`):
   - IPv4 Configuration Type: **None** *(managed by `hybondd`)*
   - IPv6 Configuration Type: **None** *(managed by `hybondd`)*
   - **MSS: `1420`** *(**Important!** OPNsense natively inserts `scrub on hyb0 inet all max-mss 1380` and `scrub on hyb0 inet6 all max-mss 1360` into `pf`, preventing PMTUD blackholes and IPv4 fragmentation that otherwise stall single-stream speedtests at DSL-only speed)*
   - Enable interface

### 3. Configure `os-hybondd` (*Services → Telekom 5G Hybrid*)
- **Enable Daemon:** checked
- **DSL Interface:** `pppoe0`
- **5G Interface:** `vtnet4` *(your 5G interface device)*
- **Tunnel Device:** `hyb0`
- **HAAP Host / IPv6:** `auto` *(or explicit Telekom HAAP, e.g. `2003:6:2000::1`)*
- **Bonding Mode:** `bonding` *(or `5g-only`)*
- **Upload Policy:** `dsl-first` *(default)* or `5g-first` *(recommended if your 5G upload exceeds DSL; keeps tiny `<= 128 B` TCP ACKs/ICMP probes on low-latency DSL while sending bulk upload packets over 5G)*
- **NPTv6 Source Prefix:** Your internal LAN IPv6 prefix (e.g. `fd00:1::/64` or ULA/GUA subnet) if you want automatic dynamic `binat` translation for Policy-Based Routing over `hyb0`
- Click **Save & Apply**, then check the **Status** tab or **Dashboard Widget** until the tunnel reaches `READY`.

### 4. Gateways & Failover Groups (*System → Gateways*)
Do **not** mark the Hybrid gateways as *Upstream Gateway*—keep your default system routing on `pppoe0`!

1. **Create Gateways:**
   - `HYB_GW4`: Interface `HYB_BOND`, IPv4, Gateway IP `93.243.0.1` *(virtual HAAP peer)*, Monitor IP `9.9.9.9`
   - `HYB_GW6`: Interface `HYB_BOND`, IPv6, Gateway IP `fe80::2` *(link-local HAAP peer on `hyb0`)*, Monitor IP `2620:fe::fe`
   - *Tip:* Set **Latency thresholds** `300` / `1000` ms, **Packet Loss thresholds** `20` / `40` %, **Time period** `30` s, **Loss interval** `5` s on `HYB_GW4`/`HYB_GW6` so brief cellular jitter spikes never trigger false failovers back to `WAN_GW`.
2. **Create Failover Gateway Groups (*System → Gateways → Group*):**
   - `HYB_FAILOVER` (IPv4):
     - Tier 1: `HYB_GW4`
     - Tier 2: `WAN_GW` *(your regular PPPoE IPv4 gateway)*
     - Trigger Level: **Member Down**
   - `HYB_FAILOVER6` (IPv6):
     - Tier 1: `HYB_GW6`
     - Tier 2: `WAN_GW6` *(your regular PPPoE IPv6 gateway)*
     - Trigger Level: **Member Down**

### 5. Outbound NAT & Firewall Policy-Based Routing
1. **Outbound NAT (*Firewall → NAT → Outbound*):**
   - Switch to **Hybrid outbound NAT rule generation**
   - Add a rule on interface `HYB_BOND`, Source: your LAN/VLAN subnets (`!RFC1918` exclusion handled by PBR), Translation/target: **Interface address**
   - *(IPv6 outbound translation is handled automatically by `hybondd`'s `binat on hyb0 inet6` firewall plugin hook when **NPTv6 Source Prefix** is configured.)*
2. **Firewall PBR Rules (*Firewall → Rules → LAN*):**
   - Place a Pass rule **above** your normal `Default allow LAN to any` rule:
     - Source: your LAN subnet (or alias of clients/VLANs to accelerate via Hybrid)
     - Destination: **Invert** `AllLocalNetworks` *(alias containing `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`, etc. so local/VPN traffic stays local)*
     - Gateway: `HYB_FAILOVER` (IPv4) / `HYB_FAILOVER6` (IPv6)

---

## CLI Reference

When logged into OPNsense via SSH:

```sh
# Print daemon version
/usr/local/sbin/hybondd -version

# Query live tunnel & bonding state as JSON
/usr/local/sbin/hybondd -status

# Switch bonding mode without restarting or dropping sessions
/usr/local/sbin/hybondd -set-mode 5g-only
/usr/local/sbin/hybondd -set-mode bonding

# Switch upstream scheduling policy at runtime
/usr/local/sbin/hybondd -set-upstream-policy 5g-first
/usr/local/sbin/hybondd -set-upstream-policy dsl-first

# Fetch privacy-redacted 4G/5G receiver telemetry (JSON)
/usr/local/sbin/hybondd -receiver

# Live 2-second antenna alignment loop with peak SINR/RSRP tracking
/usr/local/sbin/hybondd -align
```

---

## Additional Documentation & Building from Source

- [Speedport Replacement (Pure DSL Modem) & 5G Receiver Antenna Alignment Guide](docs/speedport-replacement-and-5g-tuning.md)
- [Changelog](CHANGELOG.md)

### Build from Source

Requirements: Go `1.22+` (on Linux/macOS/FreeBSD cross-compiling to `GOOS=freebsd GOARCH=amd64`), GNU Make.

```sh
# Run unit tests (with race detector)
make test

# Cross-compile FreeBSD amd64 binary
make build-freebsd

# Package plugin archive (dist/os-hybondd-dist.tar.gz)
make dist-plugin

# Build reproducible FreeBSD pkg repository (optionally signed/built via OPNsense build host)
./scripts/build-opnsense-pkg.sh 2026.12.1 root@<opnsense-host> ~/.ssh/id_ed25519
```
