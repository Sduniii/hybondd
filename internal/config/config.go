package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
)

const (
	Mode5GOnly       = "5g-only"
	ModeBonding      = "bonding"
	UpstreamDSLFirst = "dsl-first"
	Upstream5GFirst  = "5g-first"
	DefaultCIN       = "Speedport_Smart_4R_Typ_B_010153_5_0_001_"
)

// Config defines the complete runtime configuration for hybondd.
type Config struct {
	Mode              string        `json:"mode"`
	TunInterface      string        `json:"tun_interface"`
	TunMTU            int           `json:"tun_mtu"`
	ClientMAC         string        `json:"client_mac"`
	CIN               string        `json:"cin"`
	HAAPBootstrapHost string        `json:"haap_bootstrap_host"`
	HAAPBootstrapIP   string        `json:"haap_bootstrap_ip"`
	LTE               LTEConfig     `json:"lte"`
	DSL               DSLConfig     `json:"dsl"`
	Bonding           BondingConfig `json:"bonding"`
	StatusSocket      string        `json:"status_socket"`
	LogLevel          string        `json:"log_level"`
}

// LTEConfig holds settings for the cellular (5G-Empfaenger) GRE leg.
type LTEConfig struct {
	Interface       string `json:"interface"`
	GatewayIPv6     string `json:"gateway_ipv6"`
	DNSServer       string `json:"dns_server"`
	ReceiverHTTPURL string `json:"receiver_http_url"`
}

// DSLConfig holds settings for the fixed-line PPPoE/DSL GRE leg.
type DSLConfig struct {
	Enabled     bool   `json:"enabled"`
	Interface   string `json:"interface"`
	GatewayIPv6 string `json:"gateway_ipv6"`
	CIRUpKbps   int    `json:"cir_up_kbps"`
	CIRDownKbps int    `json:"cir_down_kbps"`
	DSLProto    uint8  `json:"dsl_proto"`
	TunnelType  uint8  `json:"tunnel_type"`
	BRASName    string `json:"bras_name"`
}

// BondingConfig controls inner tunnel provisioning, reordering, and routing.
type BondingConfig struct {
	UpstreamPolicy        string `json:"upstream_policy"`
	ReorderWindow         int    `json:"reorder_window"`
	ReorderTimeoutMs      int    `json:"reorder_timeout_ms"`
	EnableInnerDHCPv4     bool   `json:"enable_inner_dhcpv4"`
	EnableInnerDHCPv6PD   bool   `json:"enable_inner_dhcpv6_pd"`
	ConfigureTunAddresses bool   `json:"configure_tun_addresses"`
	AddDefaultRoute       bool   `json:"add_default_route"`
}

// DefaultConfig returns safe defaults for Stage 1 testing on OPNsense.
func DefaultConfig() *Config {
	return &Config{
		Mode:              Mode5GOnly,
		TunInterface:      "hyb0",
		TunMTU:            1420,
		ClientMAC:         "",
		CIN:               DefaultCIN,
		HAAPBootstrapHost: "haap.t-online.de",
		HAAPBootstrapIP:   "2003:6:2000::1",
		LTE: LTEConfig{
			Interface:       "vtnet4",
			GatewayIPv6:     "",
			DNSServer:       "2003:180:2::2:0:53",
			ReceiverHTTPURL: "http://192.168.225.1",
		},
		DSL: DSLConfig{
			Enabled:     false,
			Interface:   "pppoe0",
			GatewayIPv6: "",
			CIRUpKbps:   40000,
			CIRDownKbps: 100000,
			DSLProto:    4, // VDSL2 Vectoring
			TunnelType:  8, // DSL Tunnel (Telekom specific)
		},
		Bonding: BondingConfig{
			UpstreamPolicy:        UpstreamDSLFirst,
			ReorderWindow:         2048,
			ReorderTimeoutMs:      50,
			EnableInnerDHCPv4:     true,
			EnableInnerDHCPv6PD:   true,
			ConfigureTunAddresses: true,
			AddDefaultRoute:       false,
		},
		StatusSocket: "/var/run/hybondd.sock",
		LogLevel:     "info",
	}
}

