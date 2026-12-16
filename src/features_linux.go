//go:build linux

package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (s *sampler) collectWiFi(ifaces []Interface, devices DeviceSummary, now time.Time) WiFiInfo {
	s.wifiMu.Lock()
	due := s.wifiAt.IsZero() || now.Sub(s.wifiAt) >= 10*time.Second
	if due && !s.wifiLoading {
		s.wifiLoading = true
		items := append([]Interface(nil), ifaces...)
		go func() {
			data := readWiFi(items, devices)
			s.wifiMu.Lock()
			s.wifi = data
			s.wifiAt = time.Now()
			s.wifiLoading = false
			s.wifiMu.Unlock()
		}()
	}
	out := s.wifi
	s.wifiMu.Unlock()
	return out
}

func readWiFi(ifaces []Interface, devices DeviceSummary) WiFiInfo {
	out := WiFiInfo{
		Interfaces: []WiFiInterface{}, Clients: []WiFiClient{},
		UpdatedAt: time.Now().Unix(), Probe: map[string]string{},
	}
	byMAC := map[string]Device{}
	for _, d := range devices.Devices {
		if d.MAC != "" {
			byMAC[strings.ToLower(d.MAC)] = d
		}
	}
	iwOK := hasCommand("iw")
	iwinfoOK := hasCommand("iwinfo")
	bridgeOK := hasCommand("bridge")
	brctlOK := hasCommand("brctl")
	ubusOK := hasCommand("ubus")
	hostapdCLIOK := hasCommand("hostapd_cli")
	if !iwOK && !iwinfoOK && !bridgeOK && !brctlOK && !ubusOK &&
		!hostapdCLIOK && !hostapdAnySocket() {
		out.Error = "未找到 iw / iwinfo / hostapd / bridge"
		return out
	}
	if ubusOK {
		_, _ = probeCommand(out.Probe, "ubus list hostapd.*", 2*time.Second,
			"ubus", "list", "hostapd.*")
		_, _ = probeCommand(out.Probe, "ubus list iwinfo", 2*time.Second,
			"ubus", "list", "iwinfo")
	}
	if iwOK {
		if text, ok := runCommand(2*time.Second, "iw", "dev"); ok {
			probeSet(out.Probe, "iw dev", text)
		}
	}
	if entries, err := os.ReadDir("/var/run/hostapd"); err == nil {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		probeSet(out.Probe, "hostapd dir", strings.Join(names, " "))
	}

	wireless := map[string]bool{}
	localMACs := map[string]bool{}
	allCandidates := wifiInterfaces(ifaces)
	candidates := uniqueWiFiInterfaces(ifaces)
	sources := map[string]bool{}
	canonicalByMAC := map[string]string{}
	for _, item := range candidates {
		if item.MAC != "" {
			canonicalByMAC[strings.ToLower(item.MAC)] = item.Name
		}
	}
	canonicalName := func(name string) string {
		for _, item := range allCandidates {
			if item.Name == name && item.MAC != "" {
				if canonical := canonicalByMAC[strings.ToLower(item.MAC)]; canonical != "" {
					return canonical
				}
			}
		}
		return name
	}
	for _, item := range ifaces {
		if item.MAC != "" {
			localMACs[strings.ToLower(item.MAC)] = true
		}
	}
	for _, item := range allCandidates {
		wireless[item.Name] = true
		if item.MAC != "" {
			localMACs[strings.ToLower(item.MAC)] = true
		}
	}
	display := map[string]bool{}
	for _, item := range candidates {
		display[item.Name] = true
	}
	ifaceBands := map[string]string{}
	ifaceChannels := map[string]int{}
	for _, item := range allCandidates {
		infoText := ""
		if iwOK {
			if text, ok := probeCommand(out.Probe, "iw "+item.Name+" info", 2*time.Second,
				"iw", "dev", item.Name, "info"); ok {
				infoText = text
			}
		}
		iwinfoInfo := ""
		if iwinfoOK {
			if text, ok := probeCommand(out.Probe, "iwinfo "+item.Name+" info", 2*time.Second,
				"iwinfo", item.Name, "info"); ok {
				iwinfoInfo = text
			}
		}
		statusText := ""
		if text, ok := hostapdControl(item.Name, "STATUS"); ok {
			statusText = text
			probeSet(out.Probe, "hostapd "+item.Name+" STATUS", text)
		} else {
			probeSet(out.Probe, "hostapd "+item.Name+" STATUS", "unavailable")
		}
		channel, freq := parseIWInfo(infoText)
		if channel == 0 || freq == 0 {
			channel2, freq2 := parseIWInfo(iwinfoInfo)
			if channel == 0 {
				channel = channel2
			}
			if freq == 0 {
				freq = freq2
			}
		}
		ssid := parseIWSsid(infoText)
		if ssid == "" {
			ssid = parseIWSsid(iwinfoInfo)
		}
		if ssid == "" {
			ssid = parseKeyValue(statusText, "ssid")
		}
		if ssid == "" {
			ssid = parseKeyValue(statusText, "ssid[0]")
		}
		if channel == 0 {
			channel, _ = strconv.Atoi(parseKeyValue(statusText, "channel"))
		}
		if freq == 0 {
			freq, _ = strconv.Atoi(parseKeyValue(statusText, "freq"))
		}
		band := bandFromFrequency(freq)
		if band == "" {
			band = bandFromFrequency(channelToFrequency(channel))
		}
		ifaceBands[item.Name] = band
		ifaceChannels[item.Name] = channel
		noise := 0
		if iwOK {
			noise = readIWLNoise(item.Name, freq)
		}
		clients := []WiFiClient{}
		if ubusOK {
			if text, ok := probeCommand(out.Probe, "ubus hostapd."+item.Name+" get_clients",
				2*time.Second, "ubus", "call", "hostapd."+item.Name, "get_clients"); ok {
				parsed := parseUbusClients(text, item.Name, freq, noise, byMAC)
				if len(parsed) > 0 {
					clients = mergeWiFiClients(clients, parsed)
					sources["ubus"] = true
				}
			}
			rpcArgs := fmt.Sprintf(`{"device":%q}`, item.Name)
			if text, ok := probeCommand(out.Probe, "ubus iwinfo "+item.Name+" assoclist",
				2*time.Second, "ubus", "call", "iwinfo", "assoclist", rpcArgs); ok {
				parsed := parseIwinfoRPC(text, item.Name, freq, noise, byMAC)
				if len(parsed) > 0 {
					clients = mergeWiFiClients(clients, parsed)
					sources["iwinfo-rpc"] = true
				}
			}
		}
		if iwOK {
			if text, ok := probeCommand(out.Probe, "iw "+item.Name+" station dump", 2*time.Second,
				"iw", "dev", item.Name, "station", "dump"); ok {
				parsed := parseStationDump(text, item.Name, freq, noise, byMAC)
				if len(parsed) > 0 {
					clients = mergeWiFiClients(clients, parsed)
					sources["iw"] = true
				}
			}
		}
		if len(clients) == 0 {
			if text, ok := hostapdControl(item.Name, "ALL_STA"); ok {
				probeSet(out.Probe, "hostapd "+item.Name+" ALL_STA", text)
				parsed := parseHostapdStaList(text, item.Name, freq, noise, byMAC)
				if len(parsed) > 0 {
					clients = mergeWiFiClients(clients, parsed)
					sources["hostapd"] = true
				}
			} else {
				probeSet(out.Probe, "hostapd "+item.Name+" ALL_STA", "unavailable")
			}
		}
		if len(clients) == 0 && iwinfoOK {
			if text, ok := probeCommand(out.Probe, "iwinfo "+item.Name+" assoclist", 2*time.Second,
				"iwinfo", item.Name, "assoclist"); ok {
				parsed := parseIwinfoAssoclist(text, item.Name, freq, noise, byMAC)
				if len(parsed) > 0 {
					clients = mergeWiFiClients(clients, parsed)
					sources["iwinfo"] = true
				}
			}
		}
		if hostapdCLIOK && (len(clients) == 0 || wifiClientsNeedTime(clients)) {
			parsed := readHostapdCLI(out.Probe, item.Name, freq, noise, byMAC)
			if len(parsed) > 0 {
				clients = mergeWiFiClients(clients, parsed)
				sources["hostapd_cli"] = true
			}
		}
		for i := range clients {
			clients[i].Interface = canonicalName(clients[i].Interface)
		}
		out.Clients = mergeWiFiClients(out.Clients, clients)
		if !display[item.Name] {
			continue
		}
		wifiIface := WiFiInterface{Name: item.Name, SSID: ssid, Band: band, Channel: channel}
		wifiIface.Clients = len(clients)
		out.Interfaces = append(out.Interfaces, wifiIface)
	}
	if bridgeOK {
		if text, ok := probeCommand(out.Probe, "bridge fdb show", 3*time.Second,
			"bridge", "fdb", "show"); ok {
			clients := parseBridgeFDB(text, wireless, localMACs)
			if len(clients) > 0 {
				for i := range clients {
					clients[i].Interface = canonicalName(clients[i].Interface)
				}
				out.Clients = mergeWiFiClients(out.Clients, clients)
				sources["bridge"] = true
			}
		}
	}
	if brctlOK {
		bridgeNames := map[string]bool{}
		for _, item := range candidates {
			if item.Master != "" {
				bridgeNames[item.Master] = true
			}
		}
		for bridgeName := range bridgeNames {
			if text, ok := probeCommand(out.Probe, "brctl show "+bridgeName, 2*time.Second,
				"brctl", "show", bridgeName); ok {
				ports := parseBrctlPorts(text)
				if len(ports) == 0 {
					continue
				}
				if text, ok := probeCommand(out.Probe, "brctl showmacs "+bridgeName, 2*time.Second,
					"brctl", "showmacs", bridgeName); ok {
					clients := parseBrctlClients(text, ports, wireless, localMACs)
					if len(clients) > 0 {
						for i := range clients {
							clients[i].Interface = canonicalName(clients[i].Interface)
						}
						out.Clients = mergeWiFiClients(out.Clients, clients)
						sources["brctl"] = true
					}
				}
			}
		}
	}
	enrichWiFiClients(out.Clients, ifaceBands, ifaceChannels)
	counts := map[string]int{}
	for _, client := range out.Clients {
		counts[client.Interface]++
	}
	for i := range out.Interfaces {
		out.Interfaces[i].Clients = counts[out.Interfaces[i].Name]
	}
	sort.Slice(out.Clients, func(i, j int) bool {
		if out.Clients[i].SignalDBM == out.Clients[j].SignalDBM {
			return out.Clients[i].MAC < out.Clients[j].MAC
		}
		return out.Clients[i].SignalDBM > out.Clients[j].SignalDBM
	})
	if len(out.Interfaces) == 0 {
		out.Available = false
		out.Error = "未发现无线接口"
	} else {
		out.Available = true
	}
	if len(sources) > 0 {
		names := make([]string, 0, len(sources))
		for name := range sources {
			names = append(names, name)
		}
		sort.Strings(names)
		out.Source = strings.Join(names, "+")
	}
	if out.Available && len(out.Clients) == 0 {
		out.Error = "无线接口已发现，但未读取到客户端（已尝试 ubus / iw / hostapd / iwinfo / bridge）"
	}
	return out
}

