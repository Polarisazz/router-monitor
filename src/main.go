package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const version = "1.6.36"
const historySeconds = 180

type TempPoint [2]interface{}

type CPU struct {
	Usage      float64     `json:"usage"`
	PerCore    []float64   `json:"per_core"`
	Load       []float64   `json:"load"`
	Count      int         `json:"count"`
	FreqMHz    *float64    `json:"freq_mhz"`
	FreqMaxMHz *float64    `json:"freq_max_mhz"`
	Model      string      `json:"model"`
	Temp       []TempPoint `json:"temp"`
}

type Memory struct {
	Total       uint64  `json:"total"`
	Used        uint64  `json:"used"`
	Free        uint64  `json:"free"`
	Available   uint64  `json:"available"`
	Buffers     uint64  `json:"buffers"`
	Cached      uint64  `json:"cached"`
	Percent     float64 `json:"percent"`
	SwapTotal   uint64  `json:"swap_total"`
	SwapUsed    uint64  `json:"swap_used"`
	SwapPercent float64 `json:"swap_percent"`
}

type Disk struct {
	Mount    string  `json:"mount"`
	Device   string  `json:"device"`
	FSType   string  `json:"fstype"`
	Total    uint64  `json:"total"`
	Used     uint64  `json:"used"`
	Free     uint64  `json:"free"`
	Percent  float64 `json:"percent"`
	ReadOnly bool    `json:"read_only,omitempty"`
}

type Interface struct {
	Name          string  `json:"name"`
	Kind          string  `json:"kind"`
	State         string  `json:"state"`
	SpeedMbps     int     `json:"speed_mbps"`
	Duplex        string  `json:"duplex"`
	MTU           int     `json:"mtu"`
	MAC           string  `json:"mac"`
	Master        string  `json:"master"`
	RXBytes       uint64  `json:"rx_bytes"`
	TXBytes       uint64  `json:"tx_bytes"`
	RXRate        float64 `json:"rx_rate"`
	TXRate        float64 `json:"tx_rate"`
	RXPackets     uint64  `json:"rx_packets"`
	TXPackets     uint64  `json:"tx_packets"`
	RXErrors      uint64  `json:"rx_errors"`
	TXErrors      uint64  `json:"tx_errors"`
	RXDropped     uint64  `json:"rx_dropped"`
	TXDropped     uint64  `json:"tx_dropped"`
	RXErrorsDelta uint64  `json:"rx_errors_delta"`
	TXErrorsDelta uint64  `json:"tx_errors_delta"`
	RXDropsDelta  uint64  `json:"rx_dropped_delta"`
	TXDropsDelta  uint64  `json:"tx_dropped_delta"`
}

type Network struct {
	Interfaces     []Interface       `json:"interfaces"`
	TotalRXRate    float64           `json:"total_rx_rate"`
	TotalTXRate    float64           `json:"total_tx_rate"`
	TotalRX        uint64            `json:"total_rx"`
	TotalTX        uint64            `json:"total_tx"`
	WAN            string            `json:"wan"`
	WANState       string            `json:"wan_state"`
	WANSpeedMbps   int               `json:"wan_speed_mbps"`
	WANReason      string            `json:"wan_reason,omitempty"`
	WANRXRate      float64           `json:"wan_rx_rate"`
	WANTXRate      float64           `json:"wan_tx_rate"`
	PrimaryRXRate  float64           `json:"primary_rx_rate"`
	PrimaryTXRate  float64           `json:"primary_tx_rate"`
	PrimaryScope   string            `json:"primary_scope"`
	ConntrackCount int               `json:"conntrack_count"`
	ConntrackMax   int               `json:"conntrack_max"`
	IPv4           map[string]string `json:"ipv4"`
}

type Process struct {
	PID   int     `json:"pid"`
	PPID  int     `json:"ppid"`
	User  string  `json:"user"`
	State string  `json:"state"`
	CPU   float64 `json:"cpu"`
	Mem   float64 `json:"mem"`
	RSS   uint64  `json:"rss"`
	Cmd   string  `json:"cmd"`
	Name  string  `json:"name"`
}

