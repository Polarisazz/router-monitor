//go:build linux

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var diskFSTypes = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "f2fs": true, "ubifs": true,
	"jffs2": true, "squashfs": true, "vfat": true, "exfat": true, "ntfs": true,
	"ntfs3": true, "fuseblk": true, "overlay": true, "btrfs": true, "xfs": true,
	"cifs": true, "nfs": true, "nfs4": true,
}

var diskWanted = map[string]bool{
	"/": true, "/overlay": true, "/userdisk": true, "/data": true,
	"/tmp": true, "/mnt": true,
}

func readText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func readLine(path string) string {
	text := readText(path)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	return strings.TrimSpace(strings.TrimRight(text, "\x00"))
}

func (s *sampler) realStats(now time.Time) Snapshot {
	dt := s.interval.Seconds()
	if !s.prevTime.IsZero() {
		if v := now.Sub(s.prevTime).Seconds(); v > 0 {
			dt = v
		}
	}
	s.prevTime = now
	cpu, cpuDelta := s.collectCPU()
	s.procCPUAccum += cpuDelta
	mem := collectMemory()
	disk := collectDisks()
	network := s.collectNetwork(dt)
	processes := s.procCache
	if s.procAt.IsZero() || now.Sub(s.procAt) >= 4*time.Second {
		processes = s.collectProcesses(mem.Total, s.procCPUAccum, cpu.Count)
		s.procCache = processes
		s.procAt = now
		s.procCPUAccum = 0
	}
	system := s.collectSystem(now)
	devices := s.collectDevices(network, now)
	wifi := s.collectWiFi(network.Interfaces, devices, now)
	s.recordDeviceTraffic(now, devices, wifi)
	devices = s.trackDeviceSessions(devices, wifi, now)
	quality := WANQuality{}
	if s.quality != nil {
		quality = s.quality.snapshot()
	}
	return Snapshot{
		TS: now.Unix(), Version: version, CPU: cpu, Memory: mem, Disk: disk,
		Network: network, Processes: processes, System: system,
		Quality: quality, WiFi: wifi, Devices: devices,
	}
}

func parseCPUFile() cpuTimes {
	var out cpuTimes
	sc := bufio.NewScanner(strings.NewReader(readText("/proc/stat")))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		vals := make([]uint64, 0, 8)
		for _, f := range fields[1:] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				break
			}
			vals = append(vals, v)
			if len(vals) == 8 {
				break
			}
		}
		if len(vals) < 4 {
			continue
		}
		var total uint64
		for _, v := range vals {
			total += v
		}
		idle := vals[3]
		if len(vals) > 4 {
			idle += vals[4]
		}
		if fields[0] == "cpu" {
			out.total, out.idle = total, idle
		} else {
			out.per = append(out.per, coreTimes{total, idle})
		}
	}
	return out
}

func (s *sampler) collectCPU() (CPU, uint64) {
	cur := parseCPUFile()
	prev, hadPrev := s.prevCPU["all"]
	s.prevCPU["all"] = cur
	cpu := CPU{PerCore: []float64{}, Load: []float64{0, 0, 0}, Temp: []TempPoint{}}
	var delta uint64
	if hadPrev {
		if cur.total > prev.total {
			delta = cur.total - prev.total
			idle := uint64(0)
			if cur.idle > prev.idle {
				idle = cur.idle - prev.idle
			}
			cpu.Usage = round(clamp(100*float64(delta-idle)/float64(delta), 0, 100), 1)
		}
		for i, c := range cur.per {
			v := 0.0
			if i < len(prev.per) && c.total > prev.per[i].total {
				td := c.total - prev.per[i].total
				id := uint64(0)
				if c.idle > prev.per[i].idle {
					id = c.idle - prev.per[i].idle
				}
				v = clamp(100*float64(td-id)/float64(td), 0, 100)
			}
			cpu.PerCore = append(cpu.PerCore, round(v, 1))
		}
	} else {
		for range cur.per {
			cpu.PerCore = append(cpu.PerCore, 0)
		}
	}
	model, cores := cpuInfo()
	cpu.Count = cores
	if cpu.Count == 0 {
		cpu.Count = len(cpu.PerCore)
	}
	if cpu.Count == 0 {
		cpu.Count = runtime.NumCPU()
	}
	cpu.Model = cleanCPUModel(model)
	if cpu.Model == "" {
		arch := runtime.GOARCH
		if arch == "arm64" {
			arch = "aarch64"
		}
		if cpu.Count > 0 {
			cpu.Model = fmt.Sprintf("%s · %d 核", arch, cpu.Count)
		} else {
			cpu.Model = "型号未暴露"
		}
	}
	if fields := strings.Fields(readLine("/proc/loadavg")); len(fields) >= 3 {
		for i := 0; i < 3; i++ {
			if v, err := strconv.ParseFloat(fields[i], 64); err == nil {
				cpu.Load[i] = v
			}
		}
	}
	cpu.FreqMHz = readFreq("/sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq")
	if cpu.FreqMHz == nil {
		cpu.FreqMHz = readFreq("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_cur_freq")
	}
	cpu.FreqMaxMHz = readFreq("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq")
	cpu.Temp = readTemps()
	return cpu, delta
}

