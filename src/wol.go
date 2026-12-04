package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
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

const (
	wolFileName      = "wol.json"
	wolDefaultIface  = "br-lan"
	wolDefaultPort   = 9
	wolBemfaServer   = "bemfa.com"
	wolBemfaPort     = 8344
	wolMaxDevices    = 64
	wolMaxTopics     = 8
	wolRequestLimit  = 64 * 1024
	wolBemfaTimeout  = 10 * time.Second
	wolBemfaPingTime = 30 * time.Second
)

type wolDevice struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	MAC        string `json:"mac"`
	Broadcast  string `json:"broadcast,omitempty"`
	Port       int    `json:"port"`
	Topic      string `json:"topic,omitempty"`
	Enabled    bool   `json:"enabled"`
	LastWake   int64  `json:"last_wake,omitempty"`
	LastResult string `json:"last_result,omitempty"`
	LastError  string `json:"last_error,omitempty"`
	WakeCount  int    `json:"wake_count,omitempty"`
}

type wolSettings struct {
	Interface    string `json:"interface"`
	Port         int    `json:"port"`
	BemfaEnabled bool   `json:"bemfa_enabled"`
	BemfaUID     string `json:"bemfa_uid"`
	BemfaServer  string `json:"bemfa_server"`
	BemfaPort    int    `json:"bemfa_port"`
}

type wolBemfaStatus struct {
	State        string `json:"state"`
	Updated      int64  `json:"updated"`
	LastMessage  string `json:"last_message,omitempty"`
	LastWake     int64  `json:"last_wake,omitempty"`
	LastWakeName string `json:"last_wake_name,omitempty"`
	Error        string `json:"error,omitempty"`
}

type wolInterface struct {
	Name      string `json:"name"`
	Up        bool   `json:"up"`
	IPv4      string `json:"ipv4,omitempty"`
	Broadcast string `json:"broadcast,omitempty"`
}

type wolCandidate struct {
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Hostname string `json:"hostname,omitempty"`
	Scope    string `json:"scope,omitempty"`
}

type wolAutostart struct {
	StartScript       string `json:"start_script"`
	StartScriptExists bool   `json:"start_script_exists"`
	FirewallInclude   bool   `json:"firewall_include"`
	Enabled           bool   `json:"enabled"`
	Demo              bool   `json:"demo,omitempty"`
	Note              string `json:"note,omitempty"`
}

