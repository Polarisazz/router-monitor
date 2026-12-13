package main

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"
)

func parseIWInfo(text string) (int, int) {
	channel, freq := 0, 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "channel ") || strings.HasPrefix(lower, "channel:"):
			rest := strings.TrimSpace(line[len("channel"):])
			rest = strings.TrimLeft(rest, ": \t")
			f := strings.Fields(rest)
			if len(f) > 0 {
				channel = leadingInt(f[0])
			}
			if freq == 0 {
				freq = parseFrequencyValue(line)
			}
		case strings.HasPrefix(lower, "freq:") || strings.HasPrefix(lower, "frequency:"):
			if i := strings.IndexByte(line, ':'); i >= 0 {
				freq = parseFrequencyValue(line[i+1:])
			}
		}
	}
	return channel, freq
}

func parseIWSsid(text string) string {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "ssid "):
			return cleanSSID(line[len("ssid"):])
		case strings.HasPrefix(lower, "ssid:") || strings.HasPrefix(lower, "essid:"):
			if i := strings.IndexByte(line, ':'); i >= 0 {
				return cleanSSID(line[i+1:])
			}
		case strings.HasPrefix(lower, "ssid=") || strings.HasPrefix(lower, "ssid["):
			if i := strings.IndexByte(line, '='); i >= 0 {
				return cleanSSID(line[i+1:])
			}
		}
	}
	return ""
}

func cleanSSID(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Trim(value, `"`)
	return strings.TrimSpace(value)
}

func leadingInt(value string) int {
	value = strings.TrimLeft(value, ": \t(")
	value = strings.TrimRight(value, ",);")
	n, _ := strconv.Atoi(value)
	return n
}

func parseFrequencyValue(value string) int {
	fields := strings.Fields(value)
	for i, field := range fields {
		token := strings.Trim(field, "(),;")
		unit := ""
		number := token
		lower := strings.ToLower(token)
		switch {
		case strings.HasSuffix(lower, "mhz"):
			unit = "mhz"
			number = token[:len(token)-3]
		case strings.HasSuffix(lower, "ghz"):
			unit = "ghz"
			number = token[:len(token)-3]
		}
		if unit == "" && i+1 < len(fields) {
			next := strings.ToLower(strings.Trim(fields[i+1], "(),;"))
			if next == "mhz" || next == "ghz" {
				unit = next
			}
		}
		number = strings.Trim(number, "(),;")
		v, err := strconv.ParseFloat(number, 64)
		if err != nil || v <= 0 {
			continue
		}
		if unit == "ghz" {
			return int(v*1000 + 0.5)
		}
		if unit == "mhz" || v >= 1000 {
			return int(v + 0.5)
		}
	}
	return 0
}

func parseIWLNoise(text string, freq int) int {
	currentFreq := 0
	fallback := 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "frequency:"):
			f := strings.Fields(line)
			if len(f) >= 2 {
				currentFreq, _ = strconv.Atoi(f[1])
			}
		case strings.HasPrefix(lower, "noise:"):
			f := strings.Fields(line)
			if len(f) >= 2 {
				noise, _ := strconv.Atoi(f[1])
				if noise == 0 {
					continue
				}
				fallback = noise
				if freq > 0 && currentFreq == freq {
					return noise
				}
			}
		}
	}
	if freq > 0 {
		return 0
	}
	return fallback
}

