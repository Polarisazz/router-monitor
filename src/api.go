package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type appPaths struct {
	ConfigPath   string
	DataDir      string
	LogFile      string
	UpdateScript string
	StartScript  string
}

func makeMuxWithOptions(s *sampler, webDir, token string, paths appPaths, managers ...*wolManager) http.Handler {
	basic := makeMuxBasic(s, webDir, token)
	updates := newUpdateController(paths)
	var wol *wolManager
	if len(managers) > 0 && managers[0] != nil {
		wol = managers[0]
	} else {
		wol = newWOLManager(paths.DataDir)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/history", "/api/history.csv", "/api/traffic", "/api/logs", "/api/diagnostics",
			"/api/config/export", "/api/config/import", "/api/updates",
			"/api/update/check", "/api/update/apply", "/api/update/rollback",
			"/api/device/name",
			"/api/wol", "/api/wol/devices", "/api/wol/wake", "/api/wol/settings":
			securityHeaders(w)
			if !requestTokenOK(token, r) {
				writeJSON(w, http.StatusUnauthorized, map[string]interface{}{"error": "unauthorized"})
				return
			}
			handleOps(w, r, s, paths, updates, wol)
		default:
			basic.ServeHTTP(w, r)
		}
	})
}

func handleOps(w http.ResponseWriter, r *http.Request, s *sampler, paths appPaths, updates *updateController, wol *wolManager) {
	switch r.URL.Path {
	case "/api/wol", "/api/wol/devices", "/api/wol/wake", "/api/wol/settings":
		handleWOL(w, r, s, wol, paths)
	case "/api/history":
		requireGET(w, r, func() {
			rangeName := r.URL.Query().Get("range")
			if rangeName == "" {
				rangeName = "1h"
			}
			points := s.historyFor(rangeName)
			writeJSON(w, http.StatusOK, map[string]interface{}{"range": rangeName, "points": points})
		})
	case "/api/history.csv":
		requireGET(w, r, func() {
			rangeName := r.URL.Query().Get("range")
			if rangeName == "" {
				rangeName = "24h"
			}
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="router-monitor-history.csv"`)
			if r.Method != http.MethodHead {
				_, _ = io.WriteString(w, historyCSV(s.historyFor(rangeName)))
			}
		})
	case "/api/traffic":
		requireGET(w, r, func() {
			from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
			now := time.Now()
			device := strings.TrimSpace(r.URL.Query().Get("device"))
			var report trafficReport
			var err error
			if device != "" {
				report, err = s.deviceTrafficReportFor(device, from, to, now)
			} else {
				report, err = s.trafficReportFor(from, to, now)
			}
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, report)
		})
	case "/api/logs":
		requireGET(w, r, func() {
			tail := 200
			if v, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && v > 0 && v <= 1000 {
				tail = v
			}
			lines := readTailLines(paths.LogFile, tail)
			for i := range lines {
				lines[i] = redactSecrets(lines[i], currentConfig(paths.ConfigPath))
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"tail": tail, "lines": lines})
		})
	case "/api/diagnostics":
		requireGET(w, r, func() {
			cfg := currentConfig(paths.ConfigPath)
			snap := s.snapshot()
			diag := map[string]interface{}{
				"version": version, "generated_at": time.Now().Unix(),
				"config": safeConfigMap(cfg),
				"system": snap.System, "disk": snap.Disk,
				"network": map[string]interface{}{
					"wan": snap.Network.WAN, "wan_state": snap.Network.WANState,
					"wan_reason": snap.Network.WANReason, "conntrack_count": snap.Network.ConntrackCount,
					"conntrack_max": snap.Network.ConntrackMax,
				},
				"quality": snap.Quality, "wifi": snap.WiFi, "wifi_probe": snap.WiFi.Probe,
				"devices": snap.Devices,
				"alerts":  snap.Alerts, "history_points": s.historyCount(),
				"update_history": readUpdateHistory(paths.DataDir),
				"log_tail":       redactSecrets(strings.Join(readTailLines(paths.LogFile, 50), "\n"), cfg),
				"wol":            wolDiagnostics(wol),
			}
			data, err := json.MarshalIndent(diag, "", "  ")
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if r.Method != http.MethodHead {
				_, _ = w.Write(data)
			}
		})
	case "/api/config/export":
		requireGET(w, r, func() {
			if paths.ConfigPath == "" {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "config path unknown"})
				return
			}
			data, err := os.ReadFile(paths.ConfigPath)
			if err != nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="router-monitor-config.json"`)
			if r.Method != http.MethodHead {
				_, _ = w.Write(data)
			}
		})
	case "/api/config/import":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024+1))
		if err != nil || len(body) > 64*1024 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "配置过大或读取失败"})
			return
		}
		cfg := currentConfig(paths.ConfigPath)
		cfg.ConfigPath = paths.ConfigPath
		if err := json.Unmarshal(body, &cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败: " + err.Error()})
			return
		}
		if err := validateConfig(cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if paths.ConfigPath == "" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "当前启动方式没有配置文件路径"})
			return
		}
		data, _ := json.MarshalIndent(cfg, "", "  ")
		if err := writeFileAtomic(paths.ConfigPath, data, 0o600); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "restart_required": true})
	case "/api/device/name":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		var input struct {
			MAC  string `json:"mac"`
			IP   string `json:"ip"`
			Name string `json:"name"`
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 4096+1))
		if err != nil || len(data) > 4096 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求过大或读取失败"})
			return
		}
		if err := json.Unmarshal(data, &input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
			return
		}
		clean, err := cleanManualDeviceName(input.Name)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		mac, err := cleanDeviceMAC(input.MAC)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		ip, err := cleanDeviceIP(input.IP)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if mac == "" && ip == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少设备 MAC 或 IP"})
			return
		}
		if err := s.setDeviceName(mac, ip, clean); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存主机名失败：" + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "manual_hostname": clean})
	case "/api/updates":
		requireGET(w, r, func() {
			status := updates.status()
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"current":          status.Current,
				"remote":           status.Remote,
				"update_available": status.UpdateAvailable,
				"check_time":       status.CheckTime,
				"checking":         status.Checking,
				"applying":         status.Applying,
				"busy":             status.Busy,
				"message":          status.Message,
				"error":            status.Error,
				"history":          readUpdateHistory(paths.DataDir),
				"backups":          listBackups(paths.DataDir),
				"log_tail":         updates.logTail(),
			})
		})
	case "/api/update/check":
		updates.handleCheck(w, r)
	case "/api/update/apply":
		updates.handleApply(w, r)
	case "/api/update/rollback":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		backupName := strings.TrimSpace(r.URL.Query().Get("backup"))
		if backupName != "" {
			if !validBackupName(backupName) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "备份名称不合法"})
				return
			}
			found := false
			for _, name := range listBackups(paths.DataDir) {
				if name == backupName {
					found = true
					break
				}
			}
			if !found {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到指定备份"})
				return
			}
		}
		script := paths.UpdateScript
		if script == "" {
			script = filepath.Join(paths.DataDir, "update.sh")
		}
		if _, err := os.Stat(script); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "找不到 update.sh"})
			return
		}
		args := []string{script, "--rollback"}
		if backupName != "" {
			args = append(args, "--backup", backupName)
		}
		cmd := exec.Command("sh", args...)
		cmd.Env = append(os.Environ(),
			"ROUTER_MONITOR_DIR="+paths.DataDir,
			"ROUTER_MONITOR_START="+fallbackValue(paths.StartScript, "/data/router-monitor-start.sh"))
		if err := cmd.Start(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		go func() { _ = cmd.Wait() }()
		writeJSON(w, http.StatusAccepted, map[string]interface{}{
			"ok": true, "message": "回滚已启动，页面可能短暂断开",
		})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

func requireGET(w http.ResponseWriter, r *http.Request, fn func()) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	fn()
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

func writeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func currentConfig(path string) config {
	cfg, err := loadConfig(path)
	if err != nil {
		return defaultConfig()
	}
	cfg.ConfigPath = path
	return cfg
}

func validateConfig(cfg config) error {
	if cfg.Bind == "" {
		return fmt.Errorf("bind 不能为空")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return fmt.Errorf("端口必须是 1..65535")
	}
	if cfg.Interval < 0.2 || cfg.Interval > 3600 {
		return fmt.Errorf("interval 必须在 0.2..3600 秒")
	}
	if cfg.ProbeIntervalSeconds != 0 && (cfg.ProbeIntervalSeconds < 5 || cfg.ProbeIntervalSeconds > 300) {
		return fmt.Errorf("probe_interval_seconds 必须在 5..300 秒")
	}
	if cfg.AlertTempC < 0 || cfg.AlertDiskPercent < 0 || cfg.AlertDiskPercent > 100 ||
		cfg.AlertConntrackPercent < 0 || cfg.AlertConntrackPercent > 100 {
		return fmt.Errorf("告警阈值超出范围")
	}
	return nil
}

func safeConfigMap(cfg config) map[string]interface{} {
	return map[string]interface{}{
		"bind": cfg.Bind, "port": cfg.Port, "interval": cfg.Interval,
		"data_dir": cfg.DataDir, "probe_target": cfg.ProbeTarget,
		"probe_dns_name": cfg.ProbeDNSName, "probe_interval_seconds": cfg.ProbeIntervalSeconds,
		"alert_temp_c": cfg.AlertTempC, "alert_disk_percent": cfg.AlertDiskPercent,
		"alert_conntrack_percent": cfg.AlertConntrackPercent,
		"token_set":               cfg.Token != "", "telegram_set": cfg.TelegramToken != "" && cfg.TelegramChatID != "",
		"ntfy_set": cfg.NtfyURL != "", "webhook_set": cfg.WebhookURL != "",
	}
}

func redactSecrets(text string, cfg config) string {
	for _, secret := range []string{cfg.Token, cfg.TelegramToken, cfg.TelegramChatID, cfg.NtfyURL, cfg.WebhookURL} {
		if len(secret) >= 4 {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}

func readTailLines(path string, n int) []string {
	if path == "" {
		return []string{}
	}
	f, err := os.Open(path)
	if err != nil {
		return []string{}
	}
	defer f.Close()
	const maxBytes = 256 * 1024
	if info, err := f.Stat(); err == nil && info.Size() > maxBytes {
		_, _ = f.Seek(-maxBytes, io.SeekEnd)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return []string{}
	}
	if len(data) == 0 {
		return []string{}
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

type UpdateRecord struct {
	Time   int64  `json:"time"`
	From   string `json:"from"`
	To     string `json:"to"`
	Result string `json:"result"`
	Note   string `json:"note,omitempty"`
}

func readUpdateHistory(dataDir string) []UpdateRecord {
	if dataDir == "" {
		return []UpdateRecord{}
	}
	path := filepath.Join(dataDir, "update-history.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return []UpdateRecord{}
	}
	out := []UpdateRecord{}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record UpdateRecord
		if json.Unmarshal([]byte(line), &record) == nil {
			out = append(out, record)
		}
	}
	if len(out) > 50 {
		out = out[len(out)-50:]
	}
	return out
}

func listBackups(dataDir string) []string {
	if dataDir == "" {
		return []string{}
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "backups"))
	if err != nil {
		return []string{}
	}
	out := []string{}
	for _, ent := range entries {
		if !ent.IsDir() || !validBackupName(ent.Name()) {
			continue
		}
		dir := filepath.Join(dataDir, "backups", ent.Name())
		if info, err := os.Stat(filepath.Join(dir, "router-monitor")); err != nil || info.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "VERSION")); err != nil {
			continue
		}
		out = append(out, ent.Name())
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	if len(out) > 30 {
		out = out[:30]
	}
	return out
}

func validBackupName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 128 {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
