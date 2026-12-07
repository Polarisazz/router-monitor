package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testTrafficSampler(t *testing.T) *sampler {
	t.Helper()
	dir := testDir(t)
	s := newSampler(false, time.Second)
	s.cfg.Timezone = "UTC"
	s.setTrafficFile(filepath.Join(dir, "traffic.json"))
	return s
}

func TestTrafficLedgerBaselineAndDelta(t *testing.T) {
	s := testTrafficSampler(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	s.recordTraffic(now, "pppoe-wan", 1000, 2000)
	if got := s.trafficSummary(now).Today.Total; got != 0 {
		t.Fatalf("baseline should not invent traffic, got %d", got)
	}
	s.recordTraffic(now.Add(time.Second), "pppoe-wan", 1600, 2600)
	summary := s.trafficSummary(now.Add(time.Second))
	if summary.Today.RX != 600 || summary.Today.TX != 600 || summary.Today.Total != 1200 {
		t.Fatalf("unexpected today totals: %+v", summary.Today)
	}
	if summary.Since != "2026-12-08" || summary.All.Total != 1200 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
}

func TestTrafficLedgerCounterResetAndMidnight(t *testing.T) {
	s := testTrafficSampler(t)
	day1 := time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC)
	s.recordTraffic(day1, "pppoe-wan", 5000, 5000)
	s.recordTraffic(day1.Add(10*time.Second), "pppoe-wan", 700, 900)
	if got := s.trafficSummary(day1).Today.Total; got != 0 {
		t.Fatalf("counter reset should not underflow, got %d", got)
	}
	day2 := time.Date(2026, 12, 9, 0, 0, 30, 0, time.UTC)
	s.recordTraffic(day2, "pppoe-wan", 1200, 1400)
	summary := s.trafficSummary(day2)
	if summary.Today.RX != 500 || summary.Today.TX != 500 {
		t.Fatalf("cross-midnight delta assigned wrong day: %+v", summary.Today)
	}
	report, err := s.trafficReportFor("2026-12-08", "2026-12-08", day2)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Days) != 0 || report.Total != 0 {
		t.Fatalf("unexpected day-1 report: %+v", report)
	}
	report, err = s.trafficReportFor("2026-12-09", "2026-12-09", day2)
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 1000 || len(report.Days) != 1 {
		t.Fatalf("unexpected day-2 report: %+v", report)
	}
}

func TestTrafficLedgerPersistence(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "traffic.json")
	s := newSampler(false, time.Second)
	s.cfg.Timezone = "UTC"
	s.setTrafficFile(path)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	s.recordTraffic(now, "pppoe-wan", 100, 200)
	s.recordTraffic(now.Add(time.Second), "pppoe-wan", 500, 900)
	s.saveTraffic()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("ledger not written: %v", err)
	}

	reloaded := newSampler(false, time.Second)
	reloaded.cfg.Timezone = "UTC"
	reloaded.setTrafficFile(path)
	summary := reloaded.trafficSummary(now)
	if summary.Since != "2026-12-08" || summary.All.RX != 400 || summary.All.TX != 700 {
		t.Fatalf("unexpected reloaded summary: %+v", summary)
	}
}

func TestTrafficLedgerTimezoneMigration(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "traffic.json")
	at := time.Date(2026, 12, 7, 16, 30, 0, 0, time.UTC)
	ledger := fmt.Sprintf(`{"version":1,"since":"2026-12-07","days":{"2026-12-07":{"rx":100,"tx":50}},"last":{"interface":"pppoe-wan","rx":5000,"tx":6000,"ts":%d}}`, at.Unix())
	if err := os.WriteFile(path, []byte(ledger), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSampler(false, time.Second)
	s.cfg.Timezone = "Asia/Shanghai"
	s.setTrafficFile(path)
	now := time.Date(2026, 12, 8, 0, 31, 0, 0, time.FixedZone("CST", 8*3600))
	summary := s.trafficSummary(now)
	if summary.Today.Total != 150 || summary.All.Total != 150 {
		t.Fatalf("legacy UTC bucket was not moved to local day: %+v", summary)
	}
	if summary.Since != "2026-12-08" {
		t.Fatalf("legacy since date was not moved to local day: %+v", summary)
	}
	report, err := s.trafficReportFor("2026-12-08", "2026-12-08", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Days) != 1 || report.Total != 150 {
		t.Fatalf("unexpected migrated report: %+v", report)
	}
}

func TestTrafficReportRangeValidationAndAPI(t *testing.T) {
	s := testTrafficSampler(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	s.recordTraffic(now, "pppoe-wan", 0, 0)
	s.recordTraffic(now.Add(time.Second), "pppoe-wan", 1024, 2048)
	if _, err := s.trafficReportFor("2026-12-09", "2026-12-08", now); err == nil {
		t.Fatal("expected from > to to fail")
	}
	if _, err := s.trafficReportFor("2026-13-01", "2026-12-08", now); err == nil {
		t.Fatal("expected invalid date to fail")
	}
	report, err := s.trafficReportFor("2026-12-08", "2026-12-08", now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 3072 || report.RX != 1024 || report.TX != 2048 || len(report.Days) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.Summary.All.Total != 3072 {
		t.Fatalf("unexpected embedded summary: %+v", report.Summary)
	}

	handler, _, _ := opsTestHandler(t)
	rec := opsRequest(handler, http.MethodGet, "/api/traffic?from=2026-12-01&to=2026-12-31", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("traffic status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload trafficReport
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.From != "2026-12-01" || payload.To != "2026-12-31" || payload.Days == nil {
		t.Fatalf("unexpected traffic payload: %+v", payload)
	}
	rec = opsRequest(handler, http.MethodGet, "/api/traffic?from=2026-12-31&to=2026-12-01", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid range status=%d body=%s", rec.Code, rec.Body.String())
	}
}
