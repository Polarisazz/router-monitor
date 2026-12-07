package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const trafficDateLayout = "2006-01-02"

type trafficCounter struct {
	RX uint64 `json:"rx"`
	TX uint64 `json:"tx"`
}

type trafficTotals struct {
	RX    uint64 `json:"rx"`
	TX    uint64 `json:"tx"`
	Total uint64 `json:"total"`
}

type trafficDay struct {
	Date  string `json:"date"`
	RX    uint64 `json:"rx"`
	TX    uint64 `json:"tx"`
	Total uint64 `json:"total"`
}

type trafficSummary struct {
	Since string        `json:"since"`
	Days  int           `json:"days"`
	Today trafficTotals `json:"today"`
	Week  trafficTotals `json:"week"`
	Month trafficTotals `json:"month"`
	Year  trafficTotals `json:"year"`
	All   trafficTotals `json:"all"`
}

type trafficLast struct {
	Interface string `json:"interface"`
	RX        uint64 `json:"rx"`
	TX        uint64 `json:"tx"`
	TS        int64  `json:"ts"`
}

type trafficLedger struct {
	Version int                       `json:"version"`
	Since   string                    `json:"since"`
	Days    map[string]trafficCounter `json:"days"`
	Last    trafficLast               `json:"last"`
}

type trafficReport struct {
	From    string         `json:"from"`
	To      string         `json:"to"`
	Since   string         `json:"since"`
	RX      uint64         `json:"rx"`
	TX      uint64         `json:"tx"`
	Total   uint64         `json:"total"`
	Days    []trafficDay   `json:"days"`
	Summary trafficSummary `json:"summary"`
}

func trafficFileName(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "traffic.json")
}

func trafficDayKey(t time.Time) string {
	return t.Local().Format(trafficDateLayout)
}

func (s *sampler) setTrafficFile(path string) {
	if path == "" || s.demo {
		return
	}
	s.trafficMu.Lock()
	s.trafficFile = path
	if s.trafficDays == nil {
		s.trafficDays = map[string]trafficCounter{}
	}
	s.trafficMu.Unlock()
	s.loadTraffic()
}

func (s *sampler) loadTraffic() {
	s.trafficMu.Lock()
	path := s.trafficFile
	s.trafficMu.Unlock()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var stored trafficLedger
	if err := json.Unmarshal(data, &stored); err != nil {
		logLine("流量账本损坏，已重新开始累计：%v", err)
		return
	}
	days := make(map[string]trafficCounter, len(stored.Days))
	for key, value := range stored.Days {
		if _, err := time.ParseInLocation(trafficDateLayout, key, time.Local); err != nil {
			continue
		}
		days[key] = value
	}
	s.trafficMu.Lock()
	s.trafficDays = days
	s.trafficSince = stored.Since
	s.trafficLast = stored.Last
	s.trafficMu.Unlock()
}

// recordTraffic adds the WAN counter delta to the local-day bucket. The first
// sample after startup only establishes a baseline; if an interface counter
// goes backwards (reboot or PPPoE re-dial) the new value becomes the baseline.
func (s *sampler) recordTraffic(now time.Time, iface string, rx, tx uint64) {
	if iface == "" {
		return
	}
	s.trafficMu.Lock()
	if s.trafficFile == "" {
		s.trafficMu.Unlock()
		return
	}
	if s.trafficDays == nil {
		s.trafficDays = map[string]trafficCounter{}
	}
	if s.trafficSince == "" {
		s.trafficSince = trafficDayKey(now)
	}
	last := s.trafficLast
	if last.Interface != iface || last.TS == 0 {
		s.trafficLast = trafficLast{Interface: iface, RX: rx, TX: tx, TS: now.Unix()}
		s.trafficDirty = true
	} else {
		rxDelta := counterDelta(rx, last.RX)
		txDelta := counterDelta(tx, last.TX)
		if rxDelta > 0 || txDelta > 0 {
			key := trafficDayKey(now)
			day := s.trafficDays[key]
			day.RX += rxDelta
			day.TX += txDelta
			s.trafficDays[key] = day
			s.trafficDirty = true
		}
		s.trafficLast = trafficLast{Interface: iface, RX: rx, TX: tx, TS: now.Unix()}
	}
	needSave := s.trafficDirty && (s.trafficLastSave.IsZero() || now.Sub(s.trafficLastSave) >= time.Minute)
	if needSave {
		s.trafficLastSave = now
	}
	s.trafficMu.Unlock()
	if needSave {
		s.saveTraffic()
	}
}