func wifiClientsNeedTime(clients []WiFiClient) bool {
	for _, client := range clients {
		if client.ConnectedSeconds == 0 {
			return true
		}
	}
	return false
}

func readHostapdCLI(probe map[string]string, iface string, freq, noise int, byMAC map[string]Device) []WiFiClient {
	variants := [][]string{
		{"-i", iface, "all_sta"},
		{"-p", "/var/run/hostapd", "-i", iface, "all_sta"},
		{"-g", "/var/run/hostapd/global", "-i", iface, "all_sta"},
	}
	for i, args := range variants {
		key := "hostapd_cli " + iface + " all_sta"
		if i > 0 {
			key += fmt.Sprintf(" (variant %d)", i+1)
		}
		text, ok := probeCommand(probe, key, 2*time.Second, "hostapd_cli", args...)
		if !ok {
			continue
		}
		clients := parseHostapdStaList(text, iface, freq, noise, byMAC)
		if len(clients) > 0 {
			return clients
		}
	}
	return nil
}

func hasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func uniqueWiFiInterfaces(ifaces []Interface) []Interface {
	items := wifiInterfaces(ifaces)
	sort.SliceStable(items, func(i, j int) bool {
		masterI := items[i].Master != ""
		masterJ := items[j].Master != ""
		if masterI != masterJ {
			return masterI
		}
		aliasI := strings.HasPrefix(items[i].Name, "wifi")
		aliasJ := strings.HasPrefix(items[j].Name, "wifi")
		if aliasI != aliasJ {
			return !aliasI
		}
		return items[i].Name < items[j].Name
	})
	out := []Interface{}
	seenMAC := map[string]bool{}
	seenName := map[string]bool{}
	for _, item := range items {
		if seenName[item.Name] {
			continue
		}
		if item.MAC != "" && seenMAC[strings.ToLower(item.MAC)] {
			continue
		}
		seenName[item.Name] = true
		if item.MAC != "" {
			seenMAC[strings.ToLower(item.MAC)] = true
		}
		out = append(out, item)
	}
	return out
}