func parseStationDump(text, iface string, defaultFreq, noise int, byMAC map[string]Device) []WiFiClient {
	out := []WiFiClient{}
	var cur *WiFiClient
	flush := func() {
		if cur != nil && cur.MAC != "" {
			if cur.Band == "" {
				cur.Band = bandFromFrequency(defaultFreq)
			}
			if cur.Channel == 0 {
				cur.Channel = frequencyToChannel(defaultFreq)
			}
			cur.TrafficAvailable = true
			cur.RetriesAvailable = true
			cur.FailedAvailable = true
			if cur.NoiseDBM == 0 {
				cur.NoiseDBM = noise
			}
			if cur.SignalDBM != 0 && cur.NoiseDBM != 0 {
				cur.SNRDB = cur.SignalDBM - cur.NoiseDBM
			}
			if d, ok := byMAC[strings.ToLower(cur.MAC)]; ok {
				cur.Hostname, cur.IP = d.Hostname, d.IP
			}
			out = append(out, *cur)
		}
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "Station ") {
			flush()
			mac := strings.Fields(strings.TrimPrefix(line, "Station "))
			if len(mac) == 0 {
				cur = nil
				continue
			}
			cur = &WiFiClient{Interface: iface, MAC: strings.ToLower(strings.TrimSuffix(mac[0], ":"))}
			continue
		}
		if cur == nil {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "signal":
			if f := strings.Fields(value); len(f) > 0 {
				cur.SignalDBM, _ = strconv.Atoi(f[0])
			}
		case "noise":
			if f := strings.Fields(value); len(f) > 0 {
				cur.NoiseDBM, _ = strconv.Atoi(f[0])
			}
		case "tx bitrate":
			cur.RateMbps = parseRate(value)
		case "rx bitrate":
			if cur.RateMbps == 0 {
				cur.RateMbps = parseRate(value)
			}
		case "connected time":
			f := strings.Fields(value)
			if len(f) > 0 {
				cur.ConnectedSeconds, _ = strconv.Atoi(f[0])
			}
		case "inactive time":
			f := strings.Fields(value)
			if len(f) > 0 {
				cur.InactiveMillis, _ = strconv.Atoi(f[0])
			}
		case "frequency":
			f := strings.Fields(value)
			if len(f) > 0 {
				freq, _ := strconv.Atoi(f[0])
				cur.Band = bandFromFrequency(freq)
				cur.Channel = frequencyToChannel(freq)
			}
		case "rx bytes":
			cur.RXBytes, _ = strconv.ParseUint(value, 10, 64)
		case "tx bytes":
			cur.TXBytes, _ = strconv.ParseUint(value, 10, 64)
		case "tx retries":
			cur.Retries, _ = strconv.ParseUint(value, 10, 64)
		case "tx failed":
			cur.Failed, _ = strconv.ParseUint(value, 10, 64)
		}
	}
	flush()
	return out
}

func parseRate(value string) float64 {
	f := strings.Fields(value)
	for i, token := range f {
		if token == "MBit/s" || token == "Mbit/s" {
			if i > 0 {
				v, _ := strconv.ParseFloat(f[i-1], 64)
				return v
			}
		}
	}
	if len(f) > 0 {
		v, _ := strconv.ParseFloat(f[0], 64)
		return v
	}
	return 0
}

func applyIwinfoSignal(client *WiFiClient, value string) {
	lower := strings.ToLower(value)
	fields := strings.Fields(value)
	signalSeen := false
	for i, field := range fields {
		token := strings.Trim(field, "(),;")
		if nextInt, ok := parseIntToken(token); ok && i+1 < len(fields) {
			next := strings.ToLower(strings.Trim(fields[i+1], "(),;"))
			if strings.HasPrefix(next, "dbm") {
				if !signalSeen {
					client.SignalDBM = nextInt
					signalSeen = true
				} else if client.NoiseDBM == 0 {
					client.NoiseDBM = nextInt
				}
			}
		}
		if strings.HasPrefix(strings.ToLower(token), "snr") && i+1 < len(fields) {
			if n, ok := parseIntToken(strings.Trim(fields[i+1], "(),;")); ok {
				client.SNRDB = n
			}
		}
	}
	if strings.Contains(lower, "snr") && client.SNRDB == 0 {
		for i, field := range fields {
			if strings.EqualFold(strings.Trim(field, "(),;"), "snr") && i+1 < len(fields) {
				if n, ok := parseIntToken(strings.Trim(fields[i+1], "(),;")); ok {
					client.SNRDB = n
				}
			}
		}
	}
	for i, field := range fields {
		if strings.EqualFold(strings.Trim(field, "(),;"), "ms") && i > 0 {
			if n, ok := parseIntToken(strings.Trim(fields[i-1], "(),;")); ok {
				client.InactiveMillis = n
			}
		}
	}
}