type Processes struct {
	Total   int       `json:"total"`
	Running int       `json:"running"`
	TopCPU  []Process `json:"top_cpu"`
	TopMem  []Process `json:"top_mem"`
}

type System struct {
	Hostname      string  `json:"hostname"`
	Model         string  `json:"model"`
	Kernel        string  `json:"kernel"`
	Arch          string  `json:"arch"`
	Python        string  `json:"python"`
	Runtime       string  `json:"runtime"`
	Uptime        float64 `json:"uptime"`
	BootTime      int64   `json:"boot_time"`
	MonitorUptime float64 `json:"monitor_uptime"`
}

type NetPoint struct {
	RX float64 `json:"rx"`
	TX float64 `json:"tx"`
}

type History struct {
	CPU []float64  `json:"cpu"`
	Mem []float64  `json:"mem"`
	Net []NetPoint `json:"net"`
}

type Snapshot struct {
	TS        int64          `json:"ts"`
	Version   string         `json:"version"`
	Demo      bool           `json:"demo,omitempty"`
	CPU       CPU            `json:"cpu"`
	Memory    Memory         `json:"memory"`
	Disk      []Disk         `json:"disk"`
	Network   Network        `json:"network"`
	Processes Processes      `json:"processes"`
	System    System         `json:"system"`
	History   History        `json:"history"`
	Quality   WANQuality     `json:"quality"`
	WiFi      WiFiInfo       `json:"wifi"`
	Devices   DeviceSummary  `json:"devices"`
	Alerts    []Alert        `json:"alerts"`
	Traffic   trafficSummary `json:"traffic"`
}

type config struct {
	ConfigPath            string  `json:"-"`
	Bind                  string  `json:"bind"`
	Port                  int     `json:"port"`
	Token                 string  `json:"token"`
	Interval              float64 `json:"interval"`
	WebDir                string  `json:"web_dir,omitempty"`
	Demo                  bool    `json:"demo,omitempty"`
	DataDir               string  `json:"data_dir,omitempty"`
	ProbeTarget           string  `json:"probe_target,omitempty"`
	ProbeDNSName          string  `json:"probe_dns_name,omitempty"`
	ProbeIntervalSeconds  float64 `json:"probe_interval_seconds,omitempty"`
	Timezone              string  `json:"timezone,omitempty"`
	AlertTempC            float64 `json:"alert_temp_c,omitempty"`
	AlertDiskPercent      float64 `json:"alert_disk_percent,omitempty"`
	AlertConntrackPercent float64 `json:"alert_conntrack_percent,omitempty"`
	TelegramToken         string  `json:"telegram_token,omitempty"`
	TelegramChatID        string  `json:"telegram_chat_id,omitempty"`
	NtfyURL               string  `json:"ntfy_url,omitempty"`
	WebhookURL            string  `json:"webhook_url,omitempty"`
}

type coreTimes struct {
	total uint64
	idle  uint64
}

type cpuTimes struct {
	total uint64
	idle  uint64
	per   []coreTimes
}

type netCounters struct {
	rxBytes   uint64
	txBytes   uint64
	rxPackets uint64
	txPackets uint64
	rxErrors  uint64
	txErrors  uint64
	rxDropped uint64
	txDropped uint64
}

