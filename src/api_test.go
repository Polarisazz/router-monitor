package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func opsTestHandler(t *testing.T) (http.Handler, appPaths, string) {
	t.Helper()
	dir := testDir(t)
	webDir := filepath.Join(dir, "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html><title>ops</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	cfgText := `{
	  "bind": "127.0.0.1",
	  "port": 8091,
	  "token": "ops-secret",
	  "interval": 1,
	  "telegram_token": "telegram-secret",
	  "telegram_chat_id": "123456",
	  "ntfy_url": "https://ntfy.example/secret-topic",
	  "webhook_url": "https://hooks.example/secret-path"
	}`
	if err := os.WriteFile(cfgPath, []byte(cfgText), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "monitor.log")
	logText := "token=ops-secret telegram=telegram-secret chat=123456 ntfy=https://ntfy.example/secret-topic webhook=https://hooks.example/secret-path\n" +
		"normal line\n"
	if err := os.WriteFile(logPath, []byte(logText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "backups", "20261202-120000-1.4.7-to-1.5.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backups", "20261202-120000-1.4.7-to-1.5.0", "router-monitor"), []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backups", "20261202-120000-1.4.7-to-1.5.0", "VERSION"), []byte("1.4.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "backups", "invalid-backup"), 0o700); err != nil {
		t.Fatal(err)
	}
	history := `{"time":1760000000,"from":"1.4.7","to":"1.5.0","result":"success","note":"test"}
{"time":1760000100,"from":"1.5.0","to":"1.4.7","result":"success","note":"rollback"}
`
	if err := os.WriteFile(filepath.Join(dir, "update-history.jsonl"), []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := appPaths{
		ConfigPath:   cfgPath,
		DataDir:      dir,
		LogFile:      logPath,
		UpdateScript: filepath.Join(dir, "update.sh"),
		StartScript:  filepath.Join(dir, "start.sh"),
	}
	s := newSampler(true, time.Second)
	s.sampleOnce()
	return makeMuxWithOptions(s, webDir, "ops-secret", paths), paths, dir
}

func opsRequest(handler http.Handler, method, target string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.Header.Set("X-Router-Monitor-Token", url.QueryEscape("ops-secret"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestOpsAPIsRequireToken(t *testing.T) {
	handler, _, _ := opsTestHandler(t)
	for _, target := range []string{
		"/api/history", "/api/history.csv", "/api/traffic", "/api/logs", "/api/diagnostics",
		"/api/config/export", "/api/updates", "/api/update/check",
		"/api/update/apply", "/api/update/rollback",
		"/api/device/name",
		"/api/wol", "/api/wol/devices", "/api/wol/wake", "/api/wol/settings",
	} {
		method := http.MethodGet
		if target == "/api/update/rollback" || target == "/api/update/apply" ||
			target == "/api/config/import" || target == "/api/device/name" {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, target, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status=%d, want 401", target, rec.Code)
		}
	}
}

func TestHistoryAPIs(t *testing.T) {
	handler, _, _ := opsTestHandler(t)

	rec := opsRequest(handler, http.MethodGet, "/api/history?range=24h", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("history status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Range  string         `json:"range"`
		Points []HistoryPoint `json:"points"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Range != "24h" || payload.Points == nil {
		t.Fatalf("unexpected history payload: %+v", payload)
	}

	rec = opsRequest(handler, http.MethodGet, "/api/history.csv?range=1h", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "cpu_percent") {
		t.Fatalf("csv status=%d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "router-monitor-history.csv") {
		t.Fatalf("Content-Disposition=%q", got)
	}
}

func TestLogsAndDiagnosticsRedactSecrets(t *testing.T) {
	handler, _, _ := opsTestHandler(t)

	rec := opsRequest(handler, http.MethodGet, "/api/logs?tail=50", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("logs status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, secret := range []string{
		"ops-secret", "telegram-secret", "123456",
		"https://ntfy.example/secret-topic", "https://hooks.example/secret-path",
	} {
		if strings.Contains(body, secret) {
			t.Fatalf("logs leaked %q: %s", secret, body)
		}
	}
	if !strings.Contains(body, "***") {
		t.Fatalf("logs were not redacted: %s", body)
	}

	rec = opsRequest(handler, http.MethodGet, "/api/diagnostics", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diagnostics status=%d body=%s", rec.Code, rec.Body.String())
	}
	body = rec.Body.String()
	for _, secret := range []string{
		"ops-secret", "telegram-secret", "123456",
		"https://ntfy.example/secret-topic", "https://hooks.example/secret-path",
	} {
		if strings.Contains(body, secret) {
			t.Fatalf("diagnostics leaked %q: %s", secret, body)
		}
	}
	var diag map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &diag); err != nil {
		t.Fatal(err)
	}
	if diag["version"] != version {
		t.Fatalf("version=%v", diag["version"])
	}
	cfgMap, ok := diag["config"].(map[string]interface{})
	if !ok || cfgMap["token_set"] != true || cfgMap["telegram_set"] != true {
		t.Fatalf("safe config missing: %#v", diag["config"])
	}
}

func TestConfigExportAndImport(t *testing.T) {
	handler, paths, _ := opsTestHandler(t)

	rec := opsRequest(handler, http.MethodGet, "/api/config/export", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"token": "ops-secret"`) {
		t.Fatalf("export status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "router-monitor-config.json") {
		t.Fatalf("Content-Disposition=%q", got)
	}

	newConfig := `{
	  "bind": "0.0.0.0",
	  "port": 8092,
	  "token": "new-secret",
	  "interval": 2,
	  "data_dir": "/data/router-monitor",
	  "probe_target": "223.5.5.5:443",
	  "probe_dns_name": "www.baidu.com",
	  "probe_interval_seconds": 30,
	  "alert_temp_c": 80,
	  "alert_disk_percent": 88,
	  "alert_conntrack_percent": 85
	}`
	rec = opsRequest(handler, http.MethodPost, "/api/config/import", []byte(newConfig))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"restart_required":true`) {
		t.Fatalf("import status=%d body=%s", rec.Code, rec.Body.String())
	}
	data, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"token": "new-secret"`) || !strings.Contains(string(data), `"port": 8092`) {
		t.Fatalf("config was not written: %s", data)
	}

	before := string(data)
	rec = opsRequest(handler, http.MethodPost, "/api/config/import", []byte(`{"port":0}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid import status=%d body=%s", rec.Code, rec.Body.String())
	}
	after, _ := os.ReadFile(paths.ConfigPath)
	if string(after) != before {
		t.Fatalf("invalid import changed config")
	}
}

