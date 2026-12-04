package main

import (
	"context"
	"math"
	"net"
	"strings"
	"sync"
	"time"
)

type qualityProbe struct {
	mu       sync.Mutex
	target   string
	dnsName  string
	interval time.Duration
	data     WANQuality
	running  bool
}

func newQualityProbe(cfg config) *qualityProbe {
	q := &qualityProbe{}
	q.configure(cfg)
	return q
}

func (q *qualityProbe) configure(cfg config) {
	target := strings.TrimSpace(cfg.ProbeTarget)
	if target == "" {
		target = "223.5.5.5:443"
	}
	if !strings.Contains(target, ":") {
		target = net.JoinHostPort(target, "443")
	}
	seconds := cfg.ProbeIntervalSeconds
	if seconds < 5 {
		seconds = 20
	}
	if seconds > 300 {
		seconds = 300
	}
	q.mu.Lock()
	q.target = target
	q.dnsName = strings.TrimSpace(cfg.ProbeDNSName)
	q.interval = time.Duration(seconds * float64(time.Second))
	q.mu.Unlock()
}

func (q *qualityProbe) snapshot() WANQuality {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.data
}

func (q *qualityProbe) run(stop <-chan struct{}) {
	q.probe()
	for {
		q.mu.Lock()
		interval := q.interval
		q.mu.Unlock()
		if interval <= 0 {
			interval = 20 * time.Second
		}
		timer := time.NewTimer(interval)
		select {
		case <-timer.C:
			q.probe()
		case <-stop:
			timer.Stop()
			return
		}
	}
}

func (q *qualityProbe) probe() {
	q.mu.Lock()
	if q.running {
		q.mu.Unlock()
		return
	}
	target, dnsName := q.target, q.dnsName
	q.running = true
	q.mu.Unlock()

	result := probeWAN(target, dnsName)

	q.mu.Lock()
	result.Target = target
	q.data = result
	q.running = false
	q.mu.Unlock()
}

func probeWAN(target, dnsName string) WANQuality {
	const attempts = 3
	const timeout = 1500 * time.Millisecond
	latencies := make([]float64, 0, attempts)
	var lastErr error
	for i := 0; i < attempts; i++ {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", target, timeout)
		if err != nil {
			lastErr = err
			continue
		}
		_ = conn.Close()
		latencies = append(latencies, float64(time.Since(start).Microseconds())/1000)
	}

	out := WANQuality{
		Attempts:  attempts,
		LastProbe: time.Now().Unix(),
	}
	if len(latencies) == 0 {
		loss := 100.0
		out.LossPercent = &loss
		if lastErr != nil {
			out.Error = lastErr.Error()
		} else {
			out.Error = "探测失败"
		}
	} else {
		var sum float64
		for _, v := range latencies {
			sum += v
		}
		avg := sum / float64(len(latencies))
		var jitter float64
		for i := 1; i < len(latencies); i++ {
			jitter += math.Abs(latencies[i] - latencies[i-1])
		}
		if len(latencies) > 1 {
			jitter /= float64(len(latencies) - 1)
		}
		loss := 100 * float64(attempts-len(latencies)) / attempts
		out.LatencyMS = ptrFloat(round(avg, 1))
		out.JitterMS = ptrFloat(round(jitter, 1))
		out.LossPercent = ptrFloat(round(loss, 1))
	}

	if dnsName != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		start := time.Now()
		_, err := net.DefaultResolver.LookupHost(ctx, dnsName)
		cancel()
		if err == nil {
			out.DNSMS = ptrFloat(round(float64(time.Since(start).Microseconds())/1000, 1))
		} else if out.Error == "" {
			out.Error = "DNS: " + err.Error()
		}
	}
	return out
}

func ptrFloat(v float64) *float64 {
	return &v
}
