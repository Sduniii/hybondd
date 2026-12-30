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