type sampler struct {
	mu                    sync.Mutex
	demo                  bool
	cfg                   config
	interval              time.Duration
	historySize           int
	started               time.Time
	latest                Snapshot
	histCPU               []float64
	histMem               []float64
	histNet               []NetPoint
	prevCPU               map[string]cpuTimes
	prevProc              map[int]uint64
	prevNet               map[string]netCounters
	prevTime              time.Time
	procCache             Processes
	procAt                time.Time
	procCPUAccum          uint64
	demoTick              float64
	rnd                   *rand.Rand
	uid                   map[int]string
	uidAt                 time.Time
	ipv4                  map[string]string
	ipv4At                time.Time
	quality               *qualityProbe
	wifiMu                sync.Mutex
	wifi                  WiFiInfo
	wifiAt                time.Time
	wifiLoading           bool
	deviceMu              sync.Mutex
	devices               DeviceSummary
	devicesAt             time.Time
	deviceLoading         bool
	alertActive           map[string]bool
	alerts                []Alert
	notify                *notifier
	historyPoints         []HistoryPoint
	historyFile           string
	historyLastPoint      time.Time
	historyLastSave       time.Time
	trafficMu             sync.Mutex
	trafficFile           string
	trafficZone           *time.Location
	trafficSince          string
	trafficDays           map[string]trafficCounter
	trafficLast           trafficLast
	trafficLastSave       time.Time
	trafficDirty          bool
	deviceTrafficMu       sync.Mutex
	deviceTrafficFile     string
	deviceTrafficSince    string
	deviceTraffic         map[string]*deviceTrafficEntry
	deviceFlows           map[string]deviceFlowBytes
	deviceWiFi            map[string]deviceFlowBytes
	deviceTrafficLastSave time.Time
	deviceTrafficDirty    bool
	sessionMu             sync.Mutex
	deviceSessions        map[string]*deviceSession
	deviceSessionFile     string
	deviceNamesMu         sync.Mutex
	deviceNames           map[string]string
	deviceNameFile        string
}

func logLine(format string, args ...interface{}) {
	log.Printf(format, args...)
}

func defaultConfig() config {
	return config{
		Bind: "0.0.0.0", Port: 8091, Interval: 1,
		ProbeTarget: "223.5.5.5:443", ProbeDNSName: "www.baidu.com",
		ProbeIntervalSeconds: 20,
		Timezone:             "Asia/Shanghai",
		AlertTempC:           85, AlertDiskPercent: 90, AlertConntrackPercent: 90,
	}
}

func loadConfig(path string) (config, error) {
	cfg := defaultConfig()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("读取配置 %s: %w", path, err)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	return cfg, nil
}

func newSampler(demo bool, interval time.Duration) *sampler {
	size := int(math.Round(float64(historySeconds) / interval.Seconds()))
	if size < 2 {
		size = 2
	}
	return &sampler{
		demo: demo, interval: interval, historySize: size,
		started: time.Now(), prevCPU: map[string]cpuTimes{},
		prevProc: map[int]uint64{}, prevNet: map[string]netCounters{},
		rnd: rand.New(rand.NewSource(20261202)), demoTick: 0,
		uid: map[int]string{}, alertActive: map[string]bool{},
		deviceSessions: map[string]*deviceSession{},
		deviceNames:    map[string]string{},
	}
}

func (s *sampler) sampleOnce() {
	now := time.Now()
	var snap Snapshot
	if s.demo {
		snap = s.demoStats(now)
	} else {
		snap = s.realStats(now)
	}
	snap.Devices = s.applyDeviceNames(snap.Devices)
	alerts := s.evaluateAlerts(now, snap)
	snap.Alerts = alerts
	snap.Traffic = s.trafficSummary(now)
	s.mu.Lock()
	s.latest = snap
	s.histCPU = append(s.histCPU, snap.CPU.Usage)
	s.histMem = append(s.histMem, snap.Memory.Percent)
	s.histNet = append(s.histNet, NetPoint{snap.Network.PrimaryRXRate, snap.Network.PrimaryTXRate})
	if len(s.histCPU) > s.historySize {
		s.histCPU = s.histCPU[len(s.histCPU)-s.historySize:]
		s.histMem = s.histMem[len(s.histMem)-s.historySize:]
		s.histNet = s.histNet[len(s.histNet)-s.historySize:]
	}
	s.mu.Unlock()
	s.appendHistoryPoint(now, snap)
}

