package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testDeviceConntrackLine(upload, download uint64) string {
	return fmt.Sprintf("ipv4 2 tcp 6 431999 ESTABLISHED "+
		"src=192.168.31.20 dst=1.1.1.1 sport=50000 dport=443 packets=10 bytes=%d "+
		"src=1.1.1.1 dst=192.168.31.20 sport=443 dport=50000 packets=20 bytes=%d "+
		"[ASSURED] mark=0 use=1", upload, download)
}

func TestDeviceTrafficSamplesDelta(t *testing.T) {
	prev := map[string]deviceFlowBytes{}
	deltas, next := deviceTrafficSamples(testDeviceConntrackLine(1000, 4000), prev)
	if len(deltas) != 0 {
		t.Fatalf("baseline should not invent traffic: %+v", deltas)
	}
	deltas, next = deviceTrafficSamples(testDeviceConntrackLine(3000, 7000), next)
	got := deltas["192.168.31.20"]
	if got.RX != 3000 || got.TX != 2000 {
		t.Fatalf("unexpected deltas: %+v", got)
	}
	if len(next) != 1 {
		t.Fatalf("unexpected flow count: %d", len(next))
	}
}

func TestDeviceTrafficSamplesCountsSNATDownload(t *testing.T) {
	line := func(upload, download uint64) string {
		return fmt.Sprintf("ipv4 2 tcp 6 431999 ESTABLISHED "+
			"src=192.168.31.20 dst=1.1.1.1 sport=50000 dport=443 packets=10 bytes=%d "+
			"src=1.1.1.1 dst=203.0.113.10 sport=443 dport=50000 packets=20 bytes=%d "+
			"[ASSURED] mark=0 use=1", upload, download)
	}
	deltas, next := deviceTrafficSamples(line(1000, 4000), map[string]deviceFlowBytes{})
	if len(deltas) != 0 {
		t.Fatalf("baseline should not invent traffic: %+v", deltas)
	}
	deltas, _ = deviceTrafficSamples(line(3000, 7000), next)
	got := deltas["192.168.31.20"]
	if got.RX != 3000 || got.TX != 2000 {
		t.Fatalf("unexpected SNAT deltas: %+v", got)
	}
}

func TestDeviceTrafficSamplesTailscale(t *testing.T) {
	line := func(upload, download uint64) string {
		return fmt.Sprintf("ipv4 2 tcp 6 431999 ESTABLISHED "+
			"src=100.110.110.20 dst=1.1.1.1 sport=50000 dport=443 packets=10 bytes=%d "+
			"src=1.1.1.1 dst=100.110.110.20 sport=443 dport=50000 packets=20 bytes=%d "+
			"[ASSURED] mark=0 use=1", upload, download)
	}
	deltas, next := deviceTrafficSamples(line(1000, 4000), map[string]deviceFlowBytes{})
	if len(deltas) != 0 {
		t.Fatalf("baseline should not invent traffic: %+v", deltas)
	}
	deltas, _ = deviceTrafficSamples(line(3000, 7000), next)
	got := deltas["100.110.110.20"]
	if got.RX != 3000 || got.TX != 2000 {
		t.Fatalf("unexpected Tailscale deltas: %+v", got)
	}
}

func TestDeviceTrafficPrefersWiFiCounters(t *testing.T) {
	s := newSampler(false, time.Second)
	s.cfg.Timezone = "UTC"
	s.setDeviceTrafficFile(filepath.Join(testDir(t), "device-traffic.json"))
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	mac := "aa:bb:cc:dd:ee:20"
	devices := DeviceSummary{Devices: []Device{{
		IP: "192.168.31.20", MAC: mac, Hostname: "phone", Scope: "lan",
	}}}
	wifi := func(download, upload uint64) WiFiInfo {
		return WiFiInfo{Clients: []WiFiClient{{
			MAC: mac, IP: "192.168.31.20", Hostname: "phone",
			RXBytes: upload, TXBytes: download, TrafficAvailable: true,
		}}}
	}
	s.recordDeviceTrafficSamples(now, devices, wifi(4000, 1000), testDeviceConntrackLine(9000, 9000))
	s.recordDeviceTrafficSamples(now.Add(time.Second), devices, wifi(7000, 3000), testDeviceConntrackLine(99000, 99000))

	summary := s.deviceTrafficSummaries(now.Add(time.Second))
	if len(summary) != 1 || summary[0].Today.RX != 3000 || summary[0].Today.TX != 2000 {
		t.Fatalf("wifi counters were not used: %+v", summary)
	}
}

func TestDeviceTrafficLedgerPersistenceAndReport(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "device-traffic.json")
	s := newSampler(false, time.Second)
	s.cfg.Timezone = "UTC"
	s.setDeviceTrafficFile(path)
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	devices := DeviceSummary{Devices: []Device{{
		IP: "192.168.31.20", MAC: "aa:bb:cc:dd:ee:20",
		Hostname: "phone", Scope: "lan",
	}}}

	s.recordDeviceTrafficSamples(now, DeviceSummary{}, WiFiInfo{}, testDeviceConntrackLine(1000, 4000))
	s.recordDeviceTrafficSamples(now.Add(time.Second), devices, WiFiInfo{}, testDeviceConntrackLine(3000, 7000))
	s.saveDeviceTraffic()

	summary := s.deviceTrafficSummaries(now.Add(time.Second))
	if len(summary) != 1 || summary[0].Key != "aa:bb:cc:dd:ee:20" ||
		summary[0].Today.RX != 3000 || summary[0].Today.TX != 2000 {
		t.Fatalf("unexpected device summary: %+v", summary)
	}
	report, err := s.deviceTrafficReportFor("aa:bb:cc:dd:ee:20", "2026-12-13", "2026-12-13", now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if report.RX != 3000 || report.TX != 2000 || report.Total != 5000 ||
		report.Device == nil || report.Device.Hostname != "phone" || len(report.Days) != 1 {
		t.Fatalf("unexpected device report: %+v", report)
	}

	reloaded := newSampler(false, time.Second)
	reloaded.cfg.Timezone = "UTC"
	reloaded.setDeviceTrafficFile(path)
	summary = reloaded.deviceTrafficSummaries(now.Add(time.Second))
	if len(summary) != 1 || summary[0].All.Total != 5000 {
		t.Fatalf("unexpected reloaded summary: %+v", summary)
	}
}

func TestDeviceTrafficAPI(t *testing.T) {
	dir := testDir(t)
	webDir := filepath.Join(dir, "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html><title>traffic</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSampler(false, time.Second)
	s.cfg.Timezone = "UTC"
	s.setDeviceTrafficFile(filepath.Join(dir, "device-traffic.json"))
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	devices := DeviceSummary{Devices: []Device{{
		IP: "192.168.31.20", MAC: "aa:bb:cc:dd:ee:20", Hostname: "phone", Scope: "lan",
	}}}
	s.recordDeviceTrafficSamples(now, devices, WiFiInfo{}, testDeviceConntrackLine(1000, 4000))
	s.recordDeviceTrafficSamples(now.Add(time.Second), devices, WiFiInfo{}, testDeviceConntrackLine(3000, 7000))

	handler := makeMuxWithOptions(s, webDir, "", appPaths{DataDir: dir})
	req := httptest.NewRequest(http.MethodGet,
		"/api/traffic?from=2026-12-13&to=2026-12-13&device=aa%3Abb%3Acc%3Add%3Aee%3A20", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload trafficReport
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Device == nil || payload.Device.Hostname != "phone" || payload.Total != 5000 ||
		len(payload.Devices) != 1 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}
