package main

import (
	"encoding/binary"
	"net"
	"testing"
)

func encodeTestDNSName(name string) []byte {
	out := make([]byte, 0, len(name)+2)
	start := 0
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '.' {
			continue
		}
		if i > start {
			out = append(out, byte(i-start))
			out = append(out, name[start:i]...)
		}
		start = i + 1
	}
	return append(out, 0)
}

func appendTestDNSRecord(packet []byte, owner []byte, recordType uint16, ttl uint32, data []byte) []byte {
	packet = append(packet, owner...)
	var fixed [10]byte
	binary.BigEndian.PutUint16(fixed[0:2], recordType)
	binary.BigEndian.PutUint16(fixed[2:4], 1)
	binary.BigEndian.PutUint32(fixed[4:8], ttl)
	binary.BigEndian.PutUint16(fixed[8:10], uint16(len(data)))
	packet = append(packet, fixed[:]...)
	return append(packet, data...)
}

func encodeTestTXT(values ...string) []byte {
	var out []byte
	for _, value := range values {
		out = append(out, byte(len(value)))
		out = append(out, value...)
	}
	return out
}

func TestParseMDNSResponseExtractsMiIOModel(t *testing.T) {
	instance := "cuco-plug-v3_miio1234._miio._udp.local"
	packet := make([]byte, 12)
	binary.BigEndian.PutUint16(packet[2:4], 0x8400)
	binary.BigEndian.PutUint16(packet[4:6], 1)
	binary.BigEndian.PutUint16(packet[6:8], 3)
	packet = append(packet, encodeTestDNSName("_miio._udp.local")...)
	packet = append(packet, 0, 12, 0, 1)
	packet = appendTestDNSRecord(packet, []byte{0xc0, 0x0c}, 12, 120, encodeTestDNSName(instance))
	packet = appendTestDNSRecord(packet, encodeTestDNSName(instance), 16, 120,
		encodeTestTXT("mac=aa:bb:cc:dd:ee:01"))
	packet = appendTestDNSRecord(packet, encodeTestDNSName("cuco-plug-v3.local"), 1, 120,
		[]byte{192, 168, 31, 54})

	got := parseMDNSResponse(packet, net.ParseIP("192.168.31.1"))
	if len(got) != 1 {
		t.Fatalf("observations=%d, want 1: %+v", len(got), got)
	}
	observation := got[0]
	if observation.IP != "192.168.31.54" || observation.MAC != "aa:bb:cc:dd:ee:01" ||
		observation.Model != "米家智能插座3" || observation.ModelID != "cuco.plug.v3" ||
		observation.Source != modelSourceMDNS {
		t.Fatalf("unexpected observation: %+v", observation)
	}
}

func TestParseMDNSResponsePrefersTXTModel(t *testing.T) {
	instance := "some-device_miioabcd._miio._udp.local"
	packet := make([]byte, 12)
	binary.BigEndian.PutUint16(packet[2:4], 0x8400)
	binary.BigEndian.PutUint16(packet[6:8], 2)
	packet = appendTestDNSRecord(packet, encodeTestDNSName("_miio._udp.local"), 12, 120,
		encodeTestDNSName("yeelink-light-color1_miio1234._miio._udp.local"))
	packet = appendTestDNSRecord(packet, encodeTestDNSName(instance), 16, 120,
		encodeTestTXT("model=yeelink.light.color1", "mac=aa:bb:cc:dd:ee:02"))

	got := parseMDNSResponse(packet, net.ParseIP("192.168.31.60"))
	if len(got) != 1 || got[0].ModelID != "yeelink.light.color1" || got[0].IP != "192.168.31.60" {
		t.Fatalf("unexpected observations: %+v", got)
	}
}

func TestModelFromHostname(t *testing.T) {
	tests := []struct {
		hostname string
		model    string
		modelID  string
	}{
		{"MiAiSoundbox-LX06", "小爱音箱Pro", "xiaomi.wifispeaker.lx06"},
		{"chuangmi_camera_039a01_mibt6E94", "小米智能摄像机2 云台版", "chuangmi.camera.039a01"},
		{"cuco-plug-v3_mibt6E94", "米家智能插座3", "cuco.plug.v3"},
		{"Xiaomi-15", "Xiaomi 15", ""},
		{"Xiaomi-15-Pro", "Xiaomi 15 Pro", ""},
		{"Mi-11-Ultra", "Xiaomi 11 Ultra", ""},
		{"MIX4", "Xiaomi MIX 4", ""},
		{"Redmi-K30-Ultra", "Redmi K30 Ultra", ""},
		{"POCO-F3", "POCO F3", ""},
		{"Y7000p2021", "拯救者 Y7000P 2021", ""},
	}
	for _, test := range tests {
		model, modelID, ok := modelFromHostname(test.hostname)
		if !ok || model != test.model || modelID != test.modelID {
			t.Errorf("modelFromHostname(%q)=(%q,%q,%v), want (%q,%q,true)",
				test.hostname, model, modelID, ok, test.model, test.modelID)
		}
	}
	for _, hostname := range []string{"DESKTOP-LD9DNJB", "Desktop-Z", "Redmi-Router", "Android_1234", ""} {
		if model, modelID, ok := modelFromHostname(hostname); ok {
			t.Errorf("modelFromHostname(%q) unexpectedly returned (%q,%q)", hostname, model, modelID)
		}
	}
}

func TestApplyDeviceModelsPrefersMDNSAndKeepsHostnameFallback(t *testing.T) {
	summary := DeviceSummary{Devices: []Device{
		{IP: "192.168.31.54", MAC: "aa:bb:cc:dd:ee:54", Hostname: "cuco-plug-v3"},
		{IP: "192.168.31.60", MAC: "aa:bb:cc:dd:ee:60", Hostname: "Xiaomi-15"},
	}}
	byIP := map[string]deviceModelRecord{
		"192.168.31.54": {Model: "mDNS model", ModelID: "example.mdns", Source: modelSourceMDNS},
		"192.168.31.60": {Model: "stale model", ModelID: "example.stale", Source: modelSourceMDNS,
			MAC: "11:22:33:44:55:66"},
	}
	byMAC := map[string]deviceModelRecord{
		"aa:bb:cc:dd:ee:54": {Model: "hostname model", Source: modelSourceHostname},
	}
	applyDeviceModels(&summary, byIP, byMAC)

	if summary.Devices[0].Model != "mDNS model" || summary.Devices[0].ModelSource != modelSourceMDNS {
		t.Fatalf("mDNS model should win: %+v", summary.Devices[0])
	}
	if summary.Devices[1].Model != "Xiaomi 15" || summary.Devices[1].ModelSource != modelSourceHostname {
		t.Fatalf("mismatched IP cache should fall back to hostname: %+v", summary.Devices[1])
	}
}