func (s *sampler) snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.latest
	out.Devices = s.applyDeviceNames(out.Devices)
	out.History = History{
		CPU: append([]float64(nil), s.histCPU...),
		Mem: append([]float64(nil), s.histMem...),
		Net: append([]NetPoint(nil), s.histNet...),
	}
	return out
}

func (s *sampler) run(stop <-chan struct{}) {
	next := time.Now().Add(s.interval)
	for {
		timer := time.NewTimer(time.Until(next))
		select {
		case <-timer.C:
			s.sampleOnce()
			next = next.Add(s.interval)
			if !next.After(time.Now()) {
				next = time.Now().Add(s.interval)
			}
		case <-stop:
			timer.Stop()
			return
		}
	}
}

func boolFlag(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func (s *sampler) demoStats(now time.Time) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.demoTick += s.interval.Seconds()
	t := s.demoTick
	cpuUsage := 18 + 12*math.Sin(t/8.0) + s.rnd.Float64()*5
	per := make([]float64, 4)
	for i := range per {
		per[i] = math.Max(0, math.Min(100, cpuUsage+9*math.Sin(t/float64(4+i)+float64(i))))
	}
	memPct := 38 + 4*math.Sin(t/26.0)
	total := uint64(1024 * 1024 * 1024)
	used := uint64(float64(total) * (memPct - 15) / 100)
	buffers := total * 3 / 100
	cached := total * 12 / 100
	free := total - uint64(float64(total)*memPct/100)
	rx := 120000 + 90000*math.Sin(t/13.0)
	tx := 32000 + 18000*math.Sin(t/17.0)
	net := demoNetwork(rx, tx)
	procs := demoProcesses(t)
	up := 187364 + t
	return Snapshot{
		TS: now.Unix(), Version: version, Demo: true,
		CPU: CPU{
			Usage: round(cpuUsage+6*math.Sin(t/9), 1), PerCore: per,
			Load:  []float64{round(cpuUsage/28, 2), round(cpuUsage/33, 2), round(cpuUsage/38, 2)},
			Count: 4, FreqMHz: ptr(1500), FreqMaxMHz: ptr(2200),
			Model: "Qualcomm IPQ9574 (4× Cortex-A73)",
			Temp:  []TempPoint{{"cpu-thermal", round(48+8*math.Sin(t/20), 1)}, {"wifi-thermal", round(55+6*math.Sin(t/15), 1)}},
		},
		Memory: Memory{
			Total: total, Used: used, Free: free, Available: free + cached,
			Buffers: buffers, Cached: cached, Percent: round(memPct, 1),
			SwapTotal: 512 * 1024 * 1024, SwapUsed: 512 * 1024 * 1024 * 3 / 100,
			SwapPercent: 6,
		},
		Disk: demoDisks(), Network: net, Processes: procs,
		Quality: demoQuality(t), WiFi: demoWiFi(t), Devices: demoDevices(t),
		System: System{
			Hostname: "XiaoQiang-RC06", Model: "Xiaomi Router RC06 (IPQ9574)",
			Kernel: "5.4.164", Arch: "aarch64", Python: "Go " + strings.TrimPrefix(runtime.Version(), "go"),
			Runtime: "Go 静态二进制", Uptime: up, BootTime: now.Unix() - int64(up),
			MonitorUptime: t,
		},
	}
}