type wolWakeResult struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	MAC     string   `json:"mac"`
	OK      bool     `json:"ok"`
	Sent    int      `json:"sent"`
	Targets []string `json:"targets,omitempty"`
	Ports   []int    `json:"ports,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type wolDeviceInput struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MAC       string `json:"mac"`
	Broadcast string `json:"broadcast"`
	Port      int    `json:"port"`
	Topic     string `json:"topic"`
	Enabled   *bool  `json:"enabled"`
}

func (in wolDeviceInput) device(defaultEnabled bool) wolDevice {
	enabled := defaultEnabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return wolDevice{
		ID: in.ID, Name: in.Name, MAC: in.MAC, Broadcast: in.Broadcast,
		Port: in.Port, Topic: in.Topic, Enabled: enabled,
	}
}

type wolStore struct {
	Version  int         `json:"version"`
	Settings wolSettings `json:"settings"`
	Devices  []wolDevice `json:"devices"`
}

type wolManager struct {
	mu       sync.Mutex
	path     string
	devices  []wolDevice
	settings wolSettings
	status   wolBemfaStatus

	writeMu sync.Mutex
	conn    net.Conn
	started bool
	kick    chan struct{}
	stop    chan struct{}
}

func defaultWOLSettings() wolSettings {
	return wolSettings{
		Interface:   wolDefaultIface,
		Port:        wolDefaultPort,
		BemfaServer: wolBemfaServer,
		BemfaPort:   wolBemfaPort,
	}
}

func newWOLManager(dataDir string) *wolManager {
	m := &wolManager{
		settings: defaultWOLSettings(),
		kick:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		status:   wolBemfaStatus{State: "disabled"},
	}
	if strings.TrimSpace(dataDir) != "" {
		m.path = filepath.Join(dataDir, wolFileName)
	}
	m.load()
	return m
}

func (m *wolManager) load() {
	if m.path == "" {
		return
	}
	data, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var store wolStore
	if json.Unmarshal(data, &store) != nil {
		return
	}
	settings := sanitizeWOLSettings(store.Settings, false)
	devices := make([]wolDevice, 0, len(store.Devices))
	for _, dev := range store.Devices {
		clean, err := sanitizeWOLDevice(dev, settings)
		if err != nil {
			continue
		}
		if clean.ID == "" {
			clean.ID = newWOLID()
		}
		devices = append(devices, clean)
	}
	m.settings = settings
	m.devices = devices
}

func (m *wolManager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	store := wolStore{Version: 1, Settings: m.settings, Devices: m.devices}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(m.path, data, 0o600)
}

func (m *wolManager) start() {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()
	go m.loop()
}

func (m *wolManager) stopLoop() {
	m.mu.Lock()
	if !m.started {
		m.mu.Unlock()
		return
	}
	m.started = false
	close(m.stop)
	conn := m.conn
	m.conn = nil
	m.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (m *wolManager) reconfigure() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (m *wolManager) loop() {
	defer func() {
		m.mu.Lock()
		if m.conn != nil {
			_ = m.conn.Close()
			m.conn = nil
		}
		m.mu.Unlock()
	}()
	for {
		select {
		case <-m.stop:
			return
		default:
		}

		settings, topics, err := m.bemfaConfig()
		if err != nil {
			m.setBemfaState("error", err.Error())
			if !m.waitNext(15 * time.Second) {
				return
			}
			continue
		}
		if !settings.BemfaEnabled {
			m.setBemfaState("disabled", "")
			if !m.waitNext(15 * time.Second) {
				return
			}
			continue
		}

		m.setBemfaState("connecting", "")
		err = m.runBemfaSession(settings, topics)
		if m.isStopping() {
			return
		}
		if err != nil {
			m.setBemfaState("disconnected", err.Error())
		} else {
			m.setBemfaState("disconnected", "")
		}
		if !m.waitNext(10 * time.Second) {
			return
		}
	}
}

func (m *wolManager) isStopping() bool {
	select {
	case <-m.stop:
		return true
	default:
		return false
	}
}

func (m *wolManager) waitNext(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-m.stop:
		return false
	case <-m.kick:
		return true
	case <-timer.C:
		return true
	}
}

func (m *wolManager) bemfaConfig() (wolSettings, []string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	settings := m.settings
	if !settings.BemfaEnabled {
		return settings, nil, nil
	}
	if _, err := normalizeWOLUID(settings.BemfaUID); err != nil {
		return settings, nil, err
	}
	topics := make([]string, 0, wolMaxTopics)
	for _, dev := range m.devices {
		if dev.Topic == "" || !dev.Enabled {
			continue
		}
		topics = append(topics, dev.Topic)
	}
	if len(topics) < 1 {
		return settings, nil, fmt.Errorf("巴法云已启用，但没有设备配置巴法主题")
	}
	if len(topics) > wolMaxTopics {
		return settings, nil, fmt.Errorf("巴法主题最多 %d 个，当前 %d 个", wolMaxTopics, len(topics))
	}
	return settings, topics, nil
}

func (m *wolManager) setBemfaState(state, errText string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.State = state
	m.status.Updated = time.Now().Unix()
	m.status.Error = errText
	if state == "connected" {
		m.status.Error = ""
	}
}

func (m *wolManager) runBemfaSession(settings wolSettings, topics []string) error {
	addr := net.JoinHostPort(settings.BemfaServer, strconv.Itoa(settings.BemfaPort))
	conn, err := net.DialTimeout("tcp", addr, wolBemfaTimeout)
	if err != nil {
		return fmt.Errorf("连接巴法云 %s 失败：%v", addr, err)
	}
	m.mu.Lock()
	m.conn = conn
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.conn == conn {
			m.conn = nil
		}
		m.mu.Unlock()
		_ = conn.Close()
	}()

	subscribe := fmt.Sprintf("cmd=1&uid=%s&topic=%s\r\n", settings.BemfaUID, strings.Join(topics, ","))
	if err := m.writeConn(conn, subscribe); err != nil {
		return fmt.Errorf("发送巴法云订阅失败：%v", err)
	}
	m.setBemfaState("connected", "")

	done := make(chan struct{})
	defer close(done)
	go m.bemfaHeartbeat(conn, done)

	reader := bufio.NewReader(conn)
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			if m.isStopping() {
				return nil
			}
			return fmt.Errorf("巴法云连接断开：%v", readErr)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		m.handleBemfaLine(conn, line)
	}
}

func (m *wolManager) bemfaHeartbeat(conn net.Conn, done <-chan struct{}) {
	ticker := time.NewTicker(wolBemfaPingTime)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			if err := m.writeConn(conn, "ping\r\n"); err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

func (m *wolManager) writeConn(conn net.Conn, text string) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := io.WriteString(conn, text)
	return err
}

func (m *wolManager) handleBemfaLine(conn net.Conn, line string) {
	switch {
	case strings.HasPrefix(line, "cmd=1&res=0"):
		m.setBemfaState("error", "巴法云订阅失败：主题必须是 TCP 设备（type=3），且私钥正确")
		return
	case strings.HasPrefix(line, "cmd=1&res=1"):
		m.setBemfaState("connected", "")
		return
	case !strings.HasPrefix(line, "cmd=2"):
		return
	}

	values, err := url.ParseQuery(line)
	if err != nil {
		return
	}
	topic := values.Get("topic")
	msg := values.Get("msg")
	if msg == "" {
		return
	}
	topic = strings.TrimSuffix(strings.TrimSuffix(topic, "/set"), "/up")

	m.mu.Lock()
	m.status.LastMessage = topic + " " + msg
	m.status.Updated = time.Now().Unix()
	m.mu.Unlock()

	switch {
	case msg == "on" || strings.HasPrefix(msg, "on#"):
		dev := m.deviceByTopic(topic)
		if dev == nil {
			return
		}
		if !dev.Enabled {
			m.mu.Lock()
			m.status.LastMessage = topic + " " + msg + "（设备已停用）"
			m.mu.Unlock()
			return
		}
		result := m.wakeDeviceByID(dev.ID)
		if !result.OK {
			return
		}
		go func() {
			time.Sleep(3 * time.Second)
			_ = m.writeConn(conn, fmt.Sprintf("cmd=2&uid=%s&topic=%s/set&msg=off\r\n",
				m.currentBemfaUID(), topic))
		}()
	case msg == "off":
		// WOL 只能开机，不能关机；保留状态显示即可。
	}
}

func (m *wolManager) currentBemfaUID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings.BemfaUID
}

func (m *wolManager) deviceByTopic(topic string) *wolDevice {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.devices {
		if m.devices[i].Topic == topic {
			dev := m.devices[i]
			return &dev
		}
	}
	return nil
}

func (m *wolManager) response(s *sampler, paths appPaths) map[string]interface{} {
	m.mu.Lock()
	devices := append([]wolDevice(nil), m.devices...)
	settings := m.settings
	status := m.status
	m.mu.Unlock()
	if status.State == "" {
		status.State = "disabled"
	}
	sort.SliceStable(devices, func(i, j int) bool {
		if devices[i].Enabled != devices[j].Enabled {
			return devices[i].Enabled
		}
		return strings.ToLower(devices[i].Name) < strings.ToLower(devices[j].Name)
	})

	candidates := []wolCandidate{}
	if s != nil {
		snap := s.snapshot()
		seen := map[string]bool{}
		for _, dev := range snap.Devices.Devices {
			mac, err := normalizeWOLMAC(dev.MAC)
			if err != nil || seen[mac] {
				continue
			}
			seen[mac] = true
			candidates = append(candidates, wolCandidate{
				IP: dev.IP, MAC: mac, Hostname: dev.Hostname, Scope: dev.Scope,
			})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return strings.ToLower(candidates[i].Hostname) < strings.ToLower(candidates[j].Hostname)
	})

	return map[string]interface{}{
		"version":       version,
		"settings":      settings,
		"devices":       devices,
		"status":        status,
		"interfaces":    listWOLInterfaces(),
		"candidates":    candidates,
		"autostart":     wolAutostartStatus(paths),
		"default_iface": wolDefaultIface,
		"max_devices":   wolMaxDevices,
	}
}

func wolDiagnostics(m *wolManager) map[string]interface{} {
	if m == nil {
		return map[string]interface{}{"available": false}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	topics := 0
	enabled := 0
	for _, dev := range m.devices {
		if dev.Topic != "" {
			topics++
		}
		if dev.Enabled {
			enabled++
		}
	}
	return map[string]interface{}{
		"available":            true,
		"interface":            m.settings.Interface,
		"port":                 m.settings.Port,
		"device_count":         len(m.devices),
		"enabled_count":        enabled,
		"topic_count":          topics,
		"bemfa_enabled":        m.settings.BemfaEnabled,
		"bemfa_uid_set":        m.settings.BemfaUID != "",
		"bemfa_state":          m.status.State,
		"bemfa_last_error":     m.status.Error,
		"bemfa_last_wake":      m.status.LastWake,
		"bemfa_last_wake_name": m.status.LastWakeName,
	}
}

func (m *wolManager) addDevice(dev wolDevice) (wolDevice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.devices) >= wolMaxDevices {
		return wolDevice{}, fmt.Errorf("最多保存 %d 个设备", wolMaxDevices)
	}
	clean, err := sanitizeWOLDevice(dev, m.settings)
	if err != nil {
		return wolDevice{}, err
	}
	clean.ID = newWOLID()
	clean.LastWake, clean.LastResult, clean.LastError, clean.WakeCount = 0, "", "", 0
	for _, existing := range m.devices {
		if strings.EqualFold(existing.Name, clean.Name) {
			return wolDevice{}, fmt.Errorf("设备名称已存在：%s", clean.Name)
		}
	}
	m.devices = append(m.devices, clean)
	if err := m.saveLocked(); err != nil {
		m.devices = m.devices[:len(m.devices)-1]
		return wolDevice{}, fmt.Errorf("保存设备失败：%v", err)
	}
	return clean, nil
}

func (m *wolManager) updateDevice(dev wolDevice) (wolDevice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i := range m.devices {
		if m.devices[i].ID == dev.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return wolDevice{}, fmt.Errorf("找不到设备")
	}
	clean, err := sanitizeWOLDevice(dev, m.settings)
	if err != nil {
		return wolDevice{}, err
	}
	for i := range m.devices {
		if i != idx && strings.EqualFold(m.devices[i].Name, clean.Name) {
			return wolDevice{}, fmt.Errorf("设备名称已存在：%s", clean.Name)
		}
	}
	clean.ID = m.devices[idx].ID
	clean.LastWake = m.devices[idx].LastWake
	clean.LastResult = m.devices[idx].LastResult
	clean.LastError = m.devices[idx].LastError
	clean.WakeCount = m.devices[idx].WakeCount
	old := m.devices[idx]
	m.devices[idx] = clean
	if err := m.saveLocked(); err != nil {
		m.devices[idx] = old
		return wolDevice{}, fmt.Errorf("保存设备失败：%v", err)
	}
	m.kickBemfaLocked()
	return clean, nil
}

func (m *wolManager) deleteDevice(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i := range m.devices {
		if m.devices[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("找不到设备")
	}
	old := m.devices
	m.devices = append(append([]wolDevice(nil), m.devices[:idx]...), m.devices[idx+1:]...)
	if err := m.saveLocked(); err != nil {
		m.devices = old
		return fmt.Errorf("保存设备失败：%v", err)
	}
	m.kickBemfaLocked()
	return nil
}

func (m *wolManager) kickBemfaLocked() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
	if m.conn != nil {
		_ = m.conn.Close()
	}
}

func (m *wolManager) updateSettings(settings wolSettings) (wolSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	clean := sanitizeWOLSettings(settings, true)
	if err := validateWOLSettings(clean); err != nil {
		return wolSettings{}, err
	}
	old := m.settings
	m.settings = clean
	if err := m.saveLocked(); err != nil {
		m.settings = old
		return wolSettings{}, fmt.Errorf("保存设置失败：%v", err)
	}
	m.kickBemfaLocked()
	return clean, nil
}

func (m *wolManager) wakeDeviceByID(id string) wolWakeResult {
	m.mu.Lock()
	idx := -1
	for i := range m.devices {
		if m.devices[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return wolWakeResult{ID: id, Error: "找不到设备"}
	}
	if !m.devices[idx].Enabled {
		m.mu.Unlock()
		return wolWakeResult{ID: id, Error: "设备已停用"}
	}
	dev := m.devices[idx]
	iface := m.settings.Interface
	m.mu.Unlock()

	targets := wolTargets(iface, dev.Broadcast)
	ports := wolPorts(dev.Port)
	sent, failures := sendWOLPacket(dev.MAC, targets, ports)
	result := wolWakeResult{
		ID: dev.ID, Name: dev.Name, MAC: dev.MAC, Sent: sent,
		Targets: targets, Ports: ports, OK: sent > 0,
	}
	if sent == 0 {
		if len(failures) > 0 {
			result.Error = failures[0]
		} else {
			result.Error = "没有可用的广播地址"
		}
	}

	now := time.Now().Unix()
	m.mu.Lock()
	for i := range m.devices {
		if m.devices[i].ID != dev.ID {
			continue
		}
		m.devices[i].LastWake = now
		m.devices[i].WakeCount++
		if result.OK {
			m.devices[i].LastResult = "success"
			m.devices[i].LastError = ""
		} else {
			m.devices[i].LastResult = "failed"
			m.devices[i].LastError = result.Error
		}
		break
	}
	m.status.LastWake = now
	m.status.LastWakeName = dev.Name
	m.status.Updated = now
	if err := m.saveLocked(); err != nil && result.OK {
		result.Error = "已发送，但保存唤醒记录失败：" + err.Error()
	}
	m.mu.Unlock()
	return result
}

func (m *wolManager) wakeByName(name string) wolWakeResult {
	m.mu.Lock()
	id := ""
	for i := range m.devices {
		if strings.EqualFold(m.devices[i].Name, strings.TrimSpace(name)) {
			id = m.devices[i].ID
			break
		}
	}
	m.mu.Unlock()
	if id == "" {
		return wolWakeResult{Name: name, Error: "找不到设备"}
	}
	return m.wakeDeviceByID(id)
}

func (m *wolManager) wakeAll() []wolWakeResult {
	m.mu.Lock()
	ids := make([]string, 0, len(m.devices))
	for _, dev := range m.devices {
		if dev.Enabled {
			ids = append(ids, dev.ID)
		}
	}
	m.mu.Unlock()
	results := make([]wolWakeResult, 0, len(ids))
	for _, id := range ids {
		results = append(results, m.wakeDeviceByID(id))
	}
	return results
}

func listWOLInterfaces() []wolInterface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []wolInterface{}
	}
	out := []wolInterface{}
	for _, iface := range ifaces {
		item := wolInterface{Name: iface.Name, Up: iface.Flags&net.FlagUp != 0}
		addrs, err := iface.Addrs()
		if err == nil {
			for _, addr := range addrs {
				ipnet, ok := addr.(*net.IPNet)
				if !ok {
					continue
				}
				ip4 := ipnet.IP.To4()
				if ip4 == nil {
					continue
				}
				item.IPv4 = ip4.String() + "/" + strconv.Itoa(prefixLen(ipnet.Mask))
				if bcast := ipv4Broadcast(ipnet); bcast != "" {
					item.Broadcast = bcast
				}
				break
			}
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func wolTargets(iface, configured string) []string {
	targets := []string{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if net.ParseIP(value).To4() == nil {
			return
		}
		for _, existing := range targets {
			if existing == value {
				return
			}
		}
		targets = append(targets, value)
	}
	add(configured)
	for _, item := range listWOLInterfaces() {
		if iface != "" && item.Name != iface {
			continue
		}
		add(item.Broadcast)
	}
	if len(targets) == 0 {
		for _, item := range listWOLInterfaces() {
			add(item.Broadcast)
		}
	}
	add("255.255.255.255")
	return targets
}

func wolPorts(port int) []int {
	if port <= 0 || port > 65535 {
		port = wolDefaultPort
	}
	ports := []int{port}
	if port != 9 {
		ports = append(ports, 9)
	}
	return ports
}

func sendWOLPacket(mac string, targets []string, ports []int) (int, []string) {
	packet, err := wolMagicPacket(mac)
	if err != nil {
		return 0, []string{err.Error()}
	}
	sent := 0
	failures := []string{}
	for _, target := range targets {
		ip := net.ParseIP(target).To4()
		if ip == nil {
			continue
		}
		for _, port := range ports {
			conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: port})
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s:%d %v", target, port, err))
				continue
			}
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_, err = conn.Write(packet)
			_ = conn.Close()
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s:%d %v", target, port, err))
				continue
			}
			sent++
		}
	}
	return sent, failures
}

func wolMagicPacket(mac string) ([]byte, error) {
	normalized, err := normalizeWOLMAC(mac)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(strings.ReplaceAll(normalized, ":", ""))
	if err != nil || len(raw) != 6 {
		return nil, fmt.Errorf("MAC 地址无效")
	}
	packet := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		packet = append(packet, 0xff)
	}
	for i := 0; i < 16; i++ {
		packet = append(packet, raw...)
	}
	return packet, nil
}

func normalizeWOLMAC(value string) (string, error) {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, "-", "")
	value = strings.ReplaceAll(value, ":", "")
	value = strings.ToLower(value)
	if len(value) != 12 {
		return "", fmt.Errorf("MAC 地址应为 12 位十六进制")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", fmt.Errorf("MAC 地址包含非十六进制字符")
	}
	parts := make([]string, 6)
	for i := 0; i < 6; i++ {
		parts[i] = strings.ToUpper(value[i*2 : i*2+2])
	}
	normalized := strings.Join(parts, ":")
	if normalized == "00:00:00:00:00:00" || normalized == "FF:FF:FF:FF:FF:FF" {
		return "", fmt.Errorf("MAC 地址不能是全 0 或全 F")
	}
	return normalized, nil
}

func normalizeWOLUID(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", fmt.Errorf("巴法云私钥不能为空")
	}
	if len(value) != 32 {
		return "", fmt.Errorf("巴法云私钥应为 32 位十六进制")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", fmt.Errorf("巴法云私钥包含非十六进制字符")
	}
	return value, nil
}

func sanitizeWOLDevice(dev wolDevice, settings wolSettings) (wolDevice, error) {
	dev.Name = strings.TrimSpace(dev.Name)
	if dev.Name == "" {
		return dev, fmt.Errorf("设备名称不能为空")
	}
	if len([]rune(dev.Name)) > 64 {
		return dev, fmt.Errorf("设备名称不能超过 64 个字符")
	}
	if strings.ContainsAny(dev.Name, "\r\n\t") {
		return dev, fmt.Errorf("设备名称不能包含换行或制表符")
	}
	mac, err := normalizeWOLMAC(dev.MAC)
	if err != nil {
		return dev, err
	}
	dev.MAC = mac
	if dev.Port == 0 {
		dev.Port = settings.Port
	}
	if dev.Port == 0 {
		dev.Port = wolDefaultPort
	}
	if dev.Port < 1 || dev.Port > 65535 {
		return dev, fmt.Errorf("WOL 端口必须是 1..65535")
	}
	dev.Broadcast = strings.TrimSpace(dev.Broadcast)
	if dev.Broadcast != "" {
		ip := net.ParseIP(dev.Broadcast).To4()
		if ip == nil {
			return dev, fmt.Errorf("广播地址必须是 IPv4，例如 192.168.31.255")
		}
		dev.Broadcast = ip.String()
	}
	dev.Topic = strings.TrimSpace(dev.Topic)
	if dev.Topic != "" {
		if len(dev.Topic) > 64 {
			return dev, fmt.Errorf("巴法主题不能超过 64 个字符")
		}
		for _, r := range dev.Topic {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
				(r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
				continue
			}
			return dev, fmt.Errorf("巴法主题只能包含字母、数字、下划线、短横线或点")
		}
	}
	return dev, nil
}

func sanitizeWOLSettings(settings wolSettings, strict bool) wolSettings {
	settings.Interface = strings.TrimSpace(settings.Interface)
	if settings.Interface == "" {
		settings.Interface = wolDefaultIface
	}
	if settings.Port == 0 {
		settings.Port = wolDefaultPort
	}
	settings.BemfaUID = strings.ToLower(strings.TrimSpace(settings.BemfaUID))
	settings.BemfaServer = strings.TrimSpace(settings.BemfaServer)
	if settings.BemfaServer == "" {
		settings.BemfaServer = wolBemfaServer
	}
	if settings.BemfaPort == 0 {
		settings.BemfaPort = wolBemfaPort
	}
	if strict && !settings.BemfaEnabled && settings.BemfaUID == "" {
		settings.BemfaServer = wolBemfaServer
		settings.BemfaPort = wolBemfaPort
	}
	return settings
}

func validateWOLSettings(settings wolSettings) error {
	if settings.Interface == "" || len(settings.Interface) > 32 {
		return fmt.Errorf("网络接口名称不合法")
	}
	for _, r := range settings.Interface {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' || r == ':' {
			continue
		}
		return fmt.Errorf("网络接口名称不合法")
	}
	if settings.Port < 1 || settings.Port > 65535 {
		return fmt.Errorf("WOL 端口必须是 1..65535")
	}
	if settings.BemfaEnabled {
		if _, err := normalizeWOLUID(settings.BemfaUID); err != nil {
			return err
		}
	}
	if len(settings.BemfaServer) == 0 || len(settings.BemfaServer) > 128 {
		return fmt.Errorf("巴法云服务器地址不合法")
	}
	for _, r := range settings.BemfaServer {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '.' || r == '-' || r == ':' {
			continue
		}
		return fmt.Errorf("巴法云服务器地址不合法")
	}
	if settings.BemfaPort < 1 || settings.BemfaPort > 65535 {
		return fmt.Errorf("巴法云端口必须是 1..65535")
	}
	return nil
}

func newWOLID() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

func wolAutostartStatus(paths appPaths) wolAutostart {
	start := strings.TrimSpace(paths.StartScript)
	if start == "" {
		start = "/data/router-monitor-start.sh"
	}
	status := wolAutostart{StartScript: start}
	if runtime.GOOS != "linux" {
		status.Demo = true
		status.Note = "当前是本地演示环境；在路由器上会检测 /etc/config/firewall 的 router_monitor include。"
		return status
	}
	if info, err := os.Stat(start); err == nil && !info.IsDir() {
		status.StartScriptExists = true
	}
	data, err := os.ReadFile("/etc/config/firewall")
	if err == nil {
		text := string(data)
		if strings.Contains(text, "router_monitor") && strings.Contains(text, start) {
			status.FirewallInclude = true
		}
	}
	status.Enabled = status.StartScriptExists && status.FirewallInclude
	switch {
	case status.Enabled:
		status.Note = "已注册防火墙 include，开机自动启动。"
	case !status.StartScriptExists:
		status.Note = "找不到启动脚本，请重新执行 install.sh。"
	default:
		status.Note = "未检测到 firewall.router_monitor；执行 install.sh 或更新到 1.6.0 后会补齐。"
	}
	return status
}

func handleWOL(w http.ResponseWriter, r *http.Request, s *sampler, m *wolManager, paths appPaths) {
	if m == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "WOL 未初始化"})
		return
	}
	switch r.URL.Path {
	case "/api/wol":
		requireGET(w, r, func() {
			writeJSON(w, http.StatusOK, m.response(s, paths))
		})
	case "/api/wol/devices":
		switch r.Method {
		case http.MethodPost:
			var input wolDeviceInput
			if !decodeWOLBody(w, r, &input) {
				return
			}
			created, err := m.addDevice(input.device(true))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "device": created})
		case http.MethodPut:
			var input wolDeviceInput
			if !decodeWOLBody(w, r, &input) {
				return
			}
			updated, err := m.updateDevice(input.device(true))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "device": updated})
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if id == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少设备 id"})
				return
			}
			if err := m.deleteDevice(id); err != nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
		default:
			methodNotAllowed(w, "POST, PUT, DELETE")
		}
	case "/api/wol/wake":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		var req struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			All  bool   `json:"all"`
		}
		if !decodeWOLBody(w, r, &req) {
			return
		}
		if req.All {
			results := m.wakeAll()
			sent, failed := 0, 0
			for _, item := range results {
				if item.OK {
					sent++
				} else {
					failed++
				}
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"ok": failed == 0 && sent > 0, "sent": sent, "failed": failed, "results": results,
				"message": fmt.Sprintf("已唤醒 %d 台，失败 %d 台", sent, failed),
			})
			return
		}
		var result wolWakeResult
		switch {
		case strings.TrimSpace(req.ID) != "":
			result = m.wakeDeviceByID(strings.TrimSpace(req.ID))
		case strings.TrimSpace(req.Name) != "":
			result = m.wakeByName(req.Name)
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "需要 id、name 或 all=true"})
			return
		}
		status := http.StatusOK
		if !result.OK {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]interface{}{"ok": result.OK, "result": result})
	case "/api/wol/settings":
		switch r.Method {
		case http.MethodGet:
			m.mu.Lock()
			settings := m.settings
			m.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]interface{}{"settings": settings})
		case http.MethodPost, http.MethodPut:
			var settings wolSettings
			if !decodeWOLBody(w, r, &settings) {
				return
			}
			clean, err := m.updateSettings(settings)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "settings": clean})
		default:
			methodNotAllowed(w, "GET, POST, PUT")
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

func decodeWOLBody(w http.ResponseWriter, r *http.Request, dst interface{}) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, wolRequestLimit+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取请求失败"})
		return false
	}
	if len(body) > wolRequestLimit {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体超过 64 KB"})
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败：" + err.Error()})
		return false
	}
	return true
}

func ipv4Broadcast(ipnet *net.IPNet) string {
	ip4 := ipnet.IP.To4()
	if ip4 == nil || len(ipnet.Mask) != 4 {
		return ""
	}
	b := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		b[i] = ip4[i] | ^ipnet.Mask[i]
	}
	return b.String()
}

func prefixLen(mask net.IPMask) int {
	ones, _ := mask.Size()
	return ones
}
