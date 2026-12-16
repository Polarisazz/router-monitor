package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	trafficDateLayout          = "2006-01-02"
	deviceTrafficLedgerVersion = 2
)

var trafficZoneOffsets = map[string]int{
	"Asia/Shanghai":  8 * 3600,
	"Asia/Singapore": 8 * 3600,
	"Asia/Hong_Kong": 8 * 3600,
	"Asia/Macau":     8 * 3600,
	"Asia/Taipei":    8 * 3600,
	"Asia/Tokyo":     9 * 3600,
	"Asia/Seoul":     9 * 3600,
}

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
	From    string                 `json:"from"`
	To      string                 `json:"to"`
	Since   string                 `json:"since"`
	RX      uint64                 `json:"rx"`
	TX      uint64                 `json:"tx"`
	Total   uint64                 `json:"total"`
	Days    []trafficDay           `json:"days"`
	Summary trafficSummary         `json:"summary"`
	Device  *deviceTrafficSummary  `json:"device,omitempty"`
	Devices []deviceTrafficSummary `json:"devices,omitempty"`
}

type deviceTrafficEntry struct {
	MAC      string                    `json:"mac,omitempty"`
	IP       string                    `json:"ip,omitempty"`
	Hostname string                    `json:"hostname,omitempty"`
	Updated  int64                     `json:"updated,omitempty"`
	Days     map[string]trafficCounter `json:"days,omitempty"`
}

type deviceTrafficLedger struct {
	Version int                           `json:"version"`
	Since   string                        `json:"since"`
	Devices map[string]deviceTrafficEntry `json:"devices"`
}

type deviceTrafficSummary struct {
	Key      string        `json:"key"`
	MAC      string        `json:"mac,omitempty"`
	IP       string        `json:"ip,omitempty"`
	Hostname string        `json:"hostname,omitempty"`
	Days     int           `json:"days"`
	Updated  int64         `json:"updated,omitempty"`
	Today    trafficTotals `json:"today"`
	Week     trafficTotals `json:"week"`
	Month    trafficTotals `json:"month"`
	Year     trafficTotals `json:"year"`
	All      trafficTotals `json:"all"`
}

type deviceFlowBytes struct {
	RX uint64
	TX uint64
}

type trafficPeriodTotals struct {
	Today trafficTotals
	Week  trafficTotals
	Month trafficTotals
	Year  trafficTotals
	All   trafficTotals
}

func trafficFileName(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "traffic.json")
}

func deviceTrafficFileName(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "device-traffic.json")
}

func trafficLocation(name string) *time.Location {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Asia/Shanghai"
	}
	switch strings.ToLower(name) {
	case "local":
		return time.Local
	case "utc", "etc/utc", "utc+0", "gmt":
		return time.UTC
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	if offset, ok := trafficZoneOffset(name); ok {
		return time.FixedZone(name, offset)
	}
	return time.Local
}

func trafficZoneOffset(name string) (int, bool) {
	if offset, ok := trafficZoneOffsets[name]; ok {
		return offset, true
	}
	upper := strings.ToUpper(name)
	for _, prefix := range []string{"UTC", "GMT"} {
		if !strings.HasPrefix(upper, prefix) {
			continue
		}
		rest := strings.TrimSpace(upper[len(prefix):])
		sign := 1
		switch {
		case strings.HasPrefix(rest, "+"):
			rest = rest[1:]
		case strings.HasPrefix(rest, "-"):
			sign = -1
			rest = rest[1:]
		case rest == "":
			return 0, true
		default:
			continue
		}
		var hours, minutes int
		if strings.Contains(rest, ":") {
			_, _ = fmt.Sscanf(rest, "%d:%d", &hours, &minutes)
		} else {
			_, _ = fmt.Sscanf(rest, "%d", &hours)
		}
		return sign * (hours*3600 + minutes*60), true
	}
	return 0, false
}

func trafficDayKey(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return t.In(loc).Format(trafficDateLayout)
}

func (s *sampler) setTrafficFile(path string) {
	if path == "" || s.demo {
		return
	}
	s.trafficMu.Lock()
	s.trafficFile = path
	s.trafficZone = trafficLocation(s.cfg.Timezone)
	if s.trafficDays == nil {
		s.trafficDays = map[string]trafficCounter{}
	}
	s.trafficMu.Unlock()
	s.loadTraffic()
}