func demoNetwork(rx, tx float64) Network {
	ifaces := []Interface{
		{Name: "wan", Kind: "wan", State: "up", SpeedMbps: 2500, Duplex: "full", MTU: 1500, MAC: "58:41:20:9a:11:01",
			RXBytes: 812 * 1024 * 1024, TXBytes: 214 * 1024 * 1024, RXRate: round(rx, 0), TXRate: round(tx, 0), RXPackets: 812000, TXPackets: 214000, RXDropped: 3, TXDropped: 1},
		{Name: "br-lan", Kind: "bridge", State: "up", MTU: 1500, MAC: "58:41:20:9a:11:02",
			RXBytes: 3120 * 1024 * 1024, TXBytes: 1050 * 1024 * 1024, RXRate: round(rx*3.1, 0), TXRate: round(tx*2.4, 0), RXPackets: 3120000, TXPackets: 1050000, RXDropped: 7, TXDropped: 2},
		{Name: "eth0", Kind: "port", State: "up", SpeedMbps: 2500, Duplex: "full", MTU: 1500, MAC: "58:41:20:9a:11:03", Master: "br-lan",
			RXBytes: 2800 * 1024 * 1024, TXBytes: 940 * 1024 * 1024, RXRate: round(rx*2.8, 0), TXRate: round(tx*2.0, 0), RXPackets: 2800000, TXPackets: 940000},
		{Name: "wl0", Kind: "wifi", State: "up", SpeedMbps: 1200, MTU: 1500, MAC: "58:41:20:9a:11:04",
			RXBytes: 640 * 1024 * 1024, TXBytes: 980 * 1024 * 1024, RXRate: round(rx*0.7, 0), TXRate: round(tx*1.5, 0), RXPackets: 640000, TXPackets: 980000},
	}
	return Network{
		Interfaces: ifaces, TotalRXRate: round(rx*4.8, 0), TotalTXRate: round(tx*4.9, 0),
		TotalRX: 4572 * 1024 * 1024, TotalTX: 2244 * 1024 * 1024, WAN: "wan",
		WANState: "up", WANSpeedMbps: 2500,
		WANRXRate: round(rx, 0), WANTXRate: round(tx, 0),
		PrimaryRXRate: round(rx, 0), PrimaryTXRate: round(tx, 0), PrimaryScope: "wan",
		ConntrackCount: 812, ConntrackMax: 16384,
		WANReason: "正常",
		IPv4:      map[string]string{"wan": "100.64.12.37/10", "br-lan": "192.168.31.1/24"},
	}
}

func demoDisks() []Disk {
	m := func(n uint64) uint64 { return n * 1024 * 1024 }
	return []Disk{
		{Mount: "/", Device: "/dev/root", FSType: "squashfs", Total: m(40), Used: m(40), Percent: 100},
		{Mount: "/overlay", Device: "/dev/mmcblk0p7", FSType: "f2fs", Total: m(128), Used: m(91), Free: m(37), Percent: 71},
		{Mount: "/data", Device: "/dev/mmcblk0p8", FSType: "ext4", Total: m(512), Used: m(174), Free: m(338), Percent: 34},
		{Mount: "/userdisk", Device: "/dev/sda1", FSType: "ext4", Total: 931 * 1024 * 1024 * 1024, Used: 577 * 1024 * 1024 * 1024, Free: 354 * 1024 * 1024 * 1024, Percent: 62},
		{Mount: "/tmp", Device: "tmpfs", FSType: "tmpfs", Total: m(128), Used: m(9), Free: m(119), Percent: 7},
		{Mount: "/mnt", Device: "/dev/sdb1", FSType: "ext4", Total: m(64), Used: m(21), Free: m(43), Percent: 33},
	}
}

func demoQuality(t float64) WANQuality {
	latency := round(18+5*math.Sin(t/11), 1)
	jitter := round(2.2+1.4*math.Sin(t/7), 1)
	loss := round(math.Max(0, 0.8*math.Sin(t/19)), 1)
	dns := round(12+4*math.Sin(t/9), 1)
	return WANQuality{
		Target: "223.5.5.5:443", LatencyMS: &latency, JitterMS: &jitter,
		LossPercent: &loss, DNSMS: &dns, Attempts: 3, LastProbe: time.Now().Unix(),
	}
}

