package netdev

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPollReceiverParsesRFAndRedactsPII(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Info/Device":
			_, _ = w.Write([]byte(`{
				"result":"OK",
				"device":{
					"ModelName":"5G-EmpfaengerSE",
					"ProductClass":"DT5GR2A",
					"FWVersion":"010146.1.0.002",
					"SerialNumber":"SECRET_SERIAL_999"
				}
			}`))
		case "/Status/Connection":
			_, _ = w.Write([]byte(`{
				"result":"OK",
				"device":{
					"Operator":"Telekom.de",
					"CellularUsage":"5GNSA",
					"AntennaMode":"0",
					"StatusLTE":"1",
					"Status5G":"1",
					"IPv4Address":"198.51.100.1",
					"IPv6Address":"2001:db8:1234::1",
					"IMSI":"262019999999999",
					"UplinkRate":"1.25",
					"DownlinkRate":"18.50",
					"conn_4G":{
						"Band":"LTE1800",
						"RSRP":"-92.0",
						"RSRQ":"-9.0",
						"SINR":"24.0",
						"CQI":"15",
						"DownlinkRank":"1",
						"CellID":"SECRET_CELL_4G",
						"PCI":"123",
						"TAC":"9999"
					},
					"conn_5G":{
						"Band":"NR2100",
						"SSB-RSRP":"-84.0",
						"SSB-RSRQ":"-10.0",
						"SSB-SINR":"12.5",
						"CQI":"12",
						"DownlinkRank":"2",
						"NR-ARFCN":"431070",
						"CellID":"SECRET_CELL_5G",
						"PCI":"456"
					}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := PollReceiver(context.Background(), srv.URL)
	if !st.Reachable {
		t.Fatalf("expected reachable=true, got error=%q", st.Error)
	}
	if st.Band4G != "LTE1800" || st.RSRP4G != "-92.0" || st.SINR4G != "24.0" || st.CQI4G != "15" || st.Rank4G != "1" {
		t.Fatalf("unexpected 4G RF fields: %+v", st)
	}
	if st.Band5G != "NR2100" || st.RSRP5G != "-84.0" || st.SINR5G != "12.5" || st.CQI5G != "12" || st.Rank5G != "2" || st.NRARFCN != "431070" {
		t.Fatalf("unexpected 5G RF fields: %+v", st)
	}
	if st.SignalGrade5G != "good" {
		t.Fatalf("expected signal_grade_5g=good, got %q", st.SignalGrade5G)
	}

	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("json marshal failed: %v", err)
	}
	s := string(raw)
	for _, forbidden := range []string{"SECRET_SERIAL_999", "SECRET_CELL_4G", "SECRET_CELL_5G", "198.51.100.1", "2001:db8:1234", "262019999999999"} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("PII %q leaked into ReceiverStatus JSON: %s", forbidden, s)
		}
	}
}

func TestComputeSignalGrade5G(t *testing.T) {
	tests := []struct {
		rsrp string
		sinr string
		cqi  string
		want string
	}{
		{"-84.0", "12.5", "12", "good"},
		{"-80.0", "-14.0", "11", "good"},  // DSS strong RSRP + high CQI despite negative SSB-SINR
		{"-94.0", "-14.8", "10", "fair"},  // DSS medium RSRP + decent CQI
		{"-108.0", "-12.0", "5", "poor"},
		{"-95.0", "-14.0", "5", "poor"},
		{"0.0", "0.0", "0", ""},
	}
	for _, tc := range tests {
		if got := computeSignalGrade5G(tc.rsrp, tc.sinr, tc.cqi); got != tc.want {
			t.Errorf("computeSignalGrade5G(%q, %q, %q) = %q, want %q", tc.rsrp, tc.sinr, tc.cqi, got, tc.want)
		}
	}
}
