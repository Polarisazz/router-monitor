package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type historyFile struct {
	Points []HistoryPoint `json:"points"`
}

func (s *sampler) setHistoryFile(path string) {
	if path == "" || s.demo {
		return
	}
	s.mu.Lock()
	s.historyFile = path
	s.mu.Unlock()
	s.loadHistory()
}

func (s *sampler) loadHistory() {
	s.mu.Lock()
	path := s.historyFile
	s.mu.Unlock()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var stored historyFile
	if err := json.Unmarshal(data, &stored); err != nil {
		logLine("历史文件损坏，已忽略：%v", err)
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour).Unix()
	points := make([]HistoryPoint, 0, len(stored.Points))
	for _, p := range stored.Points {
		if p.TS >= cutoff {
			points = append(points, p)
		}
	}
	sort.Slice(points, func(i, j int) bool { return points[i].TS < points[j].TS })
	s.mu.Lock()
	s.historyPoints = points
	if len(points) > 0 {
		s.historyLastPoint = time.Unix(points[len(points)-1].TS, 0)
	}
	s.mu.Unlock()
}

func makeHistoryPoint(now time.Time, snap Snapshot) HistoryPoint {
	maxTemp := 0.0
	for _, item := range snap.CPU.Temp {
		if len(item) < 2 {
			continue
		}
		if v, ok := item[1].(float64); ok && v > maxTemp {
			maxTemp = v
		}
	}
	return HistoryPoint{
		TS: now.Unix(), CPU: snap.CPU.Usage, Mem: snap.Memory.Percent,
		RX: snap.Network.PrimaryRXRate, TX: snap.Network.PrimaryTXRate,
		Temp: round(maxTemp, 1), Conntrack: snap.Network.ConntrackCount,
	}
}

func (s *sampler) appendHistoryPoint(now time.Time, snap Snapshot) {
	s.mu.Lock()
	if s.historyFile == "" {
		s.mu.Unlock()
		return
	}
	if !s.historyLastPoint.IsZero() && now.Sub(s.historyLastPoint) < time.Minute {
		s.mu.Unlock()
		return
	}
	point := makeHistoryPoint(now, snap)
	s.historyPoints = append(s.historyPoints, point)
	s.historyLastPoint = now
	cutoff := now.Add(-24 * time.Hour).Unix()
	first := 0
	for first < len(s.historyPoints) && s.historyPoints[first].TS < cutoff {
		first++
	}
	if first > 0 {
		s.historyPoints = append([]HistoryPoint(nil), s.historyPoints[first:]...)
	}
	needSave := s.historyLastSave.IsZero() || now.Sub(s.historyLastSave) >= 5*time.Minute
	if needSave {
		s.historyLastSave = now
	}
	s.mu.Unlock()
	if needSave {
		s.saveHistory()
	}
}

func (s *sampler) saveHistory() {
	s.mu.Lock()
	path := s.historyFile
	points := append([]HistoryPoint(nil), s.historyPoints...)
	s.mu.Unlock()
	if path == "" {
		return
	}
	data, err := json.Marshal(historyFile{Points: points})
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

func (s *sampler) historyFor(rangeName string) []HistoryPoint {
	bucket := 60
	switch rangeName {
	case "6h":
		bucket = 300
	case "24h":
		bucket = 900
	default:
		rangeName = "1h"
	}
	seconds := map[string]int{"1h": 3600, "6h": 21600, "24h": 86400}[rangeName]
	cutoff := time.Now().Add(-time.Duration(seconds) * time.Second).Unix()
	s.mu.Lock()
	source := append([]HistoryPoint(nil), s.historyPoints...)
	s.mu.Unlock()
	filtered := source[:0]
	for _, p := range source {
		if p.TS >= cutoff {
			filtered = append(filtered, p)
		}
	}
	if len(filtered) == 0 {
		return []HistoryPoint{}
	}
	type aggregate struct {
		sum     HistoryPoint
		count   float64
		maxTemp float64
		maxConn int
		lastTS  int64
	}
	groups := map[int64]*aggregate{}
	order := []int64{}
	for _, p := range filtered {
		key := (p.TS / int64(bucket)) * int64(bucket)
		g := groups[key]
		if g == nil {
			g = &aggregate{lastTS: p.TS}
			groups[key] = g
			order = append(order, key)
		}
		g.sum.CPU += p.CPU
		g.sum.Mem += p.Mem
		g.sum.RX += p.RX
		g.sum.TX += p.TX
		g.sum.Temp += p.Temp
		g.maxTemp = maxFloat(g.maxTemp, p.Temp)
		g.maxConn = maxInt(g.maxConn, p.Conntrack)
		g.count++
		g.lastTS = p.TS
	}
	out := make([]HistoryPoint, 0, len(order))
	for _, key := range order {
		g := groups[key]
		if g == nil || g.count == 0 {
			continue
		}
		out = append(out, HistoryPoint{
			TS: key, CPU: round(g.sum.CPU/g.count, 2), Mem: round(g.sum.Mem/g.count, 2),
			RX: round(g.sum.RX/g.count, 0), TX: round(g.sum.TX/g.count, 0),
			Temp: round(g.maxTemp, 1), Conntrack: g.maxConn,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

func historyCSV(points []HistoryPoint) string {
	var b strings.Builder
	b.WriteString("time,cpu_percent,mem_percent,rx_bytes_per_sec,tx_bytes_per_sec,max_temp_c,conntrack\n")
	for _, p := range points {
		b.WriteString(time.Unix(p.TS, 0).Format("2006-01-02 15:04:05"))
		b.WriteByte(',')
		b.WriteString(strconv.FormatFloat(p.CPU, 'f', 2, 64))
		b.WriteByte(',')
		b.WriteString(strconv.FormatFloat(p.Mem, 'f', 2, 64))
		b.WriteByte(',')
		b.WriteString(strconv.FormatFloat(p.RX, 'f', 0, 64))
		b.WriteByte(',')
		b.WriteString(strconv.FormatFloat(p.TX, 'f', 0, 64))
		b.WriteByte(',')
		b.WriteString(strconv.FormatFloat(p.Temp, 'f', 1, 64))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(p.Conntrack))
		b.WriteByte('\n')
	}
	return b.String()
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (s *sampler) historyCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.historyPoints)
}

func historyFileName(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "history.json")
}

func historyRangeLabel(seconds int) string {
	return fmt.Sprintf("%d 秒", seconds)
}
