package main

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
)

const (
	scanPortThreshold       = 80
	scanConnectionThreshold = 200
)

type dhcpLease struct {
	MAC      string
	Hostname string
}

type scanPeerStats struct {
	Ports       map[string]bool
	Connections int
}

type deviceFilter struct {
	LocalNets []*net.IPNet
	ARPStates map[string]string
}

func buildDeviceSummary(arp map[string]string, leases map[string]dhcpLease, conntrack string, now int64) DeviceSummary {
	return buildDeviceSummaryWithFilter(arp, leases, conntrack, now, deviceFilter{})
}

func buildDeviceSummaryWithFilter(arp map[string]string, leases map[string]dhcpLease, conntrack string, now int64, filter deviceFilter) DeviceSummary {
	out := DeviceSummary{Devices: []Device{}, Top: []Device{}, Available: true, UpdatedAt: now}
	items := map[string]*Device{}
	ports := map[string]map[string]bool{}
	scanPeers := map[string]map[string]*scanPeerStats{}
	add := func(ip string) *Device {
		if !isPrivateIPv4(ip) {
			return nil
		}
		if d := items[ip]; d != nil {
			return d
		}
		d := &Device{IP: ip}
		items[ip] = d
		return d
	}
	addSource := func(d *Device, source string) {
		if d == nil {
			return
		}
		for _, existing := range d.Sources {
			if existing == source {
				return
			}
		}
		d.Sources = append(d.Sources, source)
	}

	for ip, mac := range arp {
		if len(filter.LocalNets) > 0 && !ipInNets(ip, filter.LocalNets) {
			continue
		}
		if d := add(ip); d != nil {
			d.MAC = mac
			d.Scope = "lan"
			d.LastSeen = now
			addSource(d, "arp")
		}
	}
	for ip, lease := range leases {
		d := add(ip)
		if d == nil {
			continue
		}
		if d.MAC == "" {
			d.MAC = lease.MAC
		}
		d.Hostname = lease.Hostname
		d.Scope = "lan"
		addSource(d, "dhcp")
	}

	if conntrack != "" {
		for _, line := range strings.Split(conntrack, "\n") {
			tuples := parseConntrackTuples(line)
			if len(tuples) == 0 {
				continue
			}
			isTCP := parseConntrackProtocol(line) == "tcp"
			touched := map[string]bool{}
			if ip, download, upload, ok := pairedDeviceFlow(tuples); ok {
				if device := add(ip); device != nil {
					device.Download += download
					device.Upload += upload
					touched[ip] = true
					for _, tuple := range tuples {
						if tuple.src == ip {
							addDevicePort(ports, ip, tuple.dport)
							if isTCP {
								addScanPeer(scanPeers, ip, tuple.dst, tuple.dport)
							}
							break
						}
						if tuple.dst == ip {
							addDevicePort(ports, ip, tuple.sport)
							break
						}
					}
				}
				for touchedIP := range touched {
					if device := add(touchedIP); device != nil {
						device.Connections++
						device.LastSeen = now
						addSource(device, "conntrack")
					}
				}
				continue
			}
			for index, tuple := range tuples {
				srcPrivate := isPrivateIPv4(tuple.src)
				dstPrivate := isPrivateIPv4(tuple.dst)
				switch {
				case srcPrivate && !dstPrivate:
					touched[tuple.src] = true
					addDevicePort(ports, tuple.src, tuple.dport)
					if index == 0 && isTCP {
						addScanPeer(scanPeers, tuple.src, tuple.dst, tuple.dport)
					}
					if d := add(tuple.src); d != nil {
						d.Upload += tuple.bytes
					}
				case dstPrivate && !srcPrivate:
					touched[tuple.dst] = true
					addDevicePort(ports, tuple.dst, tuple.sport)
					if d := add(tuple.dst); d != nil {
						d.Download += tuple.bytes
					}
				case srcPrivate && dstPrivate:
					touched[tuple.src] = true
					touched[tuple.dst] = true
					addDevicePort(ports, tuple.src, tuple.dport)
					if index == 0 && isTCP {
						addScanPeer(scanPeers, tuple.src, tuple.dst, tuple.dport)
					}
				}
			}
			for ip := range touched {
				if d := add(ip); d != nil {
					d.Connections++
					d.LastSeen = now
					addSource(d, "conntrack")
				}
			}
		}
	}
	for ip, d := range items {
		if len(d.Sources) == 1 && d.Sources[0] == "arp" && !arpStateOnline(filter.ARPStates[ip]) {
			continue
		}
		if lease, ok := leases[ip]; ok && d.Hostname == "" {
			d.Hostname = lease.Hostname
		}
		d.Ports = len(ports[ip])
		d.Total = d.Download + d.Upload
		scanPeer, scanPorts, scanConnections := suspiciousScanPeer(scanPeers[ip])
		d.ScanSuspect = scanPeer != ""
		if d.Scope == "" {
			d.Scope = "routed"
		}
		if d.ScanSuspect && out.ScanHint == "" {
			out.ScanHint = fmt.Sprintf("%s（%s）对 %s 的 TCP 目标端口 %d 个、连接 %d 条，疑似端口扫描",
				d.IP, fallback(d.Hostname, d.MAC), scanPeer, scanPorts, scanConnections)
		}
		out.Devices = append(out.Devices, *d)
	}
	if conntrack == "" && len(arp) == 0 && len(leases) == 0 {
		out.Available = false
		out.Error = "未找到 ARP、DHCP 或 conntrack 数据"
	}
	sort.Slice(out.Devices, func(i, j int) bool {
		if out.Devices[i].Total != out.Devices[j].Total {
			return out.Devices[i].Total > out.Devices[j].Total
		}
		return out.Devices[i].Connections > out.Devices[j].Connections
	})
	out.Top = append(out.Top, out.Devices...)
	if len(out.Top) > 12 {
		out.Top = out.Top[:12]
	}
	return out
}