func cpuInfo() (string, int) {
	text := readText("/proc/cpuinfo")
	model, cores := parseCPUInfoText(text)

	for _, path := range []string{
		"/proc/device-tree/compatible",
		"/sys/firmware/devicetree/base/compatible",
	} {
		if soc := cpuModelFromCompatible(readText(path)); soc != "" {
			return soc, cores
		}
	}
	if model != "" {
		if soc := cpuModelFromCompatible(strings.ReplaceAll(model, " ", "\x00")); soc != "" {
			return soc, cores
		}
		return model, cores
	}
	for _, path := range []string{
		"/proc/device-tree/model",
		"/tmp/sysinfo/model",
		"/sys/firmware/devicetree/base/model",
	} {
		if value := cleanCPUModel(strings.ReplaceAll(readText(path), "\x00", " ")); value != "" {
			return value, cores
		}
	}
	return model, cores
}

func readFreq(path string) *float64 {
	v, err := strconv.ParseUint(strings.TrimSpace(readLine(path)), 10, 64)
	if err != nil {
		return nil
	}
	x := float64(v) / 1000
	return &x
}

func readTemps() []TempPoint {
	out := []TempPoint{}
	base := "/sys/class/thermal"
	entries, _ := os.ReadDir(base)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, ent := range entries {
		if !strings.HasPrefix(ent.Name(), "thermal_zone") {
			continue
		}
		raw := strings.TrimSpace(readLine(filepath.Join(base, ent.Name(), "temp")))
		if raw == "" {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		if abs(v) > 1000 {
			v /= 1000
		}
		name := readLine(filepath.Join(base, ent.Name(), "type"))
		if name == "" {
			name = ent.Name()
		}
		out = append(out, TempPoint{name, round(v, 1)})
	}
	if len(out) > 0 {
		return out
	}
	hw := "/sys/class/hwmon"
	hwEntries, _ := os.ReadDir(hw)
	for _, ent := range hwEntries {
		name := readLine(filepath.Join(hw, ent.Name(), "name"))
		if name == "" {
			name = ent.Name()
		}
		for _, fn := range []string{"temp1_input", "temp2_input"} {
			raw := strings.TrimSpace(readLine(filepath.Join(hw, ent.Name(), fn)))
			if v, err := strconv.ParseFloat(raw, 64); err == nil {
				out = append(out, TempPoint{name, round(v/1000, 1)})
			}
		}
	}
	return out
}

func collectMemory() Memory {
	m := Memory{}
	vals := map[string]uint64{}
	for _, line := range strings.Split(readText("/proc/meminfo"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		vals[key] = v * 1024
	}
	m.Total = vals["MemTotal"]
	m.Free = vals["MemFree"]
	m.Buffers = vals["Buffers"]
	m.Cached = vals["Cached"]
	m.Available = vals["MemAvailable"]
	if m.Available == 0 {
		m.Available = m.Free + m.Buffers + m.Cached
	}
	if m.Total > m.Available {
		m.Used = m.Total - m.Available
	}
	if m.Total > 0 {
		m.Percent = round(100*float64(m.Used)/float64(m.Total), 1)
	}
	m.SwapTotal = vals["SwapTotal"]
	swapFree := vals["SwapFree"]
	if m.SwapTotal > swapFree {
		m.SwapUsed = m.SwapTotal - swapFree
	}
	if m.SwapTotal > 0 {
		m.SwapPercent = round(100*float64(m.SwapUsed)/float64(m.SwapTotal), 1)
	}
	return m
}

func collectDisks() []Disk {
	out := []Disk{}
	seen := map[string]bool{}
	for _, line := range strings.Split(readText("/proc/mounts"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		device := mountUnescape(fields[0])
		mount := mountUnescape(fields[1])
		fstype := fields[2]
		if !diskFSTypes[fstype] && !diskWanted[mount] {
			continue
		}
		if seen[mount] {
			continue
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(mount, &st); err != nil {
			continue
		}
		bsize := uint64(st.Bsize)
		if st.Frsize > 0 {
			bsize = uint64(st.Frsize)
		}
		total := st.Blocks * bsize
		free := st.Bavail * bsize
		if total == 0 {
			continue
		}
		used := uint64(0)
		if total > free {
			used = total - free
		}
		seen[mount] = true
		out = append(out, Disk{Mount: mount, Device: device, FSType: fstype,
			Total: total, Used: used, Free: free, Percent: round(100*float64(used)/float64(total), 1),
			ReadOnly: fstype == "squashfs"})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := diskMountRank(out[i].Mount), diskMountRank(out[j].Mount)
		if ri != rj {
			return ri < rj
		}
		return out[i].Mount < out[j].Mount
	})
	return out
}

func mountUnescape(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

func defaultRouteIface() string {
	lines := strings.Split(readText("/proc/net/route"), "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "00000000" {
			return fields[0]
		}
	}
	return ""
}

func (s *sampler) collectNetwork(dt float64) Network {
	if dt <= 0 {
		dt = s.interval.Seconds()
	}
	net := Network{Interfaces: []Interface{}, PrimaryScope: "all", IPv4: map[string]string{}}
	wan := defaultRouteIface()
	lines := strings.Split(readText("/proc/net/dev"), "\n")
	next := map[string]netCounters{}
	for i, line := range lines {
		if i < 2 || !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		name := strings.TrimSpace(parts[0])
		fields := strings.Fields(parts[1])
		if len(fields) < 16 {
			continue
		}
		vals := make([]uint64, 16)
		ok := true
		for j := 0; j < 16; j++ {
			v, err := strconv.ParseUint(fields[j], 10, 64)
			if err != nil {
				ok = false
				break
			}
			vals[j] = v
		}
		if !ok {
			continue
		}
		next[name] = netCounters{
			rxBytes: vals[0], txBytes: vals[8],
			rxPackets: vals[1], txPackets: vals[9],
			rxErrors: vals[2], txErrors: vals[10],
			rxDropped: vals[3], txDropped: vals[11],
		}
		if strings.HasPrefix(name, "lo") || strings.HasPrefix(name, "ifb") ||
			strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") {
			continue
		}
		prev, hadPrev := s.prevNet[name]
		rxDelta, txDelta := uint64(0), uint64(0)
		if hadPrev {
			rxDelta = counterDelta(vals[0], prev.rxBytes)
			txDelta = counterDelta(vals[8], prev.txBytes)
		}
		rxRate := float64(rxDelta) / dt
		txRate := float64(txDelta) / dt
		meta := readIfaceMeta(name)
		kind := meta.kind
		if name == wan {
			kind = "wan"
		}
		item := Interface{Name: name, Kind: kind, State: meta.state,
			SpeedMbps: meta.speed, Duplex: meta.duplex, MTU: meta.mtu,
			MAC: meta.mac, Master: meta.master,
			RXBytes: vals[0], TXBytes: vals[8],
			RXRate: round(rxRate, 0), TXRate: round(txRate, 0),
			RXPackets: vals[1], TXPackets: vals[9], RXErrors: vals[2], TXErrors: vals[10],
			RXDropped: vals[3], TXDropped: vals[11]}
		if hadPrev {
			item.RXErrorsDelta = counterDelta(vals[2], prev.rxErrors)
			item.TXErrorsDelta = counterDelta(vals[10], prev.txErrors)
			item.RXDropsDelta = counterDelta(vals[3], prev.rxDropped)
			item.TXDropsDelta = counterDelta(vals[11], prev.txDropped)
		}
		net.Interfaces = append(net.Interfaces, item)
		if meta.master == "" {
			net.TotalRXRate += item.RXRate
			net.TotalTXRate += item.TXRate
			net.TotalRX += item.RXBytes
			net.TotalTX += item.TXBytes
		}
	}
	s.prevNet = next
	net.WAN = wan
	for i, item := range net.Interfaces {
		if net.WAN != "" && item.Name == net.WAN {
			net.Interfaces[i].Kind = "wan"
			net.WANRXRate, net.WANTXRate = item.RXRate, item.TXRate
			net.WANState, net.WANSpeedMbps = item.State, item.SpeedMbps
			net.PrimaryRXRate, net.PrimaryTXRate = item.RXRate, item.TXRate
			net.PrimaryScope = "wan"
			s.recordTraffic(time.Now(), item.Name, item.RXBytes, item.TXBytes)
			break
		}
	}
	if net.PrimaryScope != "wan" {
		net.PrimaryRXRate, net.PrimaryTXRate = net.TotalRXRate, net.TotalTXRate
	}
	sort.Slice(net.Interfaces, func(i, j int) bool {
		if (net.Interfaces[i].Name == net.WAN) != (net.Interfaces[j].Name == net.WAN) {
			return net.Interfaces[i].Name == net.WAN
		}
		return net.Interfaces[i].RXRate+net.Interfaces[i].TXRate >
			net.Interfaces[j].RXRate+net.Interfaces[j].TXRate
	})
	for name, addr := range s.collectIPv4(time.Now()) {
		net.IPv4[name] = addr
	}
	var wanItem *Interface
	for i := range net.Interfaces {
		if net.Interfaces[i].Name == net.WAN {
			wanItem = &net.Interfaces[i]
			break
		}
	}
	net.WANReason = buildWANReason(net.WAN, wanItem, net.IPv4)
	net.ConntrackCount, net.ConntrackMax = collectConntrack()
	return net
}

type ifaceMeta struct {
	kind   string
	state  string
	speed  int
	duplex string
	mtu    int
	mac    string
	master string
}

func readIfaceMeta(name string) ifaceMeta {
	base := filepath.Join("/sys/class/net", name)
	meta := ifaceMeta{kind: "eth"}
	meta.state = strings.ToLower(readLine(filepath.Join(base, "operstate")))
	carrier := readLine(filepath.Join(base, "carrier"))
	if meta.state == "" || meta.state == "unknown" {
		if carrier == "1" {
			meta.state = "up"
		} else if carrier == "0" {
			meta.state = "down"
		}
	}
	if v, err := strconv.Atoi(readLine(filepath.Join(base, "speed"))); err == nil && v > 0 {
		meta.speed = v
	}
	meta.duplex = strings.ToLower(readLine(filepath.Join(base, "duplex")))
	meta.mtu, _ = strconv.Atoi(readLine(filepath.Join(base, "mtu")))
	meta.mac = strings.ToLower(readLine(filepath.Join(base, "address")))
	if target, err := os.Readlink(filepath.Join(base, "master")); err == nil {
		meta.master = filepath.Base(target)
	}
	if _, err := os.Stat(filepath.Join(base, "wireless")); err == nil {
		meta.kind = "wifi"
	} else if _, err := os.Stat(filepath.Join(base, "phy80211")); err == nil {
		meta.kind = "wifi"
	}
	if strings.HasPrefix(name, "br-") || name == "bridge" {
		meta.kind = "bridge"
	}
	if strings.HasPrefix(name, "ppp") || strings.HasPrefix(name, "wwan") {
		meta.kind = "wan"
	}
	if strings.HasPrefix(name, "tun") || strings.HasPrefix(name, "tap") || strings.HasPrefix(name, "wg") {
		meta.kind = "vpn"
	}
	if meta.master != "" && meta.kind == "eth" {
		meta.kind = "port"
	}
	return meta
}

func collectConntrack() (int, int) {
	count, err := strconv.Atoi(readLine("/proc/sys/net/netfilter/nf_conntrack_count"))
	if err != nil {
		count = 0
	}
	max, err := strconv.Atoi(readLine("/proc/sys/net/netfilter/nf_conntrack_max"))
	if err != nil {
		max = 0
	}
	return count, max
}

func (s *sampler) collectIPv4(now time.Time) map[string]string {
	if s.ipv4 != nil && now.Sub(s.ipv4At) < 30*time.Second {
		return s.ipv4
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ip", "-o", "-4", "addr", "show", "scope", "global").Output()
	if err != nil {
		out, err = exec.CommandContext(ctx, "ip", "-o", "-4", "addr").Output()
	}
	if err != nil {
		s.ipv4 = map[string]string{}
		s.ipv4At = now
		return s.ipv4
	}
	addresses := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && fields[2] == "inet" {
			addresses[fields[1]] = fields[3]
		}
	}
	s.ipv4 = addresses
	s.ipv4At = now
	return s.ipv4
}

func (s *sampler) collectProcesses(memTotal, cpuDelta uint64, ncpu int) Processes {
	if ncpu < 1 {
		ncpu = runtime.NumCPU()
	}
	procs := []Process{}
	cur := map[int]uint64{}
	running := 0
	entries, _ := os.ReadDir("/proc")
	for _, ent := range entries {
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid <= 0 {
			continue
		}
		stat := readText(fmt.Sprintf("/proc/%d/stat", pid))
		lp := strings.LastIndex(stat, ")")
		rp := strings.Index(stat, "(")
		if lp < 0 || rp < 0 || lp <= rp {
			continue
		}
		comm := stat[rp+1 : lp]
		fields := strings.Fields(stat[lp+2:])
		if len(fields) < 13 {
			continue
		}
		utime, _ := strconv.ParseUint(fields[11], 10, 64)
		stime, _ := strconv.ParseUint(fields[12], 10, 64)
		ticks := utime + stime
		cur[pid] = ticks
		if fields[0] == "R" {
			running++
		}
		prevTicks, hadPrev := s.prevProc[pid]
		delta := counterDelta(ticks, prevTicks)
		cpuPct := 0.0
		if hadPrev && cpuDelta > 0 && delta > 0 {
			cpuPct = 100 * float64(ncpu) * float64(delta) / float64(cpuDelta)
			cpuPct = clamp(cpuPct, 0, 100*float64(ncpu))
		}
		rssKB, uid := uint64(0), 0
		for _, line := range strings.Split(readText(fmt.Sprintf("/proc/%d/status", pid)), "\n") {
			if strings.HasPrefix(line, "VmRSS:") {
				f := strings.Fields(line)
				if len(f) >= 2 {
					rssKB, _ = strconv.ParseUint(f[1], 10, 64)
				}
			} else if strings.HasPrefix(line, "Uid:") {
				f := strings.Fields(line)
				if len(f) >= 2 {
					uid, _ = strconv.Atoi(f[1])
				}
			}
		}
		cmd := strings.ReplaceAll(strings.TrimRight(readText(fmt.Sprintf("/proc/%d/cmdline", pid)), "\x00"), "\x00", " ")
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			cmd = comm
		}
		if len(cmd) > 200 {
			cmd = cmd[:200]
		}
		memPct := 0.0
		if memTotal > 0 {
			memPct = round(100*float64(rssKB*1024)/float64(memTotal), 1)
		}
		ppid, _ := strconv.Atoi(fields[1])
		procs = append(procs, Process{PID: pid, PPID: ppid, User: s.uidName(uid),
			State: fields[0], CPU: round(cpuPct, 1), Mem: memPct, RSS: rssKB * 1024,
			Cmd: cmd, Name: comm})
	}
	s.prevProc = cur
	byCPU := append([]Process(nil), procs...)
	byMem := append([]Process(nil), procs...)
	sort.Slice(byCPU, func(i, j int) bool { return byCPU[i].CPU > byCPU[j].CPU })
	sort.Slice(byMem, func(i, j int) bool { return byMem[i].Mem > byMem[j].Mem })
	if len(byCPU) > 20 {
		byCPU = byCPU[:20]
	}
	if len(byMem) > 20 {
		byMem = byMem[:20]
	}
	return Processes{Total: len(procs), Running: running, TopCPU: byCPU, TopMem: byMem}
}

func (s *sampler) uidName(uid int) string {
	if time.Since(s.uidAt) > time.Minute || len(s.uid) == 0 {
		s.uid = map[int]string{}
		for _, line := range strings.Split(readText("/etc/passwd"), "\n") {
			f := strings.Split(line, ":")
			if len(f) >= 3 {
				if id, err := strconv.Atoi(f[2]); err == nil {
					s.uid[id] = f[0]
				}
			}
		}
		s.uidAt = time.Now()
	}
	if name, ok := s.uid[uid]; ok {
		return name
	}
	return strconv.Itoa(uid)
}

func (s *sampler) collectSystem(now time.Time) System {
	up := 0.0
	if f := strings.Fields(readLine("/proc/uptime")); len(f) > 0 {
		up, _ = strconv.ParseFloat(f[0], 64)
	}
	model := ""
	for _, path := range []string{"/proc/device-tree/model", "/tmp/sysinfo/model", "/sys/firmware/devicetree/base/model"} {
		if v := strings.ReplaceAll(readLine(path), "\x00", ""); v != "" {
			model = v
			break
		}
	}
	host, _ := os.Hostname()
	arch := runtime.GOARCH
	if arch == "arm64" {
		arch = "aarch64"
	}
	return System{
		Hostname: host, Model: model, Kernel: readLine("/proc/sys/kernel/osrelease"),
		Arch: arch, Python: "Go " + strings.TrimPrefix(runtime.Version(), "go"),
		Runtime: "Go 静态二进制", Uptime: up, BootTime: now.Unix() - int64(up),
		MonitorUptime: now.Sub(s.started).Seconds(),
	}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