func parseIntToken(value string) (int, bool) {
	n, err := strconv.Atoi(strings.Trim(value, "(),;"))
	return n, err == nil
}

func parseIwinfoTraffic(line string) (uint64, uint64) {
	upper := strings.ToUpper(line)
	txAt := strings.Index(upper, "TX:")
	rxAt := strings.Index(upper, "RX:")
	if txAt < 0 && rxAt < 0 {
		return 0, 0
	}
	var rx, tx uint64
	if rxAt >= 0 {
		end := len(line)
		if txAt > rxAt {
			end = txAt
		}
		rx = parseByteCount(line[rxAt+3 : end])
	}
	if txAt >= 0 {
		end := len(line)
		if rxAt > txAt {
			end = rxAt
		}
		tx = parseByteCount(line[txAt+3 : end])
	}
	return rx, tx
}

func parseByteCount(value string) uint64 {
	fields := strings.Fields(value)
	for i, field := range fields {
		number := strings.Trim(field, "(),;")
		v, err := strconv.ParseFloat(number, 64)
		if err != nil || v < 0 || i+1 >= len(fields) {
			continue
		}
		unit := strings.ToLower(strings.Trim(fields[i+1], "(),;"))
		switch unit {
		case "bytes", "byte", "b":
			return uint64(v)
		case "kbytes", "kbyte", "kb":
			return uint64(v * 1024)
		case "mbytes", "mbyte", "mb":
			return uint64(v * 1024 * 1024)
		case "gbytes", "gbyte", "gb":
			return uint64(v * 1024 * 1024 * 1024)
		}
	}
	return 0
}

func parseMACStart(line string) (string, string, bool) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", "", false
	}
	mac, err := net.ParseMAC(strings.TrimSuffix(fields[0], ":"))
	if err != nil {
		return "", "", false
	}
	tail := ""
	if i := strings.Index(line, fields[0]); i >= 0 {
		tail = strings.TrimSpace(line[i+len(fields[0]):])
	}
	return strings.ToLower(mac.String()), tail, true
}

func finalizeWiFiClient(client *WiFiClient, defaultFreq, noise int, byMAC map[string]Device) {
	if client.MAC == "" {
		return
	}
	if client.Band == "" {
		client.Band = bandFromFrequency(defaultFreq)
	}
	if client.Channel == 0 {
		client.Channel = frequencyToChannel(defaultFreq)
	}
	if client.NoiseDBM == 0 {
		client.NoiseDBM = noise
	}
	if client.SNRDB == 0 && client.SignalDBM != 0 && client.NoiseDBM != 0 {
		client.SNRDB = client.SignalDBM - client.NoiseDBM
	}
	if d, ok := byMAC[strings.ToLower(client.MAC)]; ok {
		client.Hostname, client.IP = d.Hostname, d.IP
	}
}

func parseIwinfoQCA(text, iface string, defaultFreq, noise int, byMAC map[string]Device) ([]WiFiClient, bool) {
	lines := strings.Split(text, "\n")
	var header []string
	out := []WiFiClient{}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if header == nil {
			if strings.Contains(line, "CLIENT_MAC") && strings.Contains(line, "RX_RATE") {
				for _, field := range strings.Split(line, "|") {
					header = append(header, strings.ToUpper(strings.TrimSpace(field)))
				}
			}
			continue
		}
		mac, _, ok := parseMACStart(line)
		if !ok {
			continue
		}
		values := []string{}
		for _, field := range strings.Fields(line) {
			lower := strings.ToLower(field)
			if lower == "dbm" || lower == "%" {
				continue
			}
			values = append(values, field)
		}
		if len(values) < len(header) {
			continue
		}
		client := WiFiClient{Interface: iface, MAC: mac}
		rxRate, txRate := 0.0, 0.0
		for i, key := range header {
			if i >= len(values) {
				break
			}
			value := values[i]
			number, _ := strconv.ParseFloat(value, 64)
			switch key {
			case "RSSI":
				client.SignalDBM = int(number)
			case "NOISE":
				client.NoiseDBM = int(number)
			case "SNR":
				client.SNRDB = int(number)
			case "RX_RATE":
				rxRate = number
			case "TX_RATE":
				txRate = number
			case "RX_UC(KBYTE)", "RX_MC(KBYTE)":
				client.RXBytes += uint64(number * 1024)
				client.TrafficAvailable = true
			case "TX_UC(KBYTE)", "TX_MC(KBYTE)":
				client.TXBytes += uint64(number * 1024)
				client.TrafficAvailable = true
			case "IDLE(MS)":
				client.InactiveMillis = int(number)
			}
		}
		if txRate > 0 {
			client.RateMbps = txRate
		} else {
			client.RateMbps = rxRate
		}
		finalizeWiFiClient(&client, defaultFreq, noise, byMAC)
		out = append(out, client)
	}
	return out, header != nil
}