func demoWiFi(t float64) WiFiInfo {
	return WiFiInfo{
		Available: true, UpdatedAt: time.Now().Unix(),
		Interfaces: []WiFiInterface{{Name: "wl0", SSID: "XiaoQiang", Band: "5G", Channel: 149, Clients: 3}},
		Clients: []WiFiClient{
			{MAC: "aa:bb:cc:dd:ee:01", Hostname: "MacBook-Pro", IP: "192.168.31.101", SignalDBM: -42, NoiseDBM: -95, SNRDB: 53, Band: "5G", RateMbps: 1200, RXBytes: 820 * 1024 * 1024, TXBytes: 91 * 1024 * 1024, ConnectedSeconds: 8421, InactiveMillis: 120, Retries: 2},
			{MAC: "aa:bb:cc:dd:ee:02", Hostname: "iPhone", IP: "192.168.31.102", SignalDBM: -58, NoiseDBM: -94, SNRDB: 36, Band: "5G", RateMbps: 866, RXBytes: 320 * 1024 * 1024, TXBytes: 48 * 1024 * 1024, ConnectedSeconds: 2310, InactiveMillis: 340, Retries: 5},
			{MAC: "aa:bb:cc:dd:ee:03", Hostname: "IoT-Switch", IP: "192.168.31.103", SignalDBM: -71, NoiseDBM: -93, SNRDB: 22, Band: "2.4G", RateMbps: 72, RXBytes: 18 * 1024 * 1024, TXBytes: 5 * 1024 * 1024, ConnectedSeconds: 12800, InactiveMillis: 900, Retries: 14},
		},
	}
}

func demoDevices(t float64) DeviceSummary {
	m := func(n uint64) uint64 { return n * 1024 * 1024 }
	now := time.Now().Unix()
	list := []Device{
		{IP: "192.168.31.101", MAC: "aa:bb:cc:dd:ee:01", Hostname: "MacBook-Pro", Scope: "lan", Sources: []string{"arp", "dhcp", "conntrack"}, Connections: 84, Ports: 18, Download: m(820), Upload: m(91), Total: m(911), LastSeen: now},
		{IP: "192.168.31.102", MAC: "aa:bb:cc:dd:ee:02", Hostname: "iPhone", Scope: "lan", Sources: []string{"arp", "dhcp", "conntrack"}, Connections: 42, Ports: 12, Download: m(320), Upload: m(48), Total: m(368), LastSeen: now},
		{IP: "172.16.1.118", Scope: "routed", Sources: []string{"conntrack"}, Connections: 12, Ports: 4, Download: m(46), Upload: m(8), Total: m(54), LastSeen: now},
		{IP: "192.168.31.103", MAC: "aa:bb:cc:dd:ee:03", Hostname: "IoT-Switch", Scope: "lan", Sources: []string{"arp", "dhcp"}, Connections: 16, Ports: 5, Download: m(18), Upload: m(5), Total: m(23), LastSeen: now},
	}
	if math.Mod(t, 120) > 100 {
		list[3].ScanSuspect = true
	}
	return DeviceSummary{Available: true, Devices: list, Top: list, UpdatedAt: now,
		ScanHint: scanHintForDemo(list)}
}

func scanHintForDemo(list []Device) string {
	for _, d := range list {
		if d.ScanSuspect {
			return d.IP + " 连接数异常，疑似扫描"
		}
	}
	return ""
}