func wifiInterfaces(ifaces []Interface) []Interface {
	items := []Interface{}
	for _, item := range ifaces {
		if item.Kind == "wifi" {
			items = append(items, item)
		}
	}
	return items
}

func probeSet(probe map[string]string, key, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	const maxProbe = 12000
	if len(value) > maxProbe {
		value = value[:maxProbe] + "\n…"
	}
	probe[key] = value
}

func probeCommand(probe map[string]string, key string, timeout time.Duration, name string, args ...string) (string, bool) {
	stdout, stderr, ok := runCommandCapture(timeout, name, args...)
	detail := strings.TrimSpace(stdout)
	errText := strings.TrimSpace(stderr)
	if errText != "" {
		if detail != "" {
			detail += "\n[stderr] " + errText
		} else {
			detail = "[stderr] " + errText
		}
	}
	probeSet(probe, key, detail)
	return stdout, ok
}

func mergeWiFiClients(dst, src []WiFiClient) []WiFiClient {
	index := map[string]int{}
	for i := range dst {
		if dst[i].MAC != "" {
			index[dst[i].MAC] = i
		}
	}
	for _, client := range src {
		if client.MAC == "" {
			continue
		}
		if i, ok := index[client.MAC]; ok {
			mergeWiFiClient(&dst[i], client)
			continue
		}
		index[client.MAC] = len(dst)
		dst = append(dst, client)
	}
	return dst
}

