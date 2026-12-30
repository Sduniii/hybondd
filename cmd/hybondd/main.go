package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"telekom-hybrid/hybondd/internal/config"
	"telekom-hybrid/hybondd/internal/engine"
	"telekom-hybrid/hybondd/internal/netdev"
)

func main() {
	configPath := flag.String("config", "/usr/local/etc/hybondd.json", "Path to hybondd JSON configuration")
	showVersion := flag.Bool("version", false, "Print version and exit")
	dryRun := flag.Bool("dry-run", false, "Validate configuration and exit")
	probeDSL := flag.Bool("probe-dsl", false, "Establish 5G HAAP session and probe DSL Tunnel setup request variants, then tear down")
	showStatus := flag.Bool("status", false, "Query live JSON status from running daemon")
	setMode := flag.String("set-mode", "", "Switch running daemon mode live without reconnecting (5g-only or bonding)")
	setUpstreamPolicy := flag.String("set-upstream-policy", "", "Switch bonding upstream TX policy live (dsl-first or 5g-first)")
	showReceiver := flag.Bool("receiver", false, "Query privacy-redacted 4G/5G RF telemetry from receiver and exit")
	alignMode := flag.Bool("align", false, "Poll 4G/5G RF telemetry every 2s with peak tracking to align the 5G receiver")
	socketPath := flag.String("socket", "", "Override Unix status socket path")
	flag.Parse()

	if *showVersion {
		fmt.Printf("hybondd %s\n", engine.Version)
		return
	}

	resolveSock := func() string {
		if *socketPath != "" {
			return *socketPath
		}
		if cfg, err := config.Load(*configPath); err == nil {
			return cfg.StatusSocket
		}
		return "/var/run/hybondd.sock"
	}

	if *showReceiver {
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "config error: %v\n", err)
			os.Exit(1)
		}
		st := netdev.PollReceiver(context.Background(), cfg.LTE.ReceiverHTTPURL)
		out, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(out))
		if !st.Reachable {
			os.Exit(1)
		}
		return
	}

	if *alignMode {
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "config error: %v\n", err)
			os.Exit(1)
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		runAlignMonitor(ctx, cfg.LTE.ReceiverHTTPURL)
		return
	}

	if *setMode != "" {
		if err := sendControlCommand(resolveSock(), "set-mode "+*setMode); err != nil {
			fmt.Fprintf(os.Stderr, "set-mode error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *setUpstreamPolicy != "" {
		if err := sendControlCommand(resolveSock(), "set-upstream-policy "+*setUpstreamPolicy); err != nil {
			fmt.Fprintf(os.Stderr, "set-upstream-policy error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *showStatus {
		if err := printStatus(resolveSock()); err != nil {
			fmt.Fprintf(os.Stderr, "status error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	if *dryRun {
		mac, _ := cfg.ParsedClientMAC()
		fmt.Printf("config OK: mode=%s tun=%s mtu=%d lte=%s dsl=%v(%s) client_mac=%s\n",
			cfg.Mode, cfg.TunInterface, cfg.TunMTU, cfg.LTE.Interface,
			cfg.DSL.Enabled, cfg.DSL.Interface, mac)
		return
	}

	logger := log.New(os.Stdout, "[hybondd] ", log.LstdFlags|log.LUTC)
	eng, err := engine.New(cfg, logger)
	if err != nil {
		logger.Fatalf("init failed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *probeDSL {
		if err := eng.ProbeDSL(ctx); err != nil && ctx.Err() == nil {
			logger.Fatalf("probe-dsl failed: %v", err)
		}
		return
	}

	if err := eng.Run(ctx); err != nil && ctx.Err() == nil {
		logger.Fatalf("run failed: %v", err)
	}
}

func printStatus(sock string) error {
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("status\n"))
	_, err = io.Copy(os.Stdout, conn)
	return err
}

func sendControlCommand(sock, cmd string) error {
	conn, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, cmd+"\n"); err != nil {
		return err
	}
	data, err := io.ReadAll(conn)
	if err != nil {
		return err
	}
	os.Stdout.Write(data)
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &resp); err == nil && !resp.OK {
		if resp.Error != "" {
			return fmt.Errorf("%s", resp.Error)
		}
		return fmt.Errorf("command failed")
	}
	return nil
}

func runAlignMonitor(ctx context.Context, receiverURL string) {
	if receiverURL == "" {
		receiverURL = "http://192.168.225.1"
	}
	fmt.Printf("5G-Empfänger Ausrichtungsmodus (%s) – Ctrl+C zum Beenden\n", receiverURL)
	fmt.Println("Zeit     | 4G Band | RSRP4G | SINR4G | CQI | 5G Band | SSB-RSRP | SSB-SINR | CQI5G | Rank | Grade | Peak-SINR | Peak-RSRP")
	fmt.Println("---------+---------+--------+--------+-----+---------+----------+----------+-------+------+-------+-----------+----------")

	bestSINR := -999.0
	bestRSRP := -999.0
	prevSINR := -999.0

	pollOnce := func() {
		rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		st := netdev.PollReceiver(rCtx, receiverURL)
		cancel()
		ts := time.Now().Format("15:04:05")
		if !st.Reachable {
			fmt.Printf("%s | Empfänger nicht erreichbar: %s\n", ts, st.Error)
			return
		}
		arrow := " "
		if sinr, err := strconv.ParseFloat(strings.TrimSpace(st.SINR5G), 64); err == nil {
			if prevSINR > -900 {
				if sinr > prevSINR+0.2 {
					arrow = "↑"
				} else if sinr < prevSINR-0.2 {
					arrow = "↓"
				}
			}
			prevSINR = sinr
			if sinr > bestSINR {
				bestSINR = sinr
			}
		}
		if rsrp, err := strconv.ParseFloat(strings.TrimSpace(st.RSRP5G), 64); err == nil && rsrp > bestRSRP {
			bestRSRP = rsrp
		}
		peakS := "-"
		if bestSINR > -900 {
			peakS = fmt.Sprintf("%.1fdB", bestSINR)
		}
		peakR := "-"
		if bestRSRP > -900 {
			peakR = fmt.Sprintf("%.1fdBm", bestRSRP)
		}
		fmt.Printf("%s | %-7s | %6s | %6s | %3s | %-7s | %8s | %7s%s | %5s | %4s | %-5s | %9s | %9s\n",
			ts, st.Band4G, st.RSRP4G, st.SINR4G, st.CQI4G,
			st.Band5G, st.RSRP5G, st.SINR5G, arrow, st.CQI5G, st.Rank5G, st.SignalGrade5G,
			peakS, peakR)
	}

	pollOnce()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pollOnce()
		}
	}
}