func demoProcesses(t float64) Processes {
	base := []struct {
		name, user string
		cpu, mem   float64
		rss        uint64
	}{
		{"dnsmasq", "network", 1.2, 1.8, 82}, {"hostapd", "network", 2.4, 2.1, 96},
		{"nginx", "www-data", 0.4, 1.1, 48}, {"mipctld", "root", 3.1, 3.4, 154},
		{"haohandpi", "root", 2.2, 4.8, 201}, {"samba", "root", 0.6, 3.2, 128},
		{"miotd", "root", 0.9, 2.6, 108}, {"netifd", "root", 0.3, 1.0, 44},
		{"ubusd", "root", 0.2, 0.6, 28}, {"logd", "root", 0.1, 0.5, 24},
		{"router-monitor", "root", 0.8, 0.9, 8},
	}
	list := make([]Process, 0, len(base))
	for i, b := range base {
		list = append(list, Process{PID: 100 + i*37, PPID: 1, User: b.user, State: "S",
			CPU: round(math.Max(0, b.cpu+1.5*math.Sin(t/7+float64(i))), 1),
			Mem: b.mem, RSS: b.rss * 1024 * 1024, Name: b.name, Cmd: b.name + " -f"})
	}
	byCPU := append([]Process(nil), list...)
	byMem := append([]Process(nil), list...)
	sort.Slice(byCPU, func(i, j int) bool { return byCPU[i].CPU > byCPU[j].CPU })
	sort.Slice(byMem, func(i, j int) bool { return byMem[i].Mem > byMem[j].Mem })
	return Processes{Total: 137, Running: 3, TopCPU: byCPU, TopMem: byMem}
}

func ptr(v float64) *float64 { return &v }

func round(v float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(v*p) / p
}

func tokenOK(token, query string) bool {
	if token == "" {
		return true
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return false
	}
	given := values.Get("token")
	return subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1
}

func requestTokenOK(token string, r *http.Request) bool {
	if token == "" {
		return true
	}
	candidates := []string{r.Header.Get("X-Router-Monitor-Token")}
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		candidates = append(candidates, strings.TrimPrefix(auth, "Bearer "))
	}
	for _, encoded := range candidates {
		given := encoded
		if decoded, err := url.QueryUnescape(encoded); err == nil {
			given = decoded
		}
		if given != "" && subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1 {
			return true
		}
	}
	return tokenOK(token, r.URL.RawQuery)
}

// counterDelta returns a non-negative increment and treats a smaller current
// value as a counter reset rather than allowing uint64 underflow.
func counterDelta(current, previous uint64) uint64 {
	if current < previous {
		return 0
	}
	return current - previous
}

func securityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
}

func makeMux(s *sampler, webDir, token string) http.Handler {
	return makeMuxBasic(s, webDir, token)
}

func makeMuxBasic(s *sampler, webDir, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		securityHeaders(w)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			w.Write([]byte(`{"error":"method not allowed"}`))
			return
		}
		switch r.URL.Path {
		case "/", "/index.html":
			data, err := os.ReadFile(filepath.Join(webDir, "index.html"))
			if err != nil {
				http.Error(w, "index.html missing", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.Method != http.MethodHead {
				w.Write(data)
			}
		case "/favicon.ico":
			w.WriteHeader(http.StatusNoContent)
		case "/api/health":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if r.Method != http.MethodHead {
				json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "version": version})
			}
		case "/api/stats":
			if !requestTokenOK(token, r) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusUnauthorized)
				if r.Method != http.MethodHead {
					w.Write([]byte(`{"error":"unauthorized"}`))
				}
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if r.Method == http.MethodHead {
				return
			}
			data, _ := json.Marshal(s.snapshot())
			w.Write(data)
		default:
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				w.Write([]byte(`{"error":"not found"}`))
			}
		}
	})
	return mux
}

func parseArgs() (config, bool) {
	cfgPath := flag.String("config", "", "config file")
	bind := flag.String("bind", "", "bind address")
	port := flag.Int("port", 0, "port")
	token := flag.String("token", "", "access token")
	interval := flag.Float64("interval", 0, "sample interval seconds")
	webDir := flag.String("web-dir", "", "web directory")
	demo := flag.Bool("demo", false, "demo data")
	showVersion := flag.Bool("version", false, "print version")
	check := flag.Bool("check", false, "validate config and web files")
	printPort := flag.Bool("print-port", false, "print the effective port")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		os.Exit(0)
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		logLine("%v", err)
		os.Exit(2)
	}
	cfg.ConfigPath = *cfgPath
	if *bind != "" {
		cfg.Bind = *bind
	}
	if *port != 0 {
		cfg.Port = *port
	}
	if *token != "" {
		cfg.Token = *token
	}
	if *interval != 0 {
		cfg.Interval = *interval
	}
	if *webDir != "" {
		cfg.WebDir = *webDir
	}
	cfg.Demo = *demo || cfg.Demo
	if cfg.Bind == "" {
		cfg.Bind = "0.0.0.0"
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		logLine("端口必须是 1..65535（当前：%d）", cfg.Port)
		os.Exit(2)
	}
	if math.IsNaN(cfg.Interval) || math.IsInf(cfg.Interval, 0) {
		logLine("采样间隔必须是有限数字")
		os.Exit(2)
	}
	if cfg.Interval < 0.2 {
		cfg.Interval = 0.2
	}
	if cfg.Interval > 3600 {
		cfg.Interval = 3600
	}
	if *printPort {
		fmt.Println(cfg.Port)
		os.Exit(0)
	}
	return cfg, *check
}