func mergeWiFiClient(dst *WiFiClient, src WiFiClient) {
	if dst.Interface == "" {
		dst.Interface = src.Interface
	}
	if dst.IP == "" {
		dst.IP = src.IP
	}
	if dst.Hostname == "" {
		dst.Hostname = src.Hostname
	}
	if dst.SignalDBM == 0 {
		dst.SignalDBM = src.SignalDBM
	}
	if dst.NoiseDBM == 0 {
		dst.NoiseDBM = src.NoiseDBM
	}
	if dst.SNRDB == 0 {
		dst.SNRDB = src.SNRDB
	}
	if dst.Band == "" {
		dst.Band = src.Band
	}
	if dst.Channel == 0 {
		dst.Channel = src.Channel
	}
	if dst.RateMbps == 0 {
		dst.RateMbps = src.RateMbps
	}
	if dst.RXBytes < src.RXBytes {
		dst.RXBytes = src.RXBytes
	}
	if dst.TXBytes < src.TXBytes {
		dst.TXBytes = src.TXBytes
	}
	if dst.ConnectedSeconds < src.ConnectedSeconds {
		dst.ConnectedSeconds = src.ConnectedSeconds
	}
	if dst.InactiveMillis == 0 || (src.InactiveMillis > 0 && src.InactiveMillis < dst.InactiveMillis) {
		dst.InactiveMillis = src.InactiveMillis
	}
	if dst.Retries < src.Retries {
		dst.Retries = src.Retries
	}
	if dst.Failed < src.Failed {
		dst.Failed = src.Failed
	}
	dst.TrafficAvailable = dst.TrafficAvailable || src.TrafficAvailable
	dst.RetriesAvailable = dst.RetriesAvailable || src.RetriesAvailable
	dst.FailedAvailable = dst.FailedAvailable || src.FailedAvailable
}

func hostapdAnySocket() bool {
	for _, dir := range []string{"/var/run/hostapd", "/tmp/run/hostapd"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if socketExists(filepath.Join(dir, entry.Name())) {
				return true
			}
		}
	}
	for _, path := range []string{"/var/run/hostapd/global", "/var/run/hostapd-global"} {
		if socketExists(path) {
			return true
		}
	}
	return false
}

func socketExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func hostapdControl(iface, command string) (string, bool) {
	for _, path := range []string{
		filepath.Join("/var/run/hostapd", iface),
		filepath.Join("/var/run", "hostapd-"+iface),
		filepath.Join("/tmp/run/hostapd", iface),
	} {
		if socketExists(path) {
			if out, ok := unixgramRequest(path, command); ok {
				return out, true
			}
		}
	}
	for _, path := range []string{"/var/run/hostapd/global", "/var/run/hostapd-global"} {
		if socketExists(path) {
			if out, ok := unixgramGlobalRequest(path, iface, command); ok {
				return out, true
			}
		}
	}
	return "", false
}

func unixgramRequest(path, command string) (string, bool) {
	local := filepath.Join(os.TempDir(), fmt.Sprintf("rm-hostapd-%d-%d", os.Getpid(), time.Now().UnixNano()))
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: local, Net: "unixgram"})
	if err != nil {
		return "", false
	}
	defer conn.Close()
	defer os.Remove(local)
	_ = conn.SetDeadline(time.Now().Add(1200 * time.Millisecond))
	if _, err := conn.WriteToUnix([]byte(command+"\n"), &net.UnixAddr{Name: path, Net: "unixgram"}); err != nil {
		return "", false
	}
	buf := make([]byte, 128*1024)
	n, _, err := conn.ReadFromUnix(buf)
	if err != nil {
		return "", false
	}
	return string(buf[:n]), true
}

func unixgramGlobalRequest(path, iface, command string) (string, bool) {
	local := filepath.Join(os.TempDir(), fmt.Sprintf("rm-hostapd-global-%d-%d", os.Getpid(), time.Now().UnixNano()))
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: local, Net: "unixgram"})
	if err != nil {
		return "", false
	}
	defer conn.Close()
	defer os.Remove(local)
	_ = conn.SetDeadline(time.Now().Add(1200 * time.Millisecond))
	remote := &net.UnixAddr{Name: path, Net: "unixgram"}
	if _, err := conn.WriteToUnix([]byte("INTERFACE "+iface+"\n"), remote); err != nil {
		return "", false
	}
	buf := make([]byte, 128*1024)
	_, _, _ = conn.ReadFromUnix(buf)
	if _, err := conn.WriteToUnix([]byte(command+"\n"), remote); err != nil {
		return "", false
	}
	n, _, err := conn.ReadFromUnix(buf)
	if err != nil {
		return "", false
	}
	return string(buf[:n]), true
}

func parseBrctlPorts(text string) []string {
	ports := []string{}
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		if i == 0 {
			continue
		}
		fields := strings.Fields(raw)
		if len(fields) >= 4 {
			ports = append(ports, fields[3:]...)
		} else if len(fields) == 1 {
			ports = append(ports, fields[0])
		}
	}
	return ports
}

func parseBrctlClients(text string, ports []string, wireless, local map[string]bool) []WiFiClient {
	out := []WiFiClient{}
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		if i == 0 {
			continue
		}
		fields := strings.Fields(raw)
		if len(fields) < 3 || fields[2] == "yes" {
			continue
		}
		port, err := strconv.Atoi(fields[0])
		if err != nil || port < 1 || port > len(ports) {
			continue
		}
		dev := ports[port-1]
		if !wireless[dev] {
			continue
		}
		mac, err := net.ParseMAC(strings.TrimSuffix(fields[1], ":"))
		if err != nil || mac[0]&1 != 0 || local[mac.String()] {
			continue
		}
		out = append(out, WiFiClient{Interface: dev, MAC: mac.String()})
	}
	return out
}

func (s *sampler) collectDevices(network Network, now time.Time) DeviceSummary {
	s.deviceMu.Lock()
	due := s.devicesAt.IsZero() || now.Sub(s.devicesAt) >= 10*time.Second
	if due && !s.deviceLoading {
		s.deviceLoading = true
		localNets := localLANNets(network)
		go func() {
			data := readDevices(localNets)
			s.deviceMu.Lock()
			s.devices = data
			s.devicesAt = time.Now()
			s.deviceLoading = false
			s.deviceMu.Unlock()
		}()
	}
	out := s.devices
	s.deviceMu.Unlock()
	return out
}

