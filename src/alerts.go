package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type notifier struct {
	cfg    config
	client *http.Client
	ch     chan Alert
}

func newNotifier(cfg config) *notifier {
	return &notifier{
		cfg: cfg, client: &http.Client{Timeout: 8 * time.Second},
		ch: make(chan Alert, 32),
	}
}

func (n *notifier) enqueue(alert Alert) {
	if n == nil {
		return
	}
	select {
	case n.ch <- alert:
	default:
	}
}

func (n *notifier) run(stop <-chan struct{}) {
	for {
		select {
		case alert := <-n.ch:
			n.send(alert)
		case <-stop:
			return
		}
	}
}

func (n *notifier) send(alert Alert) {
	text := fmt.Sprintf("[%s] %s\n%s", alert.Level, alert.Title, alert.Message)
	if n.cfg.TelegramToken != "" && n.cfg.TelegramChatID != "" {
		values := url.Values{}
		values.Set("chat_id", n.cfg.TelegramChatID)
		values.Set("text", text)
		endpoint := "https://api.telegram.org/bot" + n.cfg.TelegramToken + "/sendMessage"
		if resp, err := n.client.PostForm(endpoint, values); err == nil {
			_ = resp.Body.Close()
		}
	}
	if n.cfg.NtfyURL != "" {
		req, err := http.NewRequest(http.MethodPost, n.cfg.NtfyURL, strings.NewReader(text))
		if err == nil {
			req.Header.Set("Title", alert.Title)
			req.Header.Set("Tags", "router-monitor")
			if resp, err := n.client.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}
	}
	if n.cfg.WebhookURL != "" {
		payload, _ := json.Marshal(map[string]interface{}{
			"title": alert.Title, "message": alert.Message, "level": alert.Level,
			"ts": alert.TS, "active": alert.Active,
		})
		if resp, err := n.client.Post(n.cfg.WebhookURL, "application/json", bytes.NewReader(payload)); err == nil {
			_ = resp.Body.Close()
		}
	}
}

func (s *sampler) evaluateAlerts(now time.Time, snap Snapshot) []Alert {
	type alertCheck struct {
		id, level, title, message string
		active                    bool
	}
	checks := []alertCheck{}
	add := func(id, level, title, message string, active bool) {
		checks = append(checks, alertCheck{id, level, title, message, active})
	}

	temp := maxTempValue(snap.CPU.Temp)
	if s.cfg.AlertTempC > 0 {
		active := temp > 0 && temp >= s.cfg.AlertTempC
		message := fmt.Sprintf("最高温度 %.1f°C，阈值 %.1f°C", temp, s.cfg.AlertTempC)
		if !active {
			if temp > 0 {
				message = fmt.Sprintf("最高温度 %.1f°C，已低于阈值 %.1f°C", temp, s.cfg.AlertTempC)
			} else {
				message = "未读取到可用的温度传感器"
			}
		}
		add("temp", "critical", "温度过高", message, active)
	}
	if s.cfg.AlertConntrackPercent > 0 && snap.Network.ConntrackMax > 0 {
		pct := 100 * float64(snap.Network.ConntrackCount) / float64(snap.Network.ConntrackMax)
		active := pct >= s.cfg.AlertConntrackPercent
		message := fmt.Sprintf("%d / %d（%.0f%%），阈值 %.0f%%",
			snap.Network.ConntrackCount, snap.Network.ConntrackMax, pct, s.cfg.AlertConntrackPercent)
		if !active {
			message = fmt.Sprintf("连接追踪已回落至 %d / %d（%.0f%%）", snap.Network.ConntrackCount, snap.Network.ConntrackMax, pct)
		}
		add("conntrack", "warning", "连接追踪接近上限", message, active)
	}
	if s.cfg.AlertDiskPercent > 0 {
		for _, disk := range snap.Disk {
			if disk.ReadOnly || disk.FSType == "squashfs" || disk.Mount == "/tmp" {
				continue
			}
			id := "disk:" + disk.Mount
			active := disk.Percent >= s.cfg.AlertDiskPercent
			message := fmt.Sprintf("%s 已使用 %.0f%%，阈值 %.0f%%", disk.Mount, disk.Percent, s.cfg.AlertDiskPercent)
			if !active {
				message = fmt.Sprintf("%s 已回落至 %.0f%%", disk.Mount, disk.Percent)
			}
			add(id, "warning", "分区空间不足", message, active)
		}
	}
	if snap.Network.WAN != "" {
		active := snap.Network.WANState != "up"
		message := "WAN 连接正常"
		if active {
			message = fmt.Sprintf("%s：%s", snap.Network.WAN, fallbackValue(snap.Network.WANReason, "状态未知"))
		}
		add("wan", "critical", "WAN 连接异常", message, active)
	}

	s.mu.Lock()
	known := make(map[string]bool, len(checks))
	events := []Alert{}
	for _, check := range checks {
		known[check.id] = true
		was := s.alertActive[check.id]
		if check.active != was {
			event := Alert{ID: check.id, Level: check.level, Title: check.title,
				Message: check.message, TS: now.Unix(), Active: true}
			if !check.active {
				event.Level = "info"
				event.Title = check.title + " 已恢复"
				event.Active = false
			}
			events = append(events, event)
		}
		s.alertActive[check.id] = check.active
	}
	for id, was := range s.alertActive {
		if !was || known[id] {
			continue
		}
		events = append(events, Alert{
			ID: id, Level: "info", Title: "告警项已恢复",
			Message: "对应指标已消失、已卸载或不再监控",
			TS:      now.Unix(), Active: false,
		})
		s.alertActive[id] = false
	}
	s.alerts = append(s.alerts, events...)
	if len(s.alerts) > 40 {
		s.alerts = append([]Alert(nil), s.alerts[len(s.alerts)-40:]...)
	}
	alerts := append([]Alert(nil), s.alerts...)
	s.mu.Unlock()
	if s.notify != nil {
		for _, event := range events {
			s.notify.enqueue(event)
		}
	}
	return alerts
}

func maxTempValue(list []TempPoint) float64 {
	max := 0.0
	for _, item := range list {
		if len(item) < 2 {
			continue
		}
		if v, ok := item[1].(float64); ok && v > max {
			max = v
		}
	}
	return max
}

func fallbackValue(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return "-"
}
