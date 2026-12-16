package main

type WANQuality struct {
	Target      string   `json:"target"`
	LatencyMS   *float64 `json:"latency_ms"`
	JitterMS    *float64 `json:"jitter_ms"`
	LossPercent *float64 `json:"loss_percent"`
	DNSMS       *float64 `json:"dns_ms"`
	Attempts    int      `json:"attempts"`
	LastProbe   int64    `json:"last_probe"`
	Error       string   `json:"error,omitempty"`
}

type WiFiInterface struct {
	Name    string `json:"name"`
	SSID    string `json:"ssid,omitempty"`
	Band    string `json:"band,omitempty"`
	Channel int    `json:"channel,omitempty"`
	Clients int    `json:"clients"`
}

type WiFiClient struct {
	Interface        string  `json:"interface,omitempty"`
	MAC              string  `json:"mac"`
	Hostname         string  `json:"hostname,omitempty"`
	IP               string  `json:"ip,omitempty"`
	SignalDBM        int     `json:"signal_dbm"`
	NoiseDBM         int     `json:"noise_dbm"`
	SNRDB            int     `json:"snr_db"`
	Band             string  `json:"band,omitempty"`
	Channel          int     `json:"channel,omitempty"`
	RateMbps         float64 `json:"rate_mbps"`
	RXBytes          uint64  `json:"rx_bytes"`
	TXBytes          uint64  `json:"tx_bytes"`
	ConnectedSeconds int     `json:"connected_seconds"`
	InactiveMillis   int     `json:"inactive_ms"`
	Retries          uint64  `json:"retries"`
	Failed           uint64  `json:"failed"`
	TrafficAvailable bool    `json:"traffic_available,omitempty"`
	RetriesAvailable bool    `json:"retries_available,omitempty"`
	FailedAvailable  bool    `json:"failed_available,omitempty"`
}

type WiFiInfo struct {
	Available  bool              `json:"available"`
	Error      string            `json:"error,omitempty"`
	Source     string            `json:"source,omitempty"`
	Interfaces []WiFiInterface   `json:"interfaces"`
	Clients    []WiFiClient      `json:"clients"`
	UpdatedAt  int64             `json:"updated_at"`
	Probe      map[string]string `json:"-"`
}

type Device struct {
	IP             string   `json:"ip"`
	MAC            string   `json:"mac,omitempty"`
	Hostname       string   `json:"hostname,omitempty"`
	ManualHostname string   `json:"manual_hostname,omitempty"`
	Model          string   `json:"model,omitempty"`
	ModelID        string   `json:"model_id,omitempty"`
	ModelSource    string   `json:"model_source,omitempty"`
	Scope          string   `json:"scope"`
	Sources        []string `json:"sources,omitempty"`
	Connections    int      `json:"connections"`
	Ports          int      `json:"ports"`
	Download       uint64   `json:"download"`
	Upload         uint64   `json:"upload"`
	Total          uint64   `json:"total"`
	LastSeen       int64    `json:"last_seen,omitempty"`
	Online         bool     `json:"online,omitempty"`
	FirstSeen      int64    `json:"first_seen,omitempty"`
	OnlineSince    int64    `json:"online_since,omitempty"`
	OfflineSince   int64    `json:"offline_since,omitempty"`
	LastOnline     int64    `json:"last_online,omitempty"`
	LastOffline    int64    `json:"last_offline,omitempty"`
	ScanSuspect    bool     `json:"scan_suspect,omitempty"`
	LinkSpeedMbps  int      `json:"link_speed_mbps,omitempty"`
	LinkPort       string   `json:"link_port,omitempty"`
}

type DeviceSummary struct {
	Available bool     `json:"available"`
	Error     string   `json:"error,omitempty"`
	Devices   []Device `json:"devices"`
	Top       []Device `json:"top"`
	ScanHint  string   `json:"scan_hint,omitempty"`
	UpdatedAt int64    `json:"updated_at"`
}

type Alert struct {
	ID      string `json:"id"`
	Level   string `json:"level"`
	Title   string `json:"title"`
	Message string `json:"message"`
	TS      int64  `json:"ts"`
	Active  bool   `json:"active"`
}

type HistoryPoint struct {
	TS        int64   `json:"ts"`
	CPU       float64 `json:"cpu"`
	Mem       float64 `json:"mem"`
	RX        float64 `json:"rx"`
	TX        float64 `json:"tx"`
	Temp      float64 `json:"temp"`
	Conntrack int     `json:"conntrack"`
}