func localLANNets(network Network) []*net.IPNet {
	nets := []*net.IPNet{}
	for _, iface := range network.Interfaces {
		if iface.Kind != "bridge" || iface.Name == "br-docker" {
			continue
		}
		_, ipNet, err := net.ParseCIDR(network.IPv4[iface.Name])
		if err == nil {
			nets = append(nets, ipNet)
		}
	}
	return nets
}

func readDevices(localNets []*net.IPNet) DeviceSummary {
	leases := readDHCPLeases()
	arp, arpStates := readARPWithStates()
	conntrack := readText("/proc/net/nf_conntrack")
	if conntrack == "" {
		conntrack = readText("/proc/net/ip_conntrack")
	}
	summary := buildDeviceSummaryWithFilter(arp, leases, conntrack, time.Now().Unix(),
		deviceFilter{LocalNets: localNets, ARPStates: arpStates})
	enrichDeviceLinkSpeeds(&summary)
	enrichDeviceModels(&summary)
	return summary
}

func readDHCPLeases() map[string]dhcpLease {
	out := map[string]dhcpLease{}
	paths := []string{
		"/tmp/dhcp.leases", "/var/lib/misc/dnsmasq.leases",
		"/tmp/udhcpd.leases", "/data/udhcpd/udhcpd.leases",
	}
	for _, path := range paths {
		text := readText(path)
		if text == "" {
			continue
		}
		for _, line := range strings.Split(text, "\n") {
			f := strings.Fields(line)
			if len(f) < 4 {
				continue
			}
			mac, ip, host := strings.ToLower(f[1]), f[2], f[3]
			if !isPrivateIPv4(ip) {
				continue
			}
			if host == "*" || host == "-" {
				host = ""
			}
			out[ip] = dhcpLease{MAC: mac, Hostname: host}
		}
	}
	return out
}

func readARP() map[string]string {
	arp, _ := readARPWithStates()
	return arp
}

func readARPWithStates() (map[string]string, map[string]string) {
	out := map[string]string{}
	states := map[string]string{}
	neighMACs, neighStates := readIPNeigh()
	lines := strings.Split(readText("/proc/net/arp"), "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 || f[3] == "00:00:00:00:00:00" {
			continue
		}
		if f[2] == "0x0" || !isPrivateIPv4(f[0]) {
			continue
		}
		out[f[0]] = strings.ToLower(f[3])
		if state := neighStates[f[0]]; state != "" {
			states[f[0]] = state
		}
	}
	for ip, mac := range neighMACs {
		if _, exists := out[ip]; !exists {
			out[ip] = mac
		}
		if state := neighStates[ip]; state != "" {
			states[ip] = state
		}
	}
	return out, states
}

func readIPNeigh() (map[string]string, map[string]string) {
	if !hasCommand("ip") {
		return map[string]string{}, map[string]string{}
	}
	text, ok := runCommand(2*time.Second, "ip", "neigh", "show")
	if !ok {
		return map[string]string{}, map[string]string{}
	}
	return parseIPNeigh(text)
}

func runCommand(timeout time.Duration, name string, args ...string) (string, bool) {
	stdout, _, ok := runCommandCapture(timeout, name, args...)
	return stdout, ok
}

func runCommandCapture(timeout time.Duration, name string, args ...string) (string, string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := stdout.String()
	return out, stderr.String(), err == nil || strings.TrimSpace(out) != ""
}

func readIWLNoise(iface string, freq int) int {
	text, ok := runCommand(2*time.Second, "iw", "dev", iface, "survey", "dump")
	if !ok {
		return 0
	}
	return parseIWLNoise(text, freq)
}

func buildWANReason(wan string, item *Interface, ipv4 map[string]string) string {
	if wan == "" {
		return "未发现默认路由"
	}
	if item == nil {
		return "WAN 接口不在网络列表"
	}
	if strings.EqualFold(item.State, "down") {
		return "WAN 链路断开"
	}
	if item.State == "" || item.State == "unknown" {
		return "无法读取 WAN 链路状态"
	}
	if ipv4[wan] == "" {
		return "WAN 尚无 IPv4 地址"
	}
	return "正常"
}

func localIPFromAddr(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return "127.0.0.1"
	}
	return host
}

func ensureDataDir(path string) string {
	if path == "" {
		exe, _ := os.Executable()
		path = filepath.Dir(exe)
	}
	_ = os.MkdirAll(path, 0o755)
	return path
}