func (s *sampler) loadTraffic() {
	s.trafficMu.Lock()
	path := s.trafficFile
	loc := s.trafficZone
	s.trafficMu.Unlock()
	if path == "" {
		return
	}
	if loc == nil {
		loc = trafficLocation(s.cfg.Timezone)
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
		if _, err := time.ParseInLocation(trafficDateLayout, key, loc); err != nil {
			continue
		}
		days[key] = value
	}
	since := stored.Since
	if stored.Last.TS > 0 {
		at := time.Unix(stored.Last.TS, 0)
		legacyKey := at.UTC().Format(trafficDateLayout)
		targetKey := trafficDayKey(at, loc)
		if legacyKey != targetKey {
			if value, ok := days[legacyKey]; ok {
				if _, exists := days[targetKey]; !exists {
					days[targetKey] = value
					delete(days, legacyKey)
				}
			}
			_, onlyTarget := days[targetKey]
			if since == legacyKey && (len(days) == 0 || (len(days) == 1 && onlyTarget)) {
				since = targetKey
			}
		}
	}
	s.trafficMu.Lock()
	s.trafficDays = days
	s.trafficSince = since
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
		s.trafficSince = trafficDayKey(now, s.trafficLoc())
	}
	last := s.trafficLast
	if last.Interface != iface || last.TS == 0 {
		s.trafficLast = trafficLast{Interface: iface, RX: rx, TX: tx, TS: now.Unix()}
		s.trafficDirty = true
	} else {
		rxDelta := counterDelta(rx, last.RX)
		txDelta := counterDelta(tx, last.TX)
		if rxDelta > 0 || txDelta > 0 {
			key := trafficDayKey(now, s.trafficLoc())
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

func (s *sampler) trafficLoc() *time.Location {
	if s.trafficZone != nil {
		return s.trafficZone
	}
	return trafficLocation(s.cfg.Timezone)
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

func (s *sampler) setDeviceTrafficFile(path string) {
	if path == "" || s.demo {
		return
	}
	s.deviceTrafficMu.Lock()
	s.deviceTrafficFile = path
	if s.deviceTraffic == nil {
		s.deviceTraffic = map[string]*deviceTrafficEntry{}
	}
	s.deviceTrafficMu.Unlock()
	s.loadDeviceTraffic()
}

func (s *sampler) loadDeviceTraffic() {
	s.deviceTrafficMu.Lock()
	path := s.deviceTrafficFile
	s.deviceTrafficMu.Unlock()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var stored deviceTrafficLedger
	if err := json.Unmarshal(data, &stored); err != nil {
		logLine("设备流量账本损坏，已重新开始累计：%v", err)
		return
	}
	if stored.Version < deviceTrafficLedgerVersion {
		logLine("设备流量账本升级，旧版方向统计已丢弃")
		return
	}
	devices := make(map[string]*deviceTrafficEntry, len(stored.Devices))
	for key, item := range stored.Devices {
		if key == "" {
			continue
		}
		days := make(map[string]trafficCounter, len(item.Days))
		for day, value := range item.Days {
			if _, err := time.ParseInLocation(trafficDateLayout, day, time.Local); err != nil {
				continue
			}
			days[day] = value
		}
		copy := item
		copy.Days = days
		devices[key] = &copy
	}
	since := stored.Since
	if since == "" {
		since = earliestDeviceTrafficDay(devices)
	}
	s.deviceTrafficMu.Lock()
	s.deviceTraffic = devices
	s.deviceTrafficSince = since
	s.deviceTrafficDirty = false
	s.deviceTrafficMu.Unlock()
}

func (s *sampler) saveDeviceTraffic() {
	s.deviceTrafficMu.Lock()
	path := s.deviceTrafficFile
	since := s.deviceTrafficSince
	devices := make(map[string]deviceTrafficEntry, len(s.deviceTraffic))
	for key, entry := range s.deviceTraffic {
		days := make(map[string]trafficCounter, len(entry.Days))
		for day, value := range entry.Days {
			days[day] = value
		}
		devices[key] = deviceTrafficEntry{
			MAC: entry.MAC, IP: entry.IP, Hostname: entry.Hostname,
			Updated: entry.Updated, Days: days,
		}
	}
	s.deviceTrafficDirty = false
	s.deviceTrafficMu.Unlock()
	if path == "" {
		return
	}
	data, err := json.Marshal(deviceTrafficLedger{Version: deviceTrafficLedgerVersion, Since: since, Devices: devices})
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

func (s *sampler) recordDeviceTraffic(now time.Time, devices DeviceSummary, wifi WiFiInfo) {
	if s.demo {
		return
	}
	s.deviceTrafficMu.Lock()
	enabled := s.deviceTrafficFile != ""
	s.deviceTrafficMu.Unlock()
	if !enabled {
		return
	}
	s.recordDeviceTrafficSamples(now, devices, wifi, readConntrackText())
}

func (s *sampler) recordDeviceTrafficSamples(now time.Time, devices DeviceSummary, wifi WiFiInfo, conntrack string) {
	byIP := map[string]string{}
	meta := map[string]Device{}
	for _, device := range devices.Devices {
		key := deviceSessionKey(device)
		if key == "" {
			continue
		}
		if device.IP != "" {
			byIP[device.IP] = key
		}
		meta[key] = device
	}
	wifiCounters := map[string]deviceFlowBytes{}
	wifiKeys := map[string]bool{}
	for _, client := range wifi.Clients {
		if !client.TrafficAvailable {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(client.MAC))
		if mac == "" {
			continue
		}
		wifiCounters[mac] = deviceFlowBytes{RX: client.TXBytes, TX: client.RXBytes}
		wifiKeys[mac] = true
		if client.IP != "" {
			byIP[client.IP] = mac
		}
		if _, ok := meta[mac]; !ok {
			meta[mac] = Device{
				IP: client.IP, MAC: mac, Hostname: client.Hostname, Scope: "lan",
			}
		}
	}
	loc := s.trafficLoc()
	dayKey := trafficDayKey(now, loc)

	s.deviceTrafficMu.Lock()
	if s.deviceTraffic == nil {
		s.deviceTraffic = map[string]*deviceTrafficEntry{}
	}
	if s.deviceTrafficSince == "" {
		s.deviceTrafficSince = dayKey
		s.deviceTrafficDirty = true
	}
	for ip, key := range byIP {
		legacy := "ip:" + ip
		if key != legacy {
			s.mergeDeviceTrafficLocked(legacy, key)
		}
	}
	for key, device := range meta {
		entry := s.ensureDeviceTrafficLocked(key)
		if device.MAC != "" && entry.MAC != device.MAC {
			entry.MAC = device.MAC
			s.deviceTrafficDirty = true
		}
		if device.IP != "" && entry.IP != device.IP {
			entry.IP = device.IP
			s.deviceTrafficDirty = true
		}
		if device.Hostname != "" && entry.Hostname != device.Hostname {
			entry.Hostname = device.Hostname
			s.deviceTrafficDirty = true
		}
	}
	nextWiFi := map[string]deviceFlowBytes{}
	for mac, current := range wifiCounters {
		nextWiFi[mac] = current
		old, ok := s.deviceWiFi[mac]
		if !ok {
			continue
		}
		downloadDelta := counterDelta(current.RX, old.RX)
		uploadDelta := counterDelta(current.TX, old.TX)
		if downloadDelta == 0 && uploadDelta == 0 {
			continue
		}
		entry := s.ensureDeviceTrafficLocked(mac)
		day := entry.Days[dayKey]
		day.RX += downloadDelta
		day.TX += uploadDelta
		entry.Days[dayKey] = day
		entry.Updated = now.Unix()
		s.deviceTrafficDirty = true
	}
	s.deviceWiFi = nextWiFi
	if conntrack != "" {
		deltas, nextFlows := deviceTrafficSamples(conntrack, s.deviceFlows)
		s.deviceFlows = nextFlows
		for ip, delta := range deltas {
			if delta.RX == 0 && delta.TX == 0 {
				continue
			}
			key := byIP[ip]
			if key == "" {
				key = "ip:" + ip
			}
			if wifiKeys[key] {
				continue
			}
			entry := s.ensureDeviceTrafficLocked(key)
			day := entry.Days[dayKey]
			day.RX += delta.RX
			day.TX += delta.TX
			entry.Days[dayKey] = day
			entry.Updated = now.Unix()
			s.deviceTrafficDirty = true
		}
	}
	needSave := s.deviceTrafficDirty &&
		(s.deviceTrafficLastSave.IsZero() || now.Sub(s.deviceTrafficLastSave) >= time.Minute)
	if needSave {
		s.deviceTrafficLastSave = now
	}
	s.deviceTrafficMu.Unlock()
	if needSave {
		s.saveDeviceTraffic()
	}
}

func (s *sampler) ensureDeviceTrafficLocked(key string) *deviceTrafficEntry {
	if s.deviceTraffic == nil {
		s.deviceTraffic = map[string]*deviceTrafficEntry{}
	}
	entry := s.deviceTraffic[key]
	if entry == nil {
		entry = &deviceTrafficEntry{Days: map[string]trafficCounter{}}
		s.deviceTraffic[key] = entry
		s.deviceTrafficDirty = true
	}
	if entry.Days == nil {
		entry.Days = map[string]trafficCounter{}
	}
	return entry
}

func (s *sampler) mergeDeviceTrafficLocked(oldKey, newKey string) {
	if oldKey == "" || oldKey == newKey {
		return
	}
	old := s.deviceTraffic[oldKey]
	if old == nil {
		return
	}
	entry := s.ensureDeviceTrafficLocked(newKey)
	for day, value := range old.Days {
		current := entry.Days[day]
		current.RX += value.RX
		current.TX += value.TX
		entry.Days[day] = current
	}
	if entry.MAC == "" {
		entry.MAC = old.MAC
	}
	if entry.Hostname == "" {
		entry.Hostname = old.Hostname
	}
	if entry.IP == "" {
		entry.IP = old.IP
	}
	if old.Updated > entry.Updated {
		entry.Updated = old.Updated
	}
	delete(s.deviceTraffic, oldKey)
	s.deviceTrafficDirty = true
}

func deviceTrafficSamples(text string, prev map[string]deviceFlowBytes) (map[string]trafficCounter, map[string]deviceFlowBytes) {
	deltas := map[string]trafficCounter{}
	next := map[string]deviceFlowBytes{}
	for _, line := range strings.Split(text, "\n") {
		tuples := parseConntrackTuples(line)
		if len(tuples) == 0 {
			continue
		}
		first := tuples[0]
		srcPrivate := isTrackedDeviceIPv4(first.src)
		dstPrivate := isTrackedDeviceIPv4(first.dst)
		var ip string
		var rx, tx uint64
		switch {
		case srcPrivate && !dstPrivate:
			ip, tx = first.src, first.bytes
			if len(tuples) > 1 && tuples[1].src == first.dst && tuples[1].dst == first.src {
				rx = tuples[1].bytes
			}
		case dstPrivate && !srcPrivate:
			ip, rx = first.dst, first.bytes
			if len(tuples) > 1 && tuples[1].src == first.dst && tuples[1].dst == first.src {
				tx = tuples[1].bytes
			}
		default:
			continue
		}
		key := parseConntrackProtocol(line) + "|" + first.src + "|" + first.sport + "|" + first.dst + "|" + first.dport
		current := deviceFlowBytes{RX: rx, TX: tx}
		next[key] = current
		old, ok := prev[key]
		if !ok {
			continue
		}
		rxDelta := counterDelta(current.RX, old.RX)
		txDelta := counterDelta(current.TX, old.TX)
		if rxDelta == 0 && txDelta == 0 {
			continue
		}
		value := deltas[ip]
		value.RX += rxDelta
		value.TX += txDelta
		deltas[ip] = value
	}
	return deltas, next
}

func isTrackedDeviceIPv4(value string) bool {
	if isPrivateIPv4(value) {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 100 && ip4[1] == 110 && ip4[2] == 110
}

func readConntrackText() string {
	for _, path := range []string{"/proc/net/nf_conntrack", "/proc/net/ip_conntrack"} {
		data, err := os.ReadFile(path)
		if err == nil && len(data) > 0 {
			return string(data)
		}
	}
	return ""
}

func (s *sampler) deviceTrafficSummaries(now time.Time) []deviceTrafficSummary {
	loc := s.trafficLoc()
	s.deviceTrafficMu.Lock()
	out := make([]deviceTrafficSummary, 0, len(s.deviceTraffic))
	for key, entry := range s.deviceTraffic {
		days := make(map[string]trafficCounter, len(entry.Days))
		for day, value := range entry.Days {
			days[day] = value
		}
		totals := trafficTotalsForDays(days, now, loc)
		out = append(out, deviceTrafficSummary{
			Key: key, MAC: entry.MAC, IP: entry.IP, Hostname: entry.Hostname,
			Days: len(days), Updated: entry.Updated,
			Today: totals.Today, Week: totals.Week, Month: totals.Month,
			Year: totals.Year, All: totals.All,
		})
	}
	s.deviceTrafficMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Today.Total != out[j].Today.Total {
			return out[i].Today.Total > out[j].Today.Total
		}
		if out[i].All.Total != out[j].All.Total {
			return out[i].All.Total > out[j].All.Total
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func (s *sampler) deviceTrafficReportFor(key, from, to string, now time.Time) (trafficReport, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return trafficReport{}, fmt.Errorf("缺少设备标识")
	}
	loc := s.trafficLoc()
	s.deviceTrafficMu.Lock()
	entry := s.deviceTraffic[key]
	if entry == nil {
		s.deviceTrafficMu.Unlock()
		return trafficReport{}, fmt.Errorf("没有该设备的流量记录")
	}
	days := make(map[string]trafficCounter, len(entry.Days))
	for day, value := range entry.Days {
		days[day] = value
	}
	device := deviceTrafficSummary{
		Key: key, MAC: entry.MAC, IP: entry.IP, Hostname: entry.Hostname,
		Days: len(days), Updated: entry.Updated,
	}
	since := earliestTrafficDay(days)
	if since == "" {
		since = s.deviceTrafficSince
	}
	s.deviceTrafficMu.Unlock()

	if from == "" {
		from = since
		if from == "" {
			from = trafficDayKey(now, loc)
		}
	}
	if to == "" {
		to = trafficDayKey(now, loc)
	}
	fromTime, err := time.ParseInLocation(trafficDateLayout, from, loc)
	if err != nil {
		return trafficReport{}, fmt.Errorf("开始日期格式应为 YYYY-MM-DD")
	}
	toTime, err := time.ParseInLocation(trafficDateLayout, to, loc)
	if err != nil {
		return trafficReport{}, fmt.Errorf("结束日期格式应为 YYYY-MM-DD")
	}
	if fromTime.After(toTime) {
		return trafficReport{}, fmt.Errorf("开始日期不能晚于结束日期")
	}

	totals := trafficTotalsForDays(days, now, loc)
	device.Today, device.Week, device.Month = totals.Today, totals.Week, totals.Month
	device.Year, device.All = totals.Year, totals.All
	out := trafficReport{
		From: from, To: to, Since: since, Days: []trafficDay{}, Device: &device,
		Devices: s.deviceTrafficSummaries(now),
	}
	keys := make([]string, 0, len(days))
	for day := range days {
		if day >= from && day <= to {
			keys = append(keys, day)
		}
	}
	sort.Strings(keys)
	for _, day := range keys {
		value := days[day]
		out.RX += value.RX
		out.TX += value.TX
		out.Days = append(out.Days, trafficDay{Date: day, RX: value.RX, TX: value.TX, Total: value.RX + value.TX})
	}
	out.Total = out.RX + out.TX
	out.Summary = trafficSummary{
		Since: since, Days: len(days), Today: device.Today, Week: device.Week,
		Month: device.Month, Year: device.Year, All: device.All,
	}
	return out, nil
}

func earliestTrafficDay(days map[string]trafficCounter) string {
	earliest := ""
	for day := range days {
		if earliest == "" || day < earliest {
			earliest = day
		}
	}
	return earliest
}

func earliestDeviceTrafficDay(devices map[string]*deviceTrafficEntry) string {
	earliest := ""
	for _, entry := range devices {
		if day := earliestTrafficDay(entry.Days); day != "" && (earliest == "" || day < earliest) {
			earliest = day
		}
	}
	return earliest
}

func (s *sampler) trafficSummary(now time.Time) trafficSummary {
	loc := s.trafficLoc()
	s.trafficMu.Lock()
	since := s.trafficSince
	days := make(map[string]trafficCounter, len(s.trafficDays))
	for key, value := range s.trafficDays {
		days[key] = value
	}
	s.trafficMu.Unlock()

	totals := trafficTotalsForDays(days, now, loc)
	return trafficSummary{
		Since: since,
		Days:  len(days),
		Today: totals.Today,
		Week:  totals.Week,
		Month: totals.Month,
		Year:  totals.Year,
		All:   totals.All,
	}
}

func trafficTotalsForDays(days map[string]trafficCounter, now time.Time, loc *time.Location) trafficPeriodTotals {
	local := now.In(loc)
	today := trafficDayKey(local, loc)
	weekday := int(local.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	weekStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -(weekday - 1))
	monthStart := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc)
	yearStart := time.Date(local.Year(), 1, 1, 0, 0, 0, 0, loc)
	weekKey, monthKey, yearKey := trafficDayKey(weekStart, loc), trafficDayKey(monthStart, loc), trafficDayKey(yearStart, loc)

	var out trafficPeriodTotals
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
	loc := s.trafficLoc()
	if from == "" {
		s.trafficMu.Lock()
		from = s.trafficSince
		s.trafficMu.Unlock()
		if from == "" {
			from = trafficDayKey(now, loc)
		}
	}
	if to == "" {
		to = trafficDayKey(now, loc)
	}
	fromTime, err := time.ParseInLocation(trafficDateLayout, from, loc)
	if err != nil {
		return trafficReport{}, fmt.Errorf("开始日期格式应为 YYYY-MM-DD")
	}
	toTime, err := time.ParseInLocation(trafficDateLayout, to, loc)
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
	out.Devices = s.deviceTrafficSummaries(now)
	return out, nil
}
