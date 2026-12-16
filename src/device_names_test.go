package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeviceNamesOverrideModelAndDHCP(t *testing.T) {
	s := newSampler(false, time.Second)
	mac := "aa:bb:cc:dd:ee:70"
	summary := DeviceSummary{
		Available: true,
		Devices: []Device{
			{IP: "192.168.31.70", MAC: mac, Hostname: "dhcp-name", Model: "Xiaomi Router", Scope: "lan"},
			{IP: "100.110.110.8", Hostname: "tailscale-node", Scope: "routed"},
		},
	}
	if err := s.setDeviceName(mac, "192.168.31.70", "书房电脑"); err != nil {
		t.Fatal(err)
	}
	if err := s.setDeviceName("", "100.110.110.8", "Tailscale 节点"); err != nil {
		t.Fatal(err)
	}

	out := s.applyDeviceNames(summary)
	if out.Devices[0].ManualHostname != "书房电脑" {
		t.Fatalf("manual name=%q", out.Devices[0].ManualHostname)
	}
	if out.Devices[1].ManualHostname != "Tailscale 节点" {
		t.Fatalf("IP manual name=%q", out.Devices[1].ManualHostname)
	}
	if summary.Devices[0].ManualHostname != "" {
		t.Fatal("applyDeviceNames mutated the original slice")
	}

	if err := s.setDeviceName(mac, "192.168.31.70", ""); err != nil {
		t.Fatal(err)
	}
	out = s.applyDeviceNames(summary)
	if out.Devices[0].ManualHostname != "" {
		t.Fatalf("cleared name=%q", out.Devices[0].ManualHostname)
	}
	if out.Devices[0].Model != "Xiaomi Router" || out.Devices[0].Hostname != "dhcp-name" {
		t.Fatalf("automatic name data changed: %+v", out.Devices[0])
	}
}

func TestDeviceNamesPersist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "device-names.json")
	mac := "aa:bb:cc:dd:ee:71"

	first := newSampler(false, time.Second)
	first.setDeviceNameFile(path)
	if err := first.setDeviceName(mac, "192.168.31.71", "客厅电视"); err != nil {
		t.Fatal(err)
	}
	if err := first.setDeviceName("", "100.110.110.9", "远端节点"); err != nil {
		t.Fatal(err)
	}

	reloaded := newSampler(false, time.Second)
	reloaded.setDeviceNameFile(path)
	out := reloaded.applyDeviceNames(DeviceSummary{Devices: []Device{
		{IP: "192.168.31.71", MAC: strings.ToUpper(mac), Model: "TV"},
		{IP: "100.110.110.9"},
	}})
	if out.Devices[0].ManualHostname != "客厅电视" ||
		out.Devices[1].ManualHostname != "远端节点" {
		t.Fatalf("persisted names=%+v", out.Devices)
	}
}

func TestDeviceNameValidation(t *testing.T) {
	if got, err := cleanManualDeviceName("  书房电脑  "); err != nil || got != "书房电脑" {
		t.Fatalf("clean name=%q err=%v", got, err)
	}
	if _, err := cleanManualDeviceName(strings.Repeat("名", maxDeviceNameRunes+1)); err == nil {
		t.Fatal("expected overlength name to fail")
	}
	if _, err := cleanManualDeviceName("客厅\n电视"); err == nil {
		t.Fatal("expected control character to fail")
	}
	if _, err := cleanDeviceMAC("not-a-mac"); err == nil {
		t.Fatal("expected invalid MAC to fail")
	}
	if _, err := cleanDeviceIP("999.1.1.1"); err == nil {
		t.Fatal("expected invalid IP to fail")
	}
}

func TestDeviceNameAPI(t *testing.T) {
	dir := t.TempDir()
	webDir := filepath.Join(dir, "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSampler(false, time.Second)
	s.setDeviceNameFile(deviceNameFileName(dir))
	mac := "aa:bb:cc:dd:ee:72"
	s.latest = Snapshot{Devices: DeviceSummary{
		Available: true,
		Devices: []Device{{
			IP: "192.168.31.72", MAC: mac, Hostname: "dhcp-name", Model: "Xiaomi TV", Scope: "lan",
		}},
	}}
	handler := makeMuxWithOptions(s, webDir, "ops-secret", appPaths{DataDir: dir})

	body, _ := json.Marshal(map[string]string{
		"mac": strings.ToUpper(mac), "ip": "192.168.31.72", "name": " 客厅电视 ",
	})
	rec := opsRequest(handler, http.MethodPost, "/api/device/name", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = opsRequest(handler, http.MethodGet, "/api/stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snap Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Devices.Devices[0].ManualHostname != "客厅电视" {
		t.Fatalf("stats device=%+v", snap.Devices.Devices[0])
	}

	rec = opsRequest(handler, http.MethodPost, "/api/device/name", []byte(`{"mac":"`+mac+`","name":""}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = opsRequest(handler, http.MethodGet, "/api/stats", nil)
	var cleared Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Devices.Devices[0].ManualHostname != "" {
		t.Fatalf("cleared device=%+v", cleared.Devices.Devices[0])
	}

	req := httptest.NewRequest(http.MethodGet, "/api/device/name", nil)
	bad := httptest.NewRecorder()
	handler.ServeHTTP(bad, req)
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status=%d", bad.Code)
	}
}
