package main

import (
	"testing"
	"time"
)

func alertTestSnapshot(temp float64, diskPercent float64, conntrack int) Snapshot {
	return Snapshot{
		CPU: CPU{Temp: []TempPoint{{"cpu", temp}}},
		Disk: []Disk{
			{Mount: "/data", FSType: "ext4", Percent: diskPercent},
			{Mount: "/", FSType: "squashfs", Percent: 100, ReadOnly: true},
			{Mount: "/tmp", FSType: "tmpfs", Percent: 100},
		},
		Network: Network{
			WAN: "wan", WANState: "up", WANReason: "正常",
			ConntrackCount: conntrack, ConntrackMax: 1000,
		},
	}
}

func TestAlertsTriggerRecoverAndDedupe(t *testing.T) {
	s := newSampler(true, time.Second)
	s.cfg = config{AlertTempC: 80, AlertDiskPercent: 90, AlertConntrackPercent: 90}
	now := time.Now()

	alerts := s.evaluateAlerts(now, alertTestSnapshot(91, 95, 950))
	if len(alerts) != 3 {
		t.Fatalf("alerts=%d, want 3: %+v", len(alerts), alerts)
	}
	for _, alert := range alerts {
		if !alert.Active {
			t.Fatalf("initial alert not active: %+v", alert)
		}
	}

	alerts = s.evaluateAlerts(now.Add(time.Second), alertTestSnapshot(92, 96, 960))
	if len(alerts) != 3 {
		t.Fatalf("duplicate alerts were appended: %+v", alerts)
	}

	alerts = s.evaluateAlerts(now.Add(2*time.Second), alertTestSnapshot(70, 20, 100))
	if len(alerts) != 6 {
		t.Fatalf("recovery alerts=%d, want 6 total: %+v", len(alerts), alerts)
	}
	recovered := 0
	for _, alert := range alerts[3:] {
		if alert.Active {
			t.Fatalf("recovery event is active: %+v", alert)
		}
		recovered++
	}
	if recovered != 3 {
		t.Fatalf("recovered=%d, want 3", recovered)
	}

	alerts = s.evaluateAlerts(now.Add(3*time.Second), alertTestSnapshot(70, 20, 100))
	if len(alerts) != 6 {
		t.Fatalf("recovery was not deduplicated: %+v", alerts)
	}
}

func TestAlertsIgnoreReadOnlyAndTmpDisks(t *testing.T) {
	s := newSampler(true, time.Second)
	s.cfg = config{AlertDiskPercent: 90}
	snap := alertTestSnapshot(40, 10, 0)
	snap.Network.WAN = ""
	alerts := s.evaluateAlerts(time.Now(), snap)
	if len(alerts) != 0 {
		t.Fatalf("unexpected disk alerts: %+v", alerts)
	}
}

func TestAlertClearsWhenDiskDisappears(t *testing.T) {
	s := newSampler(true, time.Second)
	s.cfg = config{AlertDiskPercent: 90}
	now := time.Now()
	s.evaluateAlerts(now, alertTestSnapshot(40, 95, 0))

	snap := alertTestSnapshot(40, 10, 0)
	snap.Disk = nil
	snap.Network.WAN = ""
	alerts := s.evaluateAlerts(now.Add(time.Second), snap)
	if len(alerts) != 2 {
		t.Fatalf("alerts=%d, want active + recovery: %+v", len(alerts), alerts)
	}
	last := alerts[len(alerts)-1]
	if last.Active || last.Title != "告警项已恢复" {
		t.Fatalf("unexpected recovery: %+v", last)
	}
}

func TestMaxTempValue(t *testing.T) {
	got := maxTempValue([]TempPoint{
		{"cpu", 42.5},
		{"wifi", 61.0},
		{"broken"},
		{"bad", "not-a-number"},
	})
	if got != 61 {
		t.Fatalf("maxTempValue=%v, want 61", got)
	}
}
