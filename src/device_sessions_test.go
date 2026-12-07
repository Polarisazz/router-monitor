package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestEnrichWiFiClientsFromInterface(t *testing.T) {
	clients := []WiFiClient{
		{Interface: "wl1", MAC: "aa:bb:cc:dd:ee:01"},
		{Interface: "wl0", MAC: "aa:bb:cc:dd:ee:02"},
		{Interface: "wl0", MAC: "aa:bb:cc:dd:ee:03", Channel: 40},
	}
	enrichWiFiClients(clients,
		map[string]string{"wl1": "2.4G", "wl0": "5G"},
		map[string]int{"wl1": 7, "wl0": 40})
	if clients[0].Band != "2.4G" || clients[0].Channel != 7 {
		t.Fatalf("wl1 client=%+v", clients[0])
	}
	if clients[1].Band != "5G" || clients[1].Channel != 40 {
		t.Fatalf("wl0 client=%+v", clients[1])
	}
	if clients[2].Band != "5G" || clients[2].Channel != 40 {
		t.Fatalf("channel-only client=%+v", clients[2])
	}
}

func TestTrackDeviceSessionsTransitions(t *testing.T) {
	s := newSampler(false, time.Second)
	base := time.Unix(1760000000, 0)
	mac := "aa:bb:cc:dd:ee:50"
	onlineDevice := DeviceSummary{
		Available: true,
		Devices: []Device{{
			IP: "192.168.31.50", MAC: mac, Scope: "lan", Sources: []string{"arp"},
		}},
	}
	wifi := WiFiInfo{Clients: []WiFiClient{{
		MAC: mac, ConnectedSeconds: 120,
	}}}

	out := s.trackDeviceSessions(onlineDevice, wifi, base)
	device := out.Devices[0]
	if !device.Online || device.OnlineSince != base.Unix()-120 ||
		device.FirstSeen != base.Unix()-120 {
		t.Fatalf("first online session=%+v", device)
	}

	offlineDevice := DeviceSummary{
		Available: true,
		Devices: []Device{{
			IP: "192.168.31.50", MAC: mac, Scope: "lan", Sources: []string{"dhcp"},
		}},
	}
	out = s.trackDeviceSessions(offlineDevice, WiFiInfo{}, base.Add(10*time.Second))
	device = out.Devices[0]
	if device.Online || device.OfflineSince != base.Unix() {
		t.Fatalf("offline transition=%+v", device)
	}

	wifi = WiFiInfo{Clients: []WiFiClient{{
		MAC: mac, ConnectedSeconds: 5,
	}}}
	out = s.trackDeviceSessions(onlineDevice, wifi, base.Add(100*time.Second))
	device = out.Devices[0]
	if !device.Online || device.OnlineSince != base.Unix()+95 || device.OfflineSince != 0 {
		t.Fatalf("reconnect session=%+v", device)
	}
}

func TestDeviceSessionsPersist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "device-sessions.json")
	mac := "aa:bb:cc:dd:ee:60"
	base := time.Unix(1760000100, 0)
	onlineDevice := DeviceSummary{
		Available: true,
		Devices: []Device{{
			IP: "192.168.31.60", MAC: mac, Scope: "lan", Sources: []string{"arp"},
		}},
	}

	first := newSampler(false, time.Second)
	first.setDeviceSessionFile(path)
	first.trackDeviceSessions(onlineDevice, WiFiInfo{}, base)

	reloaded := newSampler(false, time.Second)
	reloaded.setDeviceSessionFile(path)
	offlineDevice := DeviceSummary{
		Available: true,
		Devices: []Device{{
			IP: "192.168.31.60", MAC: mac, Scope: "lan", Sources: []string{"dhcp"},
		}},
	}
	out := reloaded.trackDeviceSessions(offlineDevice, WiFiInfo{}, base.Add(10*time.Second))
	device := out.Devices[0]
	if device.OnlineSince != base.Unix() || device.OfflineSince != base.Unix() {
		t.Fatalf("persisted session=%+v", device)
	}
}
