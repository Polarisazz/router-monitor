package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryForAggregatesAndFilters(t *testing.T) {
	s := newSampler(true, time.Second)
	base := time.Now().Truncate(time.Minute).Add(-2 * time.Minute).Unix()
	s.historyPoints = []HistoryPoint{
		{TS: base, CPU: 20, Mem: 40, RX: 1000, TX: 100, Temp: 60, Conntrack: 10},
		{TS: base + 20, CPU: 40, Mem: 60, RX: 3000, TX: 300, Temp: 70, Conntrack: 20},
		{TS: base - 7200, CPU: 99, Mem: 99, RX: 9999, TX: 9999, Temp: 99, Conntrack: 99},
	}
	points := s.historyFor("1h")
	if len(points) != 1 {
		t.Fatalf("points=%d, want 1: %+v", len(points), points)
	}
	p := points[0]
	if p.CPU != 30 || p.Mem != 50 || p.RX != 2000 || p.TX != 200 ||
		p.Temp != 70 || p.Conntrack != 20 {
		t.Fatalf("unexpected aggregate: %+v", p)
	}
	if p.TS != (base/60)*60 {
		t.Fatalf("bucket timestamp=%d, want %d", p.TS, (base/60)*60)
	}
}

func TestHistoryForEmptyAndUnknownRange(t *testing.T) {
	s := newSampler(true, time.Second)
	if got := s.historyFor("24h"); len(got) != 0 {
		t.Fatalf("empty history returned %+v", got)
	}
	s.historyPoints = []HistoryPoint{{TS: time.Now().Unix(), CPU: 1}}
	if got := s.historyFor("bad-range"); len(got) != 1 {
		t.Fatalf("unknown range should fall back to 1h, got %+v", got)
	}
}

func TestHistoryCSV(t *testing.T) {
	ts := time.Unix(1760000000, 0).Unix()
	text := historyCSV([]HistoryPoint{{
		TS: ts, CPU: 12.34, Mem: 56.78, RX: 1000, TX: 2000, Temp: 48.5, Conntrack: 88,
	}})
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines=%d: %q", len(lines), text)
	}
	if lines[0] != "time,cpu_percent,mem_percent,rx_bytes_per_sec,tx_bytes_per_sec,max_temp_c,conntrack" {
		t.Fatalf("header=%q", lines[0])
	}
	if !strings.HasSuffix(lines[1], ",12.34,56.78,1000,2000,48.5,88") {
		t.Fatalf("row=%q", lines[1])
	}
}

func TestHistoryFileName(t *testing.T) {
	if got := historyFileName(""); got != "" {
		t.Fatalf("empty data dir=%q", got)
	}
	if got := historyFileName("/data/router-monitor"); got != filepath.Join("/data/router-monitor", "history.json") {
		t.Fatalf("history path=%q", got)
	}
}