func main() {
	cfg, checkOnly := parseArgs()
	exe, _ := os.Executable()
	if cfg.WebDir == "" {
		cfg.WebDir = filepath.Join(filepath.Dir(exe), "web")
	}
	indexPath := filepath.Join(cfg.WebDir, "index.html")
	if info, err := os.Stat(indexPath); err != nil || info.IsDir() {
		if err == nil {
			err = fmt.Errorf("是目录")
		}
		logLine("网页文件不可用 %s: %v", indexPath, err)
		os.Exit(2)
	}
	if checkOnly {
		tokenState := "未设置"
		if cfg.Token != "" {
			tokenState = "已设置"
		}
		fmt.Printf("router-monitor %s\nconfig ok: bind=%s port=%d interval=%gs token=%s web=%s\n",
			version, cfg.Bind, cfg.Port, cfg.Interval, tokenState, cfg.WebDir)
		return
	}
	s := newSampler(cfg.Demo, time.Duration(cfg.Interval*float64(time.Second)))
	s.cfg = cfg
	if cfg.DataDir == "" {
		if info, err := os.Stat("/data/router-monitor"); err == nil && info.IsDir() {
			cfg.DataDir = "/data/router-monitor"
		} else {
			cfg.DataDir = filepath.Dir(exe)
		}
	}
	s.setHistoryFile(historyFileName(cfg.DataDir))
	s.setTrafficFile(trafficFileName(cfg.DataDir))
	s.setDeviceTrafficFile(deviceTrafficFileName(cfg.DataDir))
	s.setDeviceSessionFile(deviceSessionFileName(cfg.DataDir))
	s.setDeviceNameFile(deviceNameFileName(cfg.DataDir))
	s.quality = newQualityProbe(cfg)
	s.notify = newNotifier(cfg)
	wol := newWOLManager(cfg.DataDir)
	wol.start()
	defer wol.stopLoop()
	s.sampleOnce()
	stop := make(chan struct{})
	defer close(stop)
	go s.run(stop)
	go s.quality.run(stop)
	go s.notify.run(stop)
	addr := net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.Port))
	server := &http.Server{
		Addr: addr,
		Handler: makeMuxWithOptions(s, cfg.WebDir, cfg.Token, appPaths{
			ConfigPath:   cfg.ConfigPath,
			DataDir:      cfg.DataDir,
			LogFile:      filepath.Join(cfg.DataDir, "monitor.log"),
			UpdateScript: filepath.Join(cfg.DataDir, "update.sh"),
			StartScript:  "/data/router-monitor-start.sh",
		}, wol),
		ReadHeaderTimeout: 8 * time.Second,
	}
	logLine("router-monitor %s 启动：http://%s/  (demo=%s, interval=%ss, runtime=go)",
		version, addr, boolFlag(cfg.Demo), strconv.FormatFloat(cfg.Interval, 'f', -1, 64))
	if cfg.Token == "" {
		logLine("提示：未设置口令，同网段任何人都能访问。")
	}
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logLine("服务退出：%v", err)
		os.Exit(1)
	}
}
