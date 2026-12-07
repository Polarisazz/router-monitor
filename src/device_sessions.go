package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const deviceSessionRetention = 7 * 24 * time.Hour

type deviceSession struct {
	Key          string `json:"key"`
	MAC          string `json:"mac,omitempty"`
	IP           string `json:"ip,omitempty"`
	Hostname     string `json:"hostname,omitempty"`
	Online       bool   `json:"online"`
	FirstSeen    int64  `json:"first_seen,omitempty"`
	OnlineSince  int64  `json:"online_since,omitempty"`
	OfflineSince int64  `json:"offline_since,omitempty"`
	LastOnline   int64  `json:"last_online,omitempty"`
	LastOffline  int64  `json:"last_offline,omitempty"`
}

type deviceSessionFile struct {
	Devices map[string]deviceSession `json:"devices"`
}

func deviceSessionFileName(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "device-sessions.json")
}

func (s *sampler) setDeviceSessionFile(path string) {
	if path == "" || s.demo {
		return
	}
	s.sessionMu.Lock()
	s.deviceSessionFile = path
	s.sessionMu.Unlock()
	s.loadDeviceSessions()
}

func (s *sampler) loadDeviceSessions() {
	s.sessionMu.Lock()
	path := s.deviceSessionFile
	s.sessionMu.Unlock()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var stored deviceSessionFile
	if err := json.Unmarshal(data, &stored); err != nil {
		logLine("设备会话文件损坏，已忽略：%v", err)
		return
	}
	cutoff := time.Now().Add(-deviceSessionRetention).Unix()
	sessions := map[string]*deviceSession{}
	for key, item := range stored.Devices {
		if key == "" {
			continue
		}
		if !item.Online && item.FirstSeen < cutoff &&
			item.LastOnline < cutoff && item.LastOffline < cutoff {
			continue
		}
		copy := item
		copy.Key = key
		sessions[key] = &copy
	}
	s.sessionMu.Lock()
	s.deviceSessions = sessions
	s.sessionMu.Unlock()
}

func (s *sampler) trackDeviceSessions(devices DeviceSummary, wifi WiFiInfo, now time.Time) DeviceSummary {
	if s.demo || !devices.Available {
		return devices
	}
	devices.Devices = append([]Device(nil), devices.Devices...)
	nowUnix := now.Unix()
	wifiByMAC := map[string]WiFiClient{}
	for _, client := range wifi.Clients {
		mac := strings.ToLower(client.MAC)
		if mac != "" {
			wifiByMAC[mac] = client
		}
	}

	s.sessionMu.Lock()
	if s.deviceSessions == nil {
		s.deviceSessions = map[string]*deviceSession{}
	}
	seen := map[string]bool{}
	changed := false
	for i := range devices.Devices {
		device := &devices.Devices[i]
		if !strings.EqualFold(device.Scope, "lan") {
			continue
		}
		key := deviceSessionKey(*device)
		if key == "" {
			continue
		}
		seen[key] = true
		session := s.deviceSessions[key]
		if session == nil {
			session = &deviceSession{Key: key, FirstSeen: nowUnix}
			s.deviceSessions[key] = session
			changed = true
		}
		if device.MAC != "" && session.MAC != device.MAC {
			session.MAC = device.MAC
			changed = true
		}
		if device.IP != "" && session.IP != device.IP {
			session.IP = device.IP
			changed = true
		}
		if device.Hostname != "" && session.Hostname != device.Hostname {
			session.Hostname = device.Hostname
			changed = true
		}

		client, hasWiFi := wifiByMAC[strings.ToLower(device.MAC)]
		online := hasWiFi || hasSource(device.Sources, "arp")
		if online {
			if !session.Online {
				start := nowUnix
				if hasWiFi {
					start = wifiSessionStart(client, nowUnix, session.LastOffline)
				}
				if session.FirstSeen == 0 || start < session.FirstSeen {
					session.FirstSeen = start
				}
				session.Online = true
				session.OnlineSince = start
				session.OfflineSince = 0
				changed = true
			}
			session.LastOnline = nowUnix
		} else if session.Online {
			offlineAt := session.LastOnline
			if offlineAt <= 0 {
				offlineAt = nowUnix
			}
			session.Online = false
			session.OfflineSince = offlineAt
			session.LastOffline = offlineAt
			changed = true
		}
		device.Online = session.Online
		device.FirstSeen = session.FirstSeen
		device.OnlineSince = session.OnlineSince
		device.OfflineSince = session.OfflineSince
		device.LastOnline = session.LastOnline
		device.LastOffline = session.LastOffline
	}

	for key, session := range s.deviceSessions {
		if seen[key] || !session.Online {
			continue
		}
		if nowUnix-session.LastOnline <= 300 {
			continue
		}
		offlineAt := session.LastOnline
		if offlineAt <= 0 {
			offlineAt = nowUnix
		}
		session.Online = false
		session.OfflineSince = offlineAt
		session.LastOffline = offlineAt
		changed = true
	}

	path := s.deviceSessionFile
	var store deviceSessionFile
	if changed {
		store.Devices = make(map[string]deviceSession, len(s.deviceSessions))
		for key, session := range s.deviceSessions {
			store.Devices[key] = *session
		}
	}
	s.sessionMu.Unlock()

	if changed {
		s.saveDeviceSessions(path, store)
	}
	return devices
}

func deviceSessionKey(device Device) string {
	if mac := strings.ToLower(strings.TrimSpace(device.MAC)); mac != "" {
		return mac
	}
	if ip := strings.TrimSpace(device.IP); ip != "" {
		return "ip:" + ip
	}
	return ""
}

func wifiSessionStart(client WiFiClient, now int64, lastOffline int64) int64 {
	seconds := int64(client.ConnectedSeconds)
	if seconds <= 0 || seconds > int64((365*24*time.Hour)/time.Second) {
		return now
	}
	start := now - seconds
	if start < lastOffline {
		start = lastOffline
	}
	if start > now {
		return now
	}
	return start
}

func hasSource(sources []string, name string) bool {
	for _, source := range sources {
		if source == name {
			return true
		}
	}
	return false
}

func (s *sampler) saveDeviceSessions(path string, store deviceSessionFile) {
	if path == "" {
		return
	}
	data, err := json.Marshal(store)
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
