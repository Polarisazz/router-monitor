package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxDeviceNameRunes = 64

type deviceNameFile struct {
	Names map[string]string `json:"names"`
}

func deviceNameFileName(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "device-names.json")
}

func (s *sampler) setDeviceNameFile(path string) {
	if path == "" || s.demo {
		return
	}
	s.deviceNamesMu.Lock()
	s.deviceNameFile = path
	s.deviceNamesMu.Unlock()
	s.loadDeviceNames()
}

func (s *sampler) loadDeviceNames() {
	s.deviceNamesMu.Lock()
	path := s.deviceNameFile
	s.deviceNamesMu.Unlock()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var stored deviceNameFile
	if err := json.Unmarshal(data, &stored); err != nil {
		logLine("设备主机名文件损坏，已忽略：%v", err)
		return
	}
	names := map[string]string{}
	for rawKey, rawValue := range stored.Names {
		key := canonicalDeviceNameKey(rawKey)
		value, err := cleanManualDeviceName(rawValue)
		if key == "" || err != nil || value == "" {
			continue
		}
		names[key] = value
	}
	s.deviceNamesMu.Lock()
	s.deviceNames = names
	s.deviceNamesMu.Unlock()
}

func cleanManualDeviceName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", nil
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxDeviceNameRunes {
		return "", fmt.Errorf("主机名不能超过 %d 个字符", maxDeviceNameRunes)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("主机名不能包含控制字符")
		}
	}
	return name, nil
}

func cleanDeviceMAC(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	mac, err := net.ParseMAC(raw)
	if err != nil {
		return "", fmt.Errorf("MAC 地址不合法")
	}
	return strings.ToLower(mac.String()), nil
}

func cleanDeviceIP(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return "", fmt.Errorf("IP 地址不合法")
	}
	return ip.String(), nil
}

func canonicalDeviceNameKey(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(raw, "ip:") {
		ip, err := cleanDeviceIP(strings.TrimPrefix(raw, "ip:"))
		if err != nil || ip == "" {
			return ""
		}
		return "ip:" + ip
	}
	mac, err := cleanDeviceMAC(raw)
	if err != nil {
		return ""
	}
	return mac
}

func manualDeviceNameKey(mac, ip string) string {
	mac = strings.ToLower(strings.TrimSpace(mac))
	if mac != "" {
		return mac
	}
	ip = strings.TrimSpace(ip)
	if ip != "" {
		return "ip:" + ip
	}
	return ""
}

func (s *sampler) setDeviceName(mac, ip, name string) error {
	key := manualDeviceNameKey(mac, ip)
	if key == "" {
		return fmt.Errorf("缺少设备 MAC 或 IP")
	}
	ipKey := manualDeviceNameKey("", ip)

	s.deviceNamesMu.Lock()
	defer s.deviceNamesMu.Unlock()
	next := make(map[string]string, len(s.deviceNames)+1)
	for existingKey, existingName := range s.deviceNames {
		next[existingKey] = existingName
	}
	if name == "" {
		delete(next, key)
		if ipKey != "" {
			delete(next, ipKey)
		}
	} else {
		next[key] = name
		if !strings.HasPrefix(key, "ip:") && ipKey != "" && ipKey != key {
			delete(next, ipKey)
		}
	}
	if s.deviceNameFile != "" && !s.demo {
		if err := s.saveDeviceNamesLocked(next); err != nil {
			return err
		}
	}
	s.deviceNames = next
	return nil
}

func (s *sampler) saveDeviceNamesLocked(names map[string]string) error {
	data, err := json.Marshal(deviceNameFile{Names: names})
	if err != nil {
		return err
	}
	return writeFileAtomic(s.deviceNameFile, data, 0o644)
}

func (s *sampler) applyDeviceNames(summary DeviceSummary) DeviceSummary {
	s.deviceNamesMu.Lock()
	names := make(map[string]string, len(s.deviceNames))
	for key, name := range s.deviceNames {
		names[key] = name
	}
	s.deviceNamesMu.Unlock()

	if len(names) == 0 && len(summary.Devices) == 0 && len(summary.Top) == 0 {
		return summary
	}
	apply := func(list []Device) []Device {
		if len(list) == 0 {
			return list
		}
		out := append([]Device(nil), list...)
		for i := range out {
			out[i].ManualHostname = manualDeviceNameFor(out[i], names)
		}
		return out
	}
	summary.Devices = apply(summary.Devices)
	summary.Top = apply(summary.Top)
	return summary
}

func manualDeviceNameFor(device Device, names map[string]string) string {
	if key := manualDeviceNameKey(device.MAC, ""); key != "" {
		if name := names[key]; name != "" {
			return name
		}
	}
	if key := manualDeviceNameKey("", device.IP); key != "" {
		return names[key]
	}
	return ""
}
