package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func TestWOLMagicPacket(t *testing.T) {
	packet, err := wolMagicPacket("aa-bb-cc-dd-ee-ff")
	if err != nil {
		t.Fatal(err)
	}
	if len(packet) != 102 {
		t.Fatalf("packet length=%d, want 102", len(packet))
	}
	for i := 0; i < 6; i++ {
		if packet[i] != 0xff {
			t.Fatalf("packet[%d]=%#x, want 0xff", i, packet[i])
		}
	}
	wantMAC := []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	for repeat := 0; repeat < 16; repeat++ {
		offset := 6 + repeat*6
		if !bytes.Equal(packet[offset:offset+6], wantMAC) {
			t.Fatalf("repeat %d MAC=%x, want %x", repeat, packet[offset:offset+6], wantMAC)
		}
	}
}

func TestNormalizeWOLMAC(t *testing.T) {
	got, err := normalizeWOLMAC("aa-bb-cc-dd-ee-01")
	if err != nil || got != "AA:BB:CC:DD:EE:01" {
		t.Fatalf("normalize=%q err=%v", got, err)
	}
	for _, bad := range []string{"", "AA:BB:CC:DD:EE", "GG:BB:CC:DD:EE:FF", "00:00:00:00:00:00"} {
		if _, err := normalizeWOLMAC(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestWOLManagerPersistsDevices(t *testing.T) {
	dir := t.TempDir()
	m := newWOLManager(dir)
	created, err := m.addDevice(wolDevice{
		Name: "书房 NAS", MAC: "AA:BB:CC:DD:EE:01", Topic: "nas001", Broadcast: "192.168.31.255", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Port != 9 || !created.Enabled {
		t.Fatalf("unexpected created device: %+v", created)
	}
	if _, err := m.addDevice(wolDevice{Name: "书房 NAS", MAC: "AA:BB:CC:DD:EE:02"}); err == nil {
		t.Fatal("duplicate name should fail")
	}

	reloaded := newWOLManager(dir)
	if len(reloaded.devices) != 1 {
		t.Fatalf("reloaded devices=%d", len(reloaded.devices))
	}
	if reloaded.devices[0].Name != "书房 NAS" || reloaded.devices[0].Topic != "nas001" {
		t.Fatalf("unexpected reloaded device: %+v", reloaded.devices[0])
	}
	updated := reloaded.devices[0]
	updated.Name = "客厅主机"
	updated.Enabled = false
	if _, err := reloaded.updateDevice(updated); err != nil {
		t.Fatal(err)
	}
	if err := reloaded.deleteDevice(updated.ID); err != nil {
		t.Fatal(err)
	}
	if len(reloaded.devices) != 0 {
		t.Fatalf("devices after delete=%d", len(reloaded.devices))
	}
}

func TestWOLSettingsValidation(t *testing.T) {
	m := newWOLManager(t.TempDir())
	_, err := m.updateSettings(wolSettings{
		Interface: "br-lan", Port: 9, BemfaEnabled: true, BemfaUID: "not-a-key",
		BemfaServer: "bemfa.com", BemfaPort: 8344,
	})
	if err == nil {
		t.Fatal("invalid bemfa key should fail")
	}
	settings, err := m.updateSettings(wolSettings{
		Interface: "br-lan", Port: 9, BemfaEnabled: true,
		BemfaUID: "0123456789abcdef0123456789abcdef", BemfaServer: "bemfa.com", BemfaPort: 8344,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !settings.BemfaEnabled || settings.BemfaUID == "" {
		t.Fatalf("unexpected settings: %+v", settings)
	}
}

func TestWOLWakeToLoopback(t *testing.T) {
	m := newWOLManager(t.TempDir())
	dev, err := m.addDevice(wolDevice{
		Name: "测试设备", MAC: "AA:BB:CC:DD:EE:03", Broadcast: "127.0.0.1", Port: 40001, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	result := m.wakeDeviceByID(dev.ID)
	if !result.OK || result.Sent == 0 {
		t.Fatalf("wake failed: %+v", result)
	}
	if result.Targets[0] != "127.0.0.1" {
		t.Fatalf("unexpected targets: %v", result.Targets)
	}
	if len(m.devices) != 1 || m.devices[0].LastResult != "success" || m.devices[0].LastWake == 0 {
		t.Fatalf("wake record not updated: %+v", m.devices)
	}
}

func TestWOLAPI(t *testing.T) {
	handler, _, _ := opsTestHandler(t)

	body := []byte(`{"name":"客厅主机","mac":"AA:BB:CC:DD:EE:04","broadcast":"127.0.0.1","port":40002,"topic":"pc001","enabled":true}`)
	rec := opsRequest(handler, http.MethodPost, "/api/wol/devices", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Device wolDevice `json:"device"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Device.ID == "" {
		t.Fatalf("missing device id: %s", rec.Body.String())
	}

	rec = opsRequest(handler, http.MethodGet, "/api/wol", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Devices []wolDevice `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Devices) != 1 {
		t.Fatalf("devices=%d", len(listed.Devices))
	}

	wakeBody, _ := json.Marshal(map[string]string{"id": created.Device.ID})
	rec = opsRequest(handler, http.MethodPost, "/api/wol/wake", wakeBody)
	if rec.Code != http.StatusOK || !stringsContains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("wake status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = opsRequest(handler, http.MethodDelete, "/api/wol/devices?id="+created.Device.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = opsRequest(handler, http.MethodGet, "/api/wol", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list after delete status=%d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Devices) != 0 {
		t.Fatalf("devices after delete=%d", len(listed.Devices))
	}
}

func stringsContains(value, needle string) bool {
	return bytes.Contains([]byte(value), []byte(needle))
}