func arpStateOnline(state string) bool {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "STALE", "FAILED", "INCOMPLETE", "NOARP":
		return false
	default:
		return true
	}
}

func ipInNets(value string, nets []*net.IPNet) bool {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return false
	}
	for _, network := range nets {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

type conntrackTuple struct {
	src   string
	dst   string
	sport string
	dport string
	bytes uint64
}

func parseConntrackTuples(line string) []conntrackTuple {
	var tuples []conntrackTuple
	var current conntrackTuple
	hasSrc := false
	flush := func() {
		if current.src != "" && current.dst != "" {
			tuples = append(tuples, current)
		}
		current = conntrackTuple{}
		hasSrc = false
	}
	for _, field := range strings.Fields(line) {
		switch {
		case strings.HasPrefix(field, "src="):
			if hasSrc {
				flush()
			}
			current.src = strings.TrimPrefix(field, "src=")
			hasSrc = true
		case strings.HasPrefix(field, "dst="):
			current.dst = strings.TrimPrefix(field, "dst=")
		case strings.HasPrefix(field, "sport="):
			current.sport = strings.TrimPrefix(field, "sport=")
		case strings.HasPrefix(field, "dport="):
			current.dport = strings.TrimPrefix(field, "dport=")
		case strings.HasPrefix(field, "bytes="):
			current.bytes, _ = strconv.ParseUint(strings.TrimPrefix(field, "bytes="), 10, 64)
		}
	}
	flush()
	return tuples
}

func pairedDeviceFlow(tuples []conntrackTuple) (string, uint64, uint64, bool) {
	if len(tuples) == 0 {
		return "", 0, 0, false
	}
	limit := len(tuples)
	if limit > 2 {
		limit = 2
	}
	for index := 0; index < limit; index++ {
		tuple := tuples[index]
		srcTracked := isTrackedDeviceIPv4(tuple.src)
		dstTracked := isTrackedDeviceIPv4(tuple.dst)
		if srcTracked == dstTracked {
			continue
		}
		var ip string
		var download, upload uint64
		if srcTracked {
			ip = tuple.src
			upload = tuple.bytes
		} else {
			ip = tuple.dst
			download = tuple.bytes
		}
		if len(tuples) > 1 {
			other := tuples[0]
			if index == 0 {
				other = tuples[1]
			}
			if srcTracked {
				download = other.bytes
			} else {
				upload = other.bytes
			}
		}
		return ip, download, upload, true
	}
	return "", 0, 0, false
}

func parseConntrackProtocol(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return ""
	}
	return fields[2]
}

func addScanPeer(peers map[string]map[string]*scanPeerStats, device, peer, port string) {
	if device == "" || peer == "" || port == "" {
		return
	}
	if peers[device] == nil {
		peers[device] = map[string]*scanPeerStats{}
	}
	stats := peers[device][peer]
	if stats == nil {
		stats = &scanPeerStats{Ports: map[string]bool{}}
		peers[device][peer] = stats
	}
	stats.Connections++
	stats.Ports[port] = true
}

func suspiciousScanPeer(peers map[string]*scanPeerStats) (string, int, int) {
	bestPeer := ""
	bestPorts := 0
	bestConnections := 0
	for peer, stats := range peers {
		ports := len(stats.Ports)
		if ports < scanPortThreshold && stats.Connections < scanConnectionThreshold {
			continue
		}
		if bestPeer == "" || ports > bestPorts || (ports == bestPorts && stats.Connections > bestConnections) {
			bestPeer = peer
			bestPorts = ports
			bestConnections = stats.Connections
		}
	}
	return bestPeer, bestPorts, bestConnections
}

func addDevicePort(ports map[string]map[string]bool, ip, port string) {
	if port == "" {
		return
	}
	if ports[ip] == nil {
		ports[ip] = map[string]bool{}
	}
	ports[ip][port] = true
}

func isPrivateIPv4(value string) bool {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	return ip4[0] == 10 ||
		(ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) ||
		(ip4[0] == 192 && ip4[1] == 168) ||
		(ip4[0] == 169 && ip4[1] == 254)
}

func fallback(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return "-"
}
