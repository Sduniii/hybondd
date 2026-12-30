package netdev

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ReceiverStatus holds a privacy-redacted status summary from the Telekom 5G-EmpfaengerSE.
type ReceiverStatus struct {
	Reachable     bool   `json:"reachable"`
	ModelName     string `json:"model_name,omitempty"`
	ProductClass  string `json:"product_class,omitempty"`
	FWVersion     string `json:"fw_version,omitempty"`
	Operator      string `json:"operator,omitempty"`
	CellularUsage string `json:"cellular_usage,omitempty"`
	AntennaMode   string `json:"antenna_mode,omitempty"`
	StatusLTE     string `json:"status_lte,omitempty"`
	Status5G      string `json:"status_5g,omitempty"`
	Band4G        string `json:"band_4g,omitempty"`
	RSRP4G        string `json:"rsrp_4g,omitempty"`
	RSRQ4G        string `json:"rsrq_4g,omitempty"`
	SINR4G        string `json:"sinr_4g,omitempty"`
	CQI4G         string `json:"cqi_4g,omitempty"`
	Rank4G        string `json:"rank_4g,omitempty"`
	Band5G        string `json:"band_5g,omitempty"`
	RSRP5G        string `json:"rsrp_5g,omitempty"`
	RSRQ5G        string `json:"rsrq_5g,omitempty"`
	SINR5G        string `json:"sinr_5g,omitempty"`
	CQI5G         string `json:"cqi_5g,omitempty"`
	Rank5G        string `json:"rank_5g,omitempty"`
	NRARFCN       string `json:"nr_arfcn,omitempty"`
	SignalGrade5G string `json:"signal_grade_5g,omitempty"`
	UplinkRate    string `json:"uplink_rate,omitempty"`
	DownlinkRate  string `json:"downlink_rate,omitempty"`
	LastPolled    string `json:"last_polled,omitempty"`
	Error         string `json:"error,omitempty"`
}

// PollReceiver queries /Info/Device and /Status/Connection on the 5G receiver (redacting SIM/Cell PII).
func PollReceiver(ctx context.Context, baseURL string) ReceiverStatus {
	st := ReceiverStatus{
		LastPolled: time.Now().UTC().Format(time.RFC3339),
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		return st
	}
	client := &http.Client{Timeout: 3 * time.Second}

	var devResp struct {
		Result string `json:"result"`
		Device struct {
			ModelName    string `json:"ModelName"`
			ProductClass string `json:"ProductClass"`
			FWVersion    string `json:"FWVersion"`
		} `json:"device"`
	}
	if err := getJSON(ctx, client, baseURL+"/Info/Device", &devResp); err != nil {
		st.Error = err.Error()
		return st
	}
	st.Reachable = true
	st.ModelName = devResp.Device.ModelName
	st.ProductClass = devResp.Device.ProductClass
	st.FWVersion = devResp.Device.FWVersion

	var connResp struct {
		Result string `json:"result"`
		Device struct {
			Operator      string `json:"Operator"`
			CellularUsage string `json:"CellularUsage"`
			AntennaMode   string `json:"AntennaMode"`
			StatusLTE     string `json:"StatusLTE"`
			Status5G      string `json:"Status5G"`
			UplinkRate    string `json:"UplinkRate"`
			DownlinkRate  string `json:"DownlinkRate"`
			Conn5G        struct {
				Band         string `json:"Band"`
				SSBRSRP      string `json:"SSB-RSRP"`
				SSBRSRQ      string `json:"SSB-RSRQ"`
				SSBSINR      string `json:"SSB-SINR"`
				CQI          string `json:"CQI"`
				DownlinkRank string `json:"DownlinkRank"`
				NRARFCN      string `json:"NR-ARFCN"`
			} `json:"conn_5G"`
			Conn4G struct {
				Band         string `json:"Band"`
				RSRP         string `json:"RSRP"`
				RSRQ         string `json:"RSRQ"`
				SINR         string `json:"SINR"`
				CQI          string `json:"CQI"`
				DownlinkRank string `json:"DownlinkRank"`
			} `json:"conn_4G"`
		} `json:"device"`
	}
	if err := getJSON(ctx, client, baseURL+"/Status/Connection", &connResp); err == nil {
		st.Operator = connResp.Device.Operator
		st.CellularUsage = connResp.Device.CellularUsage
		st.AntennaMode = connResp.Device.AntennaMode
		st.StatusLTE = connResp.Device.StatusLTE
		st.Status5G = connResp.Device.Status5G
		st.UplinkRate = connResp.Device.UplinkRate
		st.DownlinkRate = connResp.Device.DownlinkRate
		st.Band5G = connResp.Device.Conn5G.Band
		st.RSRP5G = connResp.Device.Conn5G.SSBRSRP
		st.RSRQ5G = connResp.Device.Conn5G.SSBRSRQ
		st.SINR5G = connResp.Device.Conn5G.SSBSINR
		st.CQI5G = connResp.Device.Conn5G.CQI
		st.Rank5G = connResp.Device.Conn5G.DownlinkRank
		st.NRARFCN = connResp.Device.Conn5G.NRARFCN
		st.Band4G = connResp.Device.Conn4G.Band
		st.RSRP4G = connResp.Device.Conn4G.RSRP
		st.RSRQ4G = connResp.Device.Conn4G.RSRQ
		st.SINR4G = connResp.Device.Conn4G.SINR
		st.CQI4G = connResp.Device.Conn4G.CQI
		st.Rank4G = connResp.Device.Conn4G.DownlinkRank
		st.SignalGrade5G = computeSignalGrade5G(st.RSRP5G, st.SINR5G, st.CQI5G)
	}
	return st
}

func computeSignalGrade5G(rsrpStr, sinrStr, cqiStr string) string {
	rsrp, errR := strconv.ParseFloat(strings.TrimSpace(rsrpStr), 64)
	if errR != nil || rsrp >= 0 {
		return ""
	}
	sinr, errS := strconv.ParseFloat(strings.TrimSpace(sinrStr), 64)
	cqi, errC := strconv.Atoi(strings.TrimSpace(cqiStr))
	if errS == nil {
		if sinr >= 10 && rsrp >= -90 {
			return "good"
		}
		if sinr >= 0 && rsrp >= -100 {
			return "fair"
		}
	}
	// On NR2100 DSS (e.g. DT5GR2A), SSB-SINR can report strongly negative values
	// despite clean data-channel quality (high CQI + strong SSB-RSRP).
	if errC == nil && cqi > 0 {
		if cqi >= 11 && rsrp >= -90 {
			return "good"
		}
		if cqi >= 8 && rsrp >= -100 {
			return "fair"
		}
	}
	if errS != nil && errC != nil {
		return ""
	}
	return "poor"
}

func getJSON(ctx context.Context, client *http.Client, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}
