package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(".", ".test-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestTokenOK(t *testing.T) {
	special := "a b&中?=:,"
	cases := []struct {
		name  string
		token string
		query string
		want  bool
	}{
		{"no token configured", "", "", true},
		{"valid", "secret", "token=secret", true},
		{"valid with other params", "secret", "x=1&token=secret", true},
		{"special characters", special, url.Values{"token": {special}}.Encode(), true},
		{"wrong", "secret", "token=other", false},
		{"missing", "secret", "", false},
		{"invalid escape", "secret", "token=%zz", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenOK(tc.token, tc.query); got != tc.want {
				t.Fatalf("tokenOK(%q, %q)=%v, want %v", tc.token, tc.query, got, tc.want)
			}
		})
	}
}

func TestCounterDelta(t *testing.T) {
	if got := counterDelta(120, 100); got != 20 {
		t.Fatalf("normal delta=%d, want 20", got)
	}
	if got := counterDelta(5, 100); got != 0 {
		t.Fatalf("reset delta=%d, want 0", got)
	}
	if got := counterDelta(0, 0); got != 0 {
		t.Fatalf("zero delta=%d, want 0", got)
	}
}

func TestLoadConfig(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "config.json")
	data := `{
	  "bind": "127.0.0.1",
	  "port": 9123,
	  "token": "中文,口令:=&",
	  "interval": 2.5,
	  "web_dir": "ui",
	  "demo": true
	}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Bind != "127.0.0.1" || cfg.Port != 9123 || cfg.Token != "中文,口令:=&" ||
		cfg.Interval != 2.5 || cfg.WebDir != "ui" || !cfg.Demo {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadConfigRejectsInvalidJSON(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"port":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(path); err == nil {
		t.Fatal("invalid JSON was accepted")
	}
}

func TestDemoSnapshot(t *testing.T) {
	s := newSampler(true, time.Second)
	s.sampleOnce()
	snap := s.snapshot()
	if snap.Version != version || !snap.Demo {
		t.Fatalf("unexpected snapshot metadata: version=%q demo=%v", snap.Version, snap.Demo)
	}
	if snap.CPU.Count != 4 || len(snap.CPU.PerCore) != 4 {
		t.Fatalf("unexpected cpu: %+v", snap.CPU)
	}
	if snap.Network.WAN != "wan" || snap.Network.PrimaryScope != "wan" {
		t.Fatalf("unexpected primary network scope: %+v", snap.Network)
	}
	if len(snap.Network.Interfaces) < 3 {
		t.Fatalf("interface details missing: %+v", snap.Network.Interfaces)
	}
	firstIface := snap.Network.Interfaces[0]
	if firstIface.Kind != "wan" || firstIface.State != "up" || firstIface.SpeedMbps == 0 || firstIface.MAC == "" {
		t.Fatalf("interface link metadata missing: %+v", firstIface)
	}
	if snap.Network.WANState != "up" || snap.Network.ConntrackMax == 0 {
		t.Fatalf("wan/conntrack metadata missing: %+v", snap.Network)
	}
	if len(snap.History.CPU) != 1 || len(snap.History.Mem) != 1 || len(snap.History.Net) != 1 {
		t.Fatalf("unexpected initial history sizes: %+v", snap.History)
	}
	if snap.System.Runtime == "" || snap.System.Arch == "" {
		t.Fatalf("runtime metadata missing: %+v", snap.System)
	}
}

func TestHTTPAPI(t *testing.T) {
	dir := testDir(t)
	index := []byte("<!doctype html><title>router-monitor</title>")
	if err := os.WriteFile(filepath.Join(dir, "index.html"), index, 0o600); err != nil {
		t.Fatal(err)
	}
	const accessToken = "a b&中?=:,"
	s := newSampler(true, time.Second)
	s.sampleOnce()
	handler := makeMux(s, dir, accessToken)

	t.Run("index and headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d", rec.Code)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Fatalf("X-Frame-Options=%q", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control=%q", got)
		}
		if !strings.Contains(rec.Body.String(), "router-monitor") {
			t.Fatalf("unexpected body: %s", rec.Body.String())
		}
	})

	t.Run("health", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("method not allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/stats", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status=%d", rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
			t.Fatalf("Allow=%q", got)
		}
	})

	t.Run("unauthorized", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d", rec.Code)
		}
	})

	t.Run("authorized and details", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
		req.Header.Set("X-Router-Monitor-Token", url.QueryEscape(accessToken))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var snap Snapshot
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
			t.Fatal(err)
		}
		if snap.Version != version || len(snap.Network.Interfaces) == 0 {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}
		var raw map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
		net := raw["network"].(map[string]interface{})
		first := net["interfaces"].([]interface{})[0].(map[string]interface{})
		if _, ok := first["rx_packets"]; !ok {
			t.Fatalf("rx_packets missing: %v", first)
		}
		if _, ok := first["state"]; !ok {
			t.Fatalf("link state missing: %v", first)
		}
		if _, ok := first["speed_mbps"]; !ok {
			t.Fatalf("link speed missing: %v", first)
		}
	})

	t.Run("bearer and query compatibility", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
		req.Header.Set("Authorization", "Bearer "+url.QueryEscape(accessToken))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("bearer status=%d", rec.Code)
		}
		target := "/api/stats?" + url.Values{"token": {accessToken}}.Encode()
		req = httptest.NewRequest(http.MethodGet, target, nil)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("query status=%d", rec.Code)
		}
	})

	t.Run("HEAD", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodHead, "/api/stats", nil)
		req.Header.Set("X-Router-Monitor-Token", url.QueryEscape(accessToken))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d", rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("HEAD returned body: %q", rec.Body.String())
		}
	})

	t.Run("not found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/missing", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status=%d", rec.Code)
		}
		body, _ := io.ReadAll(rec.Body)
		if !strings.Contains(string(body), "not found") {
			t.Fatalf("body=%s", body)
		}
	})
}