// Load reads, applies defaults to, and validates a JSON configuration file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	cfg := DefaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate normalizes defaults and checks configuration consistency.
func (c *Config) Validate() error {
	if c.Mode == "" {
		c.Mode = Mode5GOnly
	}
	if c.Mode != Mode5GOnly && c.Mode != ModeBonding {
		return fmt.Errorf("invalid mode %q: expected %q or %q", c.Mode, Mode5GOnly, ModeBonding)
	}
	if c.TunInterface == "" {
		return errors.New("tun_interface must not be empty")
	}
	if c.TunMTU < 1280 || c.TunMTU > 1500 {
		return fmt.Errorf("tun_mtu %d out of valid IPv6 range [1280..1500]", c.TunMTU)
	}
	if c.CIN == "" {
		c.CIN = DefaultCIN
	}
	if c.LTE.Interface == "" {
		return errors.New("lte.interface must not be empty")
	}
	if c.HAAPBootstrapIP != "" {
		ip := net.ParseIP(c.HAAPBootstrapIP)
		if ip == nil || ip.To4() != nil {
			return fmt.Errorf("haap_bootstrap_ip %q must be a valid IPv6 address", c.HAAPBootstrapIP)
		}
	}
	if c.HAAPBootstrapHost == "" && c.HAAPBootstrapIP == "" {
		return errors.New("either haap_bootstrap_host or haap_bootstrap_ip must be set")
	}
	if c.LTE.GatewayIPv6 != "" {
		if ip := net.ParseIP(c.LTE.GatewayIPv6); ip == nil || ip.To4() != nil {
			return fmt.Errorf("lte.gateway_ipv6 %q must be a valid IPv6 address", c.LTE.GatewayIPv6)
		}
	}
	if c.Mode == ModeBonding && c.DSL.Enabled && c.DSL.Interface == "" {
		return errors.New("dsl.interface must not be empty when bonding and dsl.enabled are set")
	}
	if c.DSL.GatewayIPv6 != "" {
		if ip := net.ParseIP(c.DSL.GatewayIPv6); ip == nil || ip.To4() != nil {
			return fmt.Errorf("dsl.gateway_ipv6 %q must be a valid IPv6 address", c.DSL.GatewayIPv6)
		}
	}
	if c.Bonding.UpstreamPolicy == "" {
		c.Bonding.UpstreamPolicy = UpstreamDSLFirst
	}
	if c.Bonding.UpstreamPolicy != UpstreamDSLFirst && c.Bonding.UpstreamPolicy != Upstream5GFirst {
		return fmt.Errorf("invalid bonding.upstream_policy %q: expected %q or %q",
			c.Bonding.UpstreamPolicy, UpstreamDSLFirst, Upstream5GFirst)
	}
	if c.Bonding.ReorderWindow <= 0 {
		c.Bonding.ReorderWindow = 2048
	}
	if c.Bonding.ReorderTimeoutMs <= 0 {
		c.Bonding.ReorderTimeoutMs = 50
	}
	if c.StatusSocket == "" {
		c.StatusSocket = "/var/run/hybondd.sock"
	}
	if _, err := c.ParsedClientMAC(); err != nil {
		return err
	}
	return nil
}

// ParsedClientMAC parses ClientMAC or generates a deterministic locally-administered MAC.
func (c *Config) ParsedClientMAC() (net.HardwareAddr, error) {
	if c.ClientMAC != "" {
		mac, err := net.ParseMAC(c.ClientMAC)
		if err != nil {
			return nil, fmt.Errorf("invalid client_mac %q: %w", c.ClientMAC, err)
		}
		if len(mac) != 6 {
			return nil, fmt.Errorf("client_mac %q must be 6 bytes", c.ClientMAC)
		}
		return mac, nil
	}
	sum := sha256.Sum256([]byte(c.TunInterface + "|" + c.LTE.Interface + "|" + c.CIN))
	mac := net.HardwareAddr{sum[0], sum[1], sum[2], sum[3], sum[4], sum[5]}
	mac[0] = (mac[0] | 0x02) & 0xFE // locally administered, unicast
	return mac, nil
}
