# Replacing the Speedport Modem & Aligning the 5G Receiver

## 1. Replacing the Speedport Smart 4R with a Pure VDSL2 Bridge Modem

Since `hybondd` terminates Telekom 5G Hybrid bonding directly on OPNsense, you no longer need a Speedport router in front of OPNsense—a pure **VDSL2 Supervectoring (Profile 35b)** bridge modem is sufficient and significantly reduces power consumption:

| Device | Mode | Typical Power Draw | Notes |
| --- | --- | --- | --- |
| Telekom Speedport Smart 4 / 4R *(in bridge/modem mode)* | Modem / Passthrough | ~12–15 W | High idle draw, bulky |
| **DrayTek Vigor 167** *(recommended)* | Full Bridge | ~4–5 W | Very reliable on Deutsche Telekom BNG/Adtran/Broadcom DSLAMs, VDSL2 35b |
| **Zyxel VMG3006-D70A** / **Digitalisierungsbox Basic** | Full Bridge | ~5–6 W | Also supports Supervectoring 35b |

### Notes on Swapping the Modem

1. **VLAN 7 Tagging:** Telekom BNG requires **VLAN ID `7`** on `pppoe0`. Because OPNsense already tags `vlan07` underneath `pppoe0`, **disable** VLAN 7 tagging inside the pure bridge modem (true transparent bridge mode) so frames are not double-tagged.
2. **Automatic Reconnect in `hybondd`:** As soon as OPNsense re-establishes `pppoe0` with the new modem, `hybondd`'s `keepaliveAndPrefixMonitor` detects the DSL IPv6 prefix change within seconds and automatically reconnects the DSL GRE leg—while traffic continues flowing seamlessly over the 5G leg via `HYB_FAILOVER` and `5g-only` fallback.

---

## 2. Aligning the Telekom `5G-EmpfaengerSE` (`DT5GR2A`)

The external `5G-EmpfaengerSE` uses directional antennas (`n78` 3.5 GHz and mid-band 4G/5G). Even a small rotation or relocation can double downstream throughput and stabilize upload speeds.

### Target RF Metrics

| Metric | Poor | Usable | Good / Target |
| --- | --- | --- | --- |
| **SSB-SINR** *(Signal-to-Noise Ratio)* | `< 0 dB` | `0 … +8 dB` | **`>= +10 dB`** *(+15 dB+ ideal)* |
| **SSB-RSRP** *(Reference Signal Power)* | `< -105 dBm` | `-105 … -90 dBm` | **`>= -85 dBm`** |
| **SSB-RSRQ** *(Signal Quality)* | `< -13 dB` | `-13 … -10 dB` | **`>= -9 dB`** |
| **CQI** *(Channel Quality Indicator)* | `< 8` | `8 … 11` | **`12 … 15`** |

### Step-by-Step Alignment Workflow

1. **Start Live Alignment Mode**
   - In the OPNsense WebGUI: *Services → Telekom 5G Hybrid → Alignment View*, **or** via SSH:
     ```sh
     /usr/local/sbin/hybondd -align
     ```
   - Telemetry refreshes every **2 seconds** and tracks peak **SINR** and **RSRP** values.
2. **Generate Background Download Traffic (Important for 5G-NSA!)**
   - In 5G Non-Standalone (NSA / EN-DC) mode, the receiver may put the 5G NR carrier into idle sleep (`0.0`) when there is no load. Start a large download or multi-stream speedtest during alignment so 5G RSRP/SINR stay continuously updated.
3. **Outdoor Mounting Over Indoor Window Placement**
   - Coated / double- or triple-glazed windows attenuate 3.5 GHz (`n78`) by **10–20 dB**. Mounting outside (balcony, window frame, mast) with a clear line of sight toward the serving cell improves SINR dramatically.
4. **Rotate Slowly in 15–30° Increments**
   - Wait **4–6 seconds** after every adjustment so both the receiver modem and the 2-second alignment poll settle.
5. **Check Active 5G Band**
   - If the receiver locks onto **`NR3500` (n78)**, peak rates (`> 100–300 Mbit/s` depending on cell load and tariff) are significantly higher than on `n1`/`n28`.

---

## 3. Bonding Throughput Tuning & Troubleshooting

If a speedtest stays stuck around DSL speed (~45 Mbit/s) despite `bonding` being active, check the three most common causes below:

1. **Enable TCP MSS Clamping on `HYB_BOND` (`MSS = 1420`)**
   - Because `hyb0` uses `MTU 1420` (GRE + IPv6 outer overhead), LAN clients without MSS clamping negotiate `MSS 1460` in their `TCP SYN`. Servers that ignore or drop ICMP "Fragmentation Needed" / PMTUD packets then cause IPv4 fragmentation, retransmits, or complete single-stream stalls.
   - Set **MSS: `1420`** under *Interfaces → HYB_BOND* in OPNsense and apply. Verify via SSH that `pf` generates both scrub rules:
     ```sh
     pfctl -sr | grep max-mss
     # Expected:
     # scrub on hyb0 inet all max-mss 1380
     # scrub on hyb0 inet6 all max-mss 1360
     ```

2. **Switch Upload Policy to `5g-first` if 5G Upload Is Faster Than DSL**
   - In `dsl-first` (Telekom default), single-stream uploads can stall around ~15–20 Mbit/s because segments alternate between a low-latency DSL path (~10 ms) and a higher-latency 5G path (~20 ms).
   - Switching to **`5g-first`** (via *Services → Telekom 5G Hybrid* or `/usr/local/sbin/hybondd -set-upstream-policy 5g-first`) keeps full **DSL + 5G download bonding** while routing bulk upload payloads (`> 128 B`) primarily over 5G (with automatic DSL failover) and keeping tiny latency-sensitive packets (`<= 128 B`: TCP ACKs, `dpinger` ICMP probes, DNS) on the low-latency DSL leg so 5G uplink bufferbloat does not stall downloads.
   - **Gateway Monitor Thresholds (`dpinger`):** On `HYB_GW4` / `HYB_GW6`, set **Latency** `300` / `1000` ms, **Packet Loss** `20` / `40` %, **Time period** `30` s, **Loss interval** `5` s so transient cellular latency spikes do not trigger false `HYB_FAILOVER` switches back to DSL.

3. **Tune `ReorderBuffer` & Inspect Live Jitter Telemetry**
   - Under weak 5G signal quality (e.g. `NR2100` with negative `SINR`), 5G packet delay variance and micro-fades require enough ring capacity and bounded-delay gap flushing so TCP does not stall behind multiple lost sequence gaps.
   - `hybondd` defaults to **`reorder_window = 2048`** and **`reorder_timeout_ms = 50`** (matching HAAP `MaxReorderTimeMs`), tracks per-packet arrival timestamps so a single `FlushExpired()` pass drains all expired gaps without cascading head-of-line stalls, and delivers late-arriving out-of-order packets via a duplicate-checked seen ring instead of dropping them.
   - Inspect live counters via `/usr/local/sbin/hybondd -status`:
     - `reorder.max_skew`: peak observed sequence offset between DSL and 5G
     - `reorder.timeout_skips` & `reorder.late_delivered`: how often 5G jitter triggered gap skips and recovered late packets
     - `reorder.dropped_duplicate`: duplicate suppression count