func parseIwinfoAssoclist(text, iface string, defaultFreq, noise int, byMAC map[string]Device) []WiFiClient {
	if clients, ok := parseIwinfoQCA(text, iface, defaultFreq, noise, byMAC); ok {
		return clients
	}
	out := []WiFiClient{}
	var cur *WiFiClient
	flush := func() {
		if cur != nil && cur.MAC != "" {
			finalizeWiFiClient(cur, defaultFreq, noise, byMAC)
			out = append(out, *cur)
		}
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if mac, tail, ok := parseMACStart(line); ok {
			flush()
			cur = &WiFiClient{Interface: iface, MAC: mac}
			applyIwinfoSignal(cur, tail)
			continue
		}
		if cur == nil {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "rx:") || strings.Contains(lower, "tx:") {
			rx, tx := parseIwinfoTraffic(line)
			cur.TrafficAvailable = true
			if rx > 0 {
				cur.RXBytes = rx
			}
			if tx > 0 {
				cur.TXBytes = tx
			}
		}
		if strings.Contains(lower, "mbit/s") {
			if rate := parseRate(line); rate > 0 {
				cur.RateMbps = rate
			}
		}
	}
	flush()
	return out
}

func parseHostapdStaList(text, iface string, defaultFreq, noise int, byMAC map[string]Device) []WiFiClient {
	out := []WiFiClient{}
	var cur *WiFiClient
	flush := func() {
		if cur != nil && cur.MAC != "" {
			finalizeWiFiClient(cur, defaultFreq, noise, byMAC)
			out = append(out, *cur)
		}
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.EqualFold(line, "OK") || strings.HasPrefix(strings.ToUpper(line), "FAIL") {
			continue
		}
		if mac, _, ok := parseMACStart(line); ok && !strings.Contains(line, "=") {
			flush()
			cur = &WiFiClient{Interface: iface, MAC: mac}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if cur == nil {
			if key != "dot11rsnastatsstaaddress" {
				continue
			}
			if mac, _, ok := parseMACStart(value); ok {
				cur = &WiFiClient{Interface: iface, MAC: mac}
			}
			continue
		}
		switch key {
		case "signal":
			cur.SignalDBM, _ = strconv.Atoi(value)
		case "noise":
			cur.NoiseDBM, _ = strconv.Atoi(value)
		case "rx bytes", "rx_bytes":
			cur.RXBytes, _ = strconv.ParseUint(value, 10, 64)
			cur.TrafficAvailable = true
		case "tx bytes", "tx_bytes":
			cur.TXBytes, _ = strconv.ParseUint(value, 10, 64)
			cur.TrafficAvailable = true
		case "connected time", "connected_time":
			cur.ConnectedSeconds, _ = strconv.Atoi(value)
		case "inactive time", "inactive_msec":
			cur.InactiveMillis, _ = strconv.Atoi(value)
		case "tx retries", "tx_retries":
			cur.Retries, _ = strconv.ParseUint(value, 10, 64)
			cur.RetriesAvailable = true
		case "tx failed", "tx_failed":
			cur.Failed, _ = strconv.ParseUint(value, 10, 64)
			cur.FailedAvailable = true
		case "frequency", "freq":
			if freq, err := strconv.Atoi(value); err == nil {
				cur.Band = bandFromFrequency(freq)
				cur.Channel = frequencyToChannel(freq)
			}
		case "tx_bitrate", "rx_bitrate":
			if cur.RateMbps == 0 {
				cur.RateMbps = parseRate(value)
			}
		}
	}
	flush()
	return out
}

type ubusClientRate struct {
	RX int `json:"rx"`
	TX int `json:"tx"`
}

type ubusClientBytes struct {
	RX uint64 `json:"rx"`
	TX uint64 `json:"tx"`
}

type ubusClientInfo struct {
	Auth          bool            `json:"auth"`
	Assoc         bool            `json:"assoc"`
	Authorized    bool            `json:"authorized"`
	AID           int             `json:"aid"`
	Signal        int             `json:"signal"`
	ConnectedTime int             `json:"connected_time"`
	Inactive      int             `json:"inactive"`
	Bytes         ubusClientBytes `json:"bytes"`
	Rate          ubusClientRate  `json:"rate"`
}

type ubusClients struct {
	Frequency int                       `json:"freq"`
	Clients   map[string]ubusClientInfo `json:"clients"`
}

func parseUbusClients(text, iface string, defaultFreq, noise int, byMAC map[string]Device) []WiFiClient {
	var payload ubusClients
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return nil
	}
	freq := payload.Frequency
	if freq == 0 {
		freq = defaultFreq
	}
	out := make([]WiFiClient, 0, len(payload.Clients))
	for key, raw := range payload.Clients {
		key = strings.ReplaceAll(strings.TrimSpace(key), "_", ":")
		mac, err := net.ParseMAC(strings.TrimSuffix(key, ":"))
		if err != nil {
			continue
		}
		rate := raw.Rate.TX
		if rate == 0 {
			rate = raw.Rate.RX
		}
		client := WiFiClient{
			Interface:        iface,
			MAC:              strings.ToLower(mac.String()),
			SignalDBM:        raw.Signal,
			Band:             bandFromFrequency(freq),
			RateMbps:         float64(rate) / 1000,
			RXBytes:          raw.Bytes.RX,
			TXBytes:          raw.Bytes.TX,
			TrafficAvailable: true,
			ConnectedSeconds: raw.ConnectedTime,
			InactiveMillis:   raw.Inactive,
		}
		finalizeWiFiClient(&client, freq, noise, byMAC)
		out = append(out, client)
	}
	return out
}