func TestUpdatesAPIAndRollbackValidation(t *testing.T) {
	handler, _, _ := opsTestHandler(t)

	rec := opsRequest(handler, http.MethodGet, "/api/updates", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("updates status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Current string         `json:"current"`
		History []UpdateRecord `json:"history"`
		Backups []string       `json:"backups"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Current != version || len(payload.History) != 2 {
		t.Fatalf("unexpected updates payload: %+v", payload)
	}
	if len(payload.Backups) != 1 || payload.Backups[0] != "20261202-120000-1.4.7-to-1.5.0" {
		t.Fatalf("unexpected backups: %+v", payload.Backups)
	}

	rec = opsRequest(handler, http.MethodPost, "/api/update/rollback?backup=..%2Fescape", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("path traversal status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = opsRequest(handler, http.MethodPost, "/api/update/rollback?backup=missing", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing backup status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = opsRequest(handler, http.MethodGet, "/api/update/rollback", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("rollback GET status=%d", rec.Code)
	}
}

func TestUpdateControlsValidateMethodsAndState(t *testing.T) {
	handler, paths, _ := opsTestHandler(t)

	rec := opsRequest(handler, http.MethodPost, "/api/update/check", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("check POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = opsRequest(handler, http.MethodGet, "/api/update/apply", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("apply GET status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = opsRequest(handler, http.MethodGet, "/api/update/check", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("check without updater status=%d body=%s", rec.Code, rec.Body.String())
	}

	if err := os.WriteFile(paths.UpdateScript, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec = opsRequest(handler, http.MethodPost, "/api/update/apply", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "请先检查更新") {
		t.Fatalf("apply before check status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestUpdateCheckOutputParser(t *testing.T) {
	output := "[router-monitor] 本机版本：1.5.3\n" +
		"[router-monitor] 更新源：https://example.invalid\n" +
		"[router-monitor] 远端版本：1.5.4\n" +
		"[router-monitor] 发现新版本：1.5.3 -> 1.5.4\n" +
		"[router-monitor] 执行更新：sh /data/router-monitor/update.sh\n"
	parsed := parseUpdateCheckOutput(output)
	if parsed.Current != "1.5.3" || parsed.Remote != "1.5.4" || !parsed.Available {
		t.Fatalf("unexpected parsed output: %+v", parsed)
	}
	if !strings.Contains(parsed.Message, "发现新版本") {
		t.Fatalf("message=%q", parsed.Message)
	}

	parsed = parseUpdateCheckOutput("[router-monitor] 本机版本：1.5.3\n" +
		"[router-monitor] 远端版本：1.5.3\n" +
		"[router-monitor] 已是最新版本，无需更新。\n")
	if parsed.Available || parsed.Remote != "1.5.3" || !strings.Contains(parsed.Message, "已是最新版本") {
		t.Fatalf("unexpected up-to-date parse: %+v", parsed)
	}

	if got := lastNonEmptyLine("a\r\n[router-monitor][错误] 下载失败\r\n"); got != "下载失败" {
		t.Fatalf("lastNonEmptyLine=%q", got)
	}
}

func TestUpdateControllerBusyAndErrorState(t *testing.T) {
	u := newUpdateController(appPaths{})
	if !u.beginCheck() {
		t.Fatal("first check was rejected")
	}
	if u.beginCheck() || u.beginApply() {
		t.Fatal("concurrent update operation was accepted")
	}
	if status := u.status(); !status.Checking || !status.Busy {
		t.Fatalf("checking status=%+v", status)
	}
	u.finishCheck(parsedUpdateCheck{
		Current: "1.5.3", Remote: "1.5.4", Available: true, Message: "发现新版本",
	}, nil)
	status := u.status()
	if status.Checking || !status.UpdateAvailable || status.Remote != "1.5.4" {
		t.Fatalf("checked status=%+v", status)
	}
	if !u.beginApply() {
		t.Fatal("apply was rejected after a successful check")
	}
	u.finishApply(nil)
	if status := u.status(); status.Applying || status.Busy {
		t.Fatalf("finished apply status=%+v", status)
	}
	if !u.beginCheck() {
		t.Fatal("second check was rejected")
	}
	u.finishCheck(parsedUpdateCheck{}, fmt.Errorf("network down"))
	status = u.status()
	if status.UpdateAvailable || status.Remote != "" || status.Busy || status.Error != "network down" {
		t.Fatalf("failed check should clear stale target: %+v", status)
	}
}

func TestValidBackupName(t *testing.T) {
	valid := []string{"20261202-120000-1.4.7-to-1.5.0", "backup_1", "A.b-c"}
	for _, name := range valid {
		if !validBackupName(name) {
			t.Fatalf("valid name rejected: %q", name)
		}
	}
	invalid := []string{"", ".", "..", "../x", "a/b", `a\b`, "a b", strings.Repeat("a", 129), "备份"}
	for _, name := range invalid {
		if validBackupName(name) {
			t.Fatalf("invalid name accepted: %q", name)
		}
	}
}

func TestReadUpdateHistoryLimitsAndSkipsBrokenLines(t *testing.T) {
	dir := testDir(t)
	var b strings.Builder
	b.WriteString(`{"time":1,"from":"1","to":"2","result":"success"}` + "\n")
	b.WriteString("broken\n")
	for i := 0; i < 60; i++ {
		b.WriteString(`{"time":2,"from":"2","to":"3","result":"success"}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "update-history.jsonl"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	records := readUpdateHistory(dir)
	if len(records) != 50 {
		t.Fatalf("records=%d, want 50", len(records))
	}
}

func TestReadTailLines(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "monitor.log")
	if err := os.WriteFile(path, []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := readTailLines(path, 2)
	if len(lines) != 2 || lines[0] != "b" || lines[1] != "c" {
		t.Fatalf("lines=%q", lines)
	}
	if lines := readTailLines(filepath.Join(dir, "missing"), 2); len(lines) != 0 {
		t.Fatalf("missing file returned lines=%q", lines)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "nested", "config.json")
	if err := writeFileAtomic(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "hello" {
		t.Fatalf("data=%q err=%v", data, err)
	}
}

func TestReadTailLinesEmptyFile(t *testing.T) {
	dir := testDir(t)
	path := filepath.Join(dir, "empty.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lines := readTailLines(path, 10)
	if len(lines) != 0 {
		t.Fatalf("empty file lines=%q", lines)
	}
}
