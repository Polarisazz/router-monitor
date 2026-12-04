package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	updateCheckTimeout = 180 * time.Second
	updateUILogName    = "update-ui.log"
)

type updateStatus struct {
	Current         string `json:"current"`
	Remote          string `json:"remote,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	CheckTime       int64  `json:"check_time,omitempty"`
	Checking        bool   `json:"checking"`
	Applying        bool   `json:"applying"`
	Busy            bool   `json:"busy"`
	Message         string `json:"message,omitempty"`
	Error           string `json:"error,omitempty"`
}

type updateController struct {
	mu        sync.Mutex
	paths     appPaths
	checking  bool
	applying  bool
	remote    string
	available bool
	checkAt   int64
	message   string
	lastErr   string
}

type parsedUpdateCheck struct {
	Current   string
	Remote    string
	Available bool
	Message   string
}

func newUpdateController(paths appPaths) *updateController {
	return &updateController{paths: paths}
}

func (u *updateController) scriptPath() (string, error) {
	script := u.paths.UpdateScript
	if script == "" && u.paths.DataDir != "" {
		script = filepath.Join(u.paths.DataDir, "update.sh")
	}
	if script == "" {
		return "", fmt.Errorf("找不到更新器 update.sh")
	}
	info, err := os.Stat(script)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("找不到更新器 update.sh")
	}
	return script, nil
}

func (u *updateController) status() updateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	message := u.message
	if u.checking {
		message = "正在连接 GitHub / jsDelivr 检查版本…"
	} else if u.applying {
		message = "更新器正在运行，下载校验后服务会短暂断开。"
	}
	return updateStatus{
		Current:         version,
		Remote:          u.remote,
		UpdateAvailable: u.available,
		CheckTime:       u.checkAt,
		Checking:        u.checking,
		Applying:        u.applying,
		Busy:            u.checking || u.applying,
		Message:         message,
		Error:           u.lastErr,
	}
}

func (u *updateController) beginCheck() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.checking || u.applying {
		return false
	}
	u.checking = true
	u.lastErr = ""
	return true
}

func (u *updateController) finishCheck(parsed parsedUpdateCheck, checkErr error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checking = false
	u.checkAt = time.Now().Unix()
	if checkErr != nil {
		u.lastErr = checkErr.Error()
		u.remote = ""
		u.available = false
		u.message = ""
		return
	}
	u.remote = parsed.Remote
	u.available = parsed.Available
	u.message = parsed.Message
	u.lastErr = ""
}

func (u *updateController) beginApply() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.checking || u.applying {
		return false
	}
	u.applying = true
	u.lastErr = ""
	return true
}

func (u *updateController) finishApply(runErr error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.applying = false
	if runErr != nil {
		u.lastErr = "更新器退出：" + runErr.Error()
		u.message = ""
		return
	}
	u.message = "更新器已结束。"
}

func (u *updateController) handleCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, "GET")
		return
	}
	if _, err := u.scriptPath(); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if !u.beginCheck() {
		writeJSON(w, http.StatusConflict, map[string]interface{}{
			"error": "已有检查或更新任务正在运行",
		})
		return
	}
	if err := u.runCheck(r.Context()); err != nil {
		status := u.status()
		writeJSON(w, http.StatusBadGateway, map[string]interface{}{
			"error":            err.Error(),
			"current":          status.Current,
			"remote":           status.Remote,
			"update_available": status.UpdateAvailable,
		})
		return
	}
	writeJSON(w, http.StatusOK, u.status())
}

func (u *updateController) runCheck(parent context.Context) error {
	script, err := u.scriptPath()
	if err != nil {
		u.finishCheck(parsedUpdateCheck{}, err)
		return err
	}
	ctx, cancel := context.WithTimeout(parent, updateCheckTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", script, "--check")
	cmd.Env = updateCommandEnv(u.paths)
	output, runErr := cmd.CombinedOutput()
	text := string(output)
	parsed := parseUpdateCheckOutput(text)
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("检查超时（%d 秒），请检查路由器网络或更新源", int(updateCheckTimeout/time.Second))
		u.finishCheck(parsed, err)
		return err
	}
	if runErr != nil {
		detail := parsed.Message
		if detail == "" {
			detail = lastNonEmptyLine(text)
		}
		if detail == "" {
			detail = runErr.Error()
		}
		err = fmt.Errorf("检查更新失败：%s", detail)
		u.finishCheck(parsed, err)
		return err
	}
	if parsed.Remote == "" {
		err = fmt.Errorf("更新器没有返回远端版本，请查看运维页更新日志")
		u.finishCheck(parsed, err)
		return err
	}
	if parsed.Message == "" {
		if parsed.Available {
			parsed.Message = "发现新版本：" + version + " → " + parsed.Remote
		} else if parsed.Remote == version {
			parsed.Message = "已是最新版本 " + version + "。"
		} else {
			parsed.Message = "远端版本：" + parsed.Remote + "。"
		}
	}
	u.finishCheck(parsed, nil)
	return nil
}

func (u *updateController) handleApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	script, err := u.scriptPath()
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if !u.status().UpdateAvailable {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "请先检查更新，确认存在更高版本"})
		return
	}
	if !u.beginApply() {
		writeJSON(w, http.StatusConflict, map[string]interface{}{
			"error": "已有检查或更新任务正在运行",
		})
		return
	}
	status := u.status()
	if err := u.startUpdate(script); err != nil {
		u.finishApply(err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]interface{}{
		"ok":      true,
		"current": status.Current,
		"target":  status.Remote,
		"message": "更新器已启动，服务会在下载校验完成后短暂断开。",
	})
}

func (u *updateController) startUpdate(script string) error {
	logPath := filepath.Join(u.paths.DataDir, updateUILogName)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("无法写入更新日志：%w", err)
	}
	_ = logFile.Chmod(0o600)
	_, _ = fmt.Fprintf(logFile, "\n[%s] 网页发起更新，当前版本 %s。\n",
		time.Now().Format("2006-01-02 15:04:05"), version)

	cmd := exec.Command("sh", script)
	cmd.Env = updateCommandEnv(u.paths)
	cmd.Dir = u.paths.DataDir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	configureDetached(cmd)
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("无法启动更新器：%w", err)
	}
	go func() {
		runErr := cmd.Wait()
		if runErr != nil {
			_, _ = fmt.Fprintf(logFile, "[router-monitor] 更新器退出：%v\n", runErr)
		}
		_ = logFile.Close()
		u.finishApply(runErr)
	}()
	return nil
}

func (u *updateController) logTail() []string {
	if u.paths.DataDir == "" {
		return []string{}
	}
	return readTailLines(filepath.Join(u.paths.DataDir, updateUILogName), 40)
}

func updateCommandEnv(paths appPaths) []string {
	env := setEnvValue(os.Environ(), "ROUTER_MONITOR_DIR", paths.DataDir)
	start := paths.StartScript
	if start == "" {
		start = "/data/router-monitor-start.sh"
	}
	return setEnvValue(env, "ROUTER_MONITOR_START", start)
}

func setEnvValue(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		if !strings.HasPrefix(item, prefix) {
			out = append(out, item)
		}
	}
	return append(out, prefix+value)
}

func parseUpdateCheckOutput(output string) parsedUpdateCheck {
	var parsed parsedUpdateCheck
	for _, raw := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		line := cleanUpdateOutputLine(raw)
		if line == "" {
			continue
		}
		if value := outputValueAfter(line, "本机版本："); value != "" {
			parsed.Current = value
		}
		if value := outputValueAfter(line, "远端版本："); value != "" {
			parsed.Remote = value
		}
		switch {
		case strings.Contains(line, "发现新版本："):
			parsed.Available = true
			parsed.Message = line
		case strings.Contains(line, "已是最新版本"):
			parsed.Message = line
		case strings.Contains(line, "远端版本低于本机"):
			parsed.Message = line
		}
	}
	return parsed
}

func cleanUpdateOutputLine(line string) string {
	line = strings.TrimSpace(line)
	for _, prefix := range []string{
		"[router-monitor][错误] ",
		"[router-monitor] 警告：",
		"[router-monitor] ",
	} {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	return line
}

func outputValueAfter(line, marker string) string {
	index := strings.Index(line, marker)
	if index < 0 {
		return ""
	}
	return strings.TrimSpace(line[index+len(marker):])
}

func lastNonEmptyLine(output string) string {
	lines := strings.Split(strings.ReplaceAll(output, "\r", ""), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := cleanUpdateOutputLine(lines[i]); line != "" {
			return line
		}
	}
	return ""
}