type iwinfoRPCStats struct {
	Bytes   uint64  `json:"bytes"`
	Packets uint64  `json:"packets"`
	Rate    int     `json:"rate"`
	Retries *uint64 `json:"retries"`
	Failed  *uint64 `json:"failed"`
}

type iwinfoRPCClient struct {
	MAC           string         `json:"mac"`
	Signal        int            `json:"signal"`
	Noise         int            `json:"noise"`
	Inactive      int            `json:"inactive"`
	ConnectedTime int            `json:"connected_time"`
	RX            iwinfoRPCStats `json:"rx"`
	TX            iwinfoRPCStats `json:"tx"`
}

type iwinfoRPCResult struct {
	Results []iwinfoRPCClient `json:"results"`
}

func parseIwinfoRPC(text, iface string, defaultFreq, noise int, byMAC map[string]Device) []WiFiClient {
	var payload iwinfoRPCResult
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return nil
	}
	out := make([]WiFiClient, 0, len(payload.Results))
	for _, raw := range payload.Results {
		mac, err := net.ParseMAC(strings.TrimSuffix(strings.TrimSpace(raw.MAC), ":"))
		if err != nil {
			continue
		}
		rate := raw.TX.Rate
		if rate == 0 {
			rate = raw.RX.Rate
		}
		client := WiFiClient{
			Interface:        iface,
			MAC:              strings.ToLower(mac.String()),
			SignalDBM:        raw.Signal,
			NoiseDBM:         raw.Noise,
			Band:             bandFromFrequency(defaultFreq),
			RateMbps:         float64(rate) / 1000,
			RXBytes:          raw.RX.Bytes,
			TXBytes:          raw.TX.Bytes,
			TrafficAvailable: true,
			ConnectedSeconds: raw.ConnectedTime,
			InactiveMillis:   raw.Inactive,
		}
		if raw.TX.Retries != nil {
			client.Retries = *raw.TX.Retries
			client.RetriesAvailable = true
		}
		if raw.TX.Failed != nil {
			client.Failed = *raw.TX.Failed
			client.FailedAvailable = true
		}
		finalizeWiFiClient(&client, defaultFreq, noise, byMAC)
		out = append(out, client)
	}
	return out
}