func (s *sampler) saveTraffic() {
	s.trafficMu.Lock()
	path := s.trafficFile
	since := s.trafficSince
	last := s.trafficLast
	days := make(map[string]trafficCounter, len(s.trafficDays))
	for key, value := range s.trafficDays {
		days[key] = value
	}
	s.trafficDirty = false
	s.trafficMu.Unlock()
	if path == "" {
		return
	}
	data, err := json.Marshal(trafficLedger{Version: 1, Since: since, Days: days, Last: last})
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

func (s *sampler) trafficSummary(now time.Time) trafficSummary {
	s.trafficMu.Lock()
	since := s.trafficSince
	days := make(map[string]trafficCounter, len(s.trafficDays))
	for key, value := range s.trafficDays {
		days[key] = value
	}
	s.trafficMu.Unlock()

	local := now.Local()
	today := trafficDayKey(local)
	weekday := int(local.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	weekStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, -(weekday - 1))
	monthStart := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.Local)
	yearStart := time.Date(local.Year(), 1, 1, 0, 0, 0, 0, time.Local)
	weekKey, monthKey, yearKey := trafficDayKey(weekStart), trafficDayKey(monthStart), trafficDayKey(yearStart)

	var out trafficSummary
	out.Since = since
	out.Days = len(days)
	for key, value := range days {
		if key >= today {
			out.Today.RX += value.RX
			out.Today.TX += value.TX
		}
		if key >= weekKey {
			out.Week.RX += value.RX
			out.Week.TX += value.TX
		}
		if key >= monthKey {
			out.Month.RX += value.RX
			out.Month.TX += value.TX
		}
		if key >= yearKey {
			out.Year.RX += value.RX
			out.Year.TX += value.TX
		}
		out.All.RX += value.RX
		out.All.TX += value.TX
	}
	out.Today.Total = out.Today.RX + out.Today.TX
	out.Week.Total = out.Week.RX + out.Week.TX
	out.Month.Total = out.Month.RX + out.Month.TX
	out.Year.Total = out.Year.RX + out.Year.TX
	out.All.Total = out.All.RX + out.All.TX
	return out
}

func (s *sampler) trafficReportFor(from, to string, now time.Time) (trafficReport, error) {
	if from == "" {
		s.trafficMu.Lock()
		from = s.trafficSince
		s.trafficMu.Unlock()
		if from == "" {
			from = trafficDayKey(now)
		}
	}
	if to == "" {
		to = trafficDayKey(now)
	}
	fromTime, err := time.ParseInLocation(trafficDateLayout, from, time.Local)
	if err != nil {
		return trafficReport{}, fmt.Errorf("开始日期格式应为 YYYY-MM-DD")
	}
	toTime, err := time.ParseInLocation(trafficDateLayout, to, time.Local)
	if err != nil {
		return trafficReport{}, fmt.Errorf("结束日期格式应为 YYYY-MM-DD")
	}
	if fromTime.After(toTime) {
		return trafficReport{}, fmt.Errorf("开始日期不能晚于结束日期")
	}

	s.trafficMu.Lock()
	since := s.trafficSince
	days := make(map[string]trafficCounter, len(s.trafficDays))
	for key, value := range s.trafficDays {
		days[key] = value
	}
	s.trafficMu.Unlock()

	keys := make([]string, 0, len(days))
	for key := range days {
		if key >= from && key <= to {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	out := trafficReport{From: from, To: to, Since: since, Days: make([]trafficDay, 0, len(keys))}
	for _, key := range keys {
		value := days[key]
		out.RX += value.RX
		out.TX += value.TX
		out.Days = append(out.Days, trafficDay{Date: key, RX: value.RX, TX: value.TX, Total: value.RX + value.TX})
	}
	out.Total = out.RX + out.TX
	out.Summary = s.trafficSummary(now)
	return out, nil
}