func parseBridgeFDB(text string, wireless map[string]bool, local map[string]bool) []WiFiClient {
	out := []WiFiClient{}
	for _, raw := range strings.Split(text, "\n") {
		fields := strings.Fields(raw)
		if len(fields) < 3 {
			continue
		}
		mac, err := net.ParseMAC(strings.TrimSuffix(fields[0], ":"))
		if err != nil {
			continue
		}
		if mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
			continue
		}
		dev := ""
		for i := 1; i+1 < len(fields); i++ {
			if fields[i] == "dev" {
				dev = fields[i+1]
				break
			}
		}
		if !wireless[dev] || local[mac.String()] {
			continue
		}
		out = append(out, WiFiClient{Interface: dev, MAC: mac.String()})
	}
	return out
}

var ipNeighStates = map[string]bool{
	"REACHABLE": true, "STALE": true, "DELAY": true, "PROBE": true,
	"FAILED": true, "INCOMPLETE": true, "NOARP": true, "PERMANENT": true,
}

func parseIPNeigh(text string) (map[string]string, map[string]string) {
	macs := map[string]string{}
	states := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || !isPrivateIPv4(fields[0]) {
			continue
		}
		ip := fields[0]
		macText := ""
		state := ""
		for i := 1; i < len(fields); i++ {
			switch {
			case fields[i] == "lladdr" && i+1 < len(fields):
				macText = strings.ToLower(fields[i+1])
			case ipNeighStates[strings.ToUpper(fields[i])]:
				state = strings.ToUpper(fields[i])
			}
		}
		hw, err := net.ParseMAC(macText)
		if err != nil || hw[0]&1 != 0 {
			continue
		}
		macs[ip] = hw.String()
		if state != "" {
			states[ip] = state
		}
	}
	return macs, states
}

func parseKeyValue(text, key string) string {
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), key) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func bandFromFrequency(freq int) string {
	switch {
	case freq >= 2400 && freq < 3000:
		return "2.4G"
	case freq >= 4900 && freq < 5925:
		return "5G"
	case freq >= 5925 && freq < 7125:
		return "6G"
	default:
		return ""
	}
}

func enrichWiFiClients(clients []WiFiClient, bands map[string]string, channels map[string]int) {
	for i := range clients {
		if clients[i].Channel == 0 {
			clients[i].Channel = channels[clients[i].Interface]
		}
		if clients[i].Band == "" {
			clients[i].Band = bands[clients[i].Interface]
		}
		if clients[i].Band == "" && clients[i].Channel > 0 {
			clients[i].Band = bandFromFrequency(channelToFrequency(clients[i].Channel))
		}
	}
}

func frequencyToChannel(freq int) int {
	switch {
	case freq == 2484:
		return 14
	case freq >= 2400 && freq < 2500:
		return (freq - 2407) / 5
	case freq >= 4900 && freq < 5925:
		return (freq - 5000) / 5
	case freq >= 5925 && freq < 7125:
		return (freq - 5950) / 5
	default:
		return 0
	}
}

func channelToFrequency(channel int) int {
	if channel <= 0 {
		return 0
	}
	if channel == 14 {
		return 2484
	}
	if channel < 14 {
		return 2407 + channel*5
	}
	return 5000 + channel*5
}
