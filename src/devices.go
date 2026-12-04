package main

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
)

type dhcpLease struct {
	MAC      string
	Hostname string
}

func buildDeviceSummary(arp map[string]string, leases map[string]dhcpLease, conntrack string, now int64) DeviceSummary {
	out := DeviceSummary{Devices: []Device{}, Top: []Device{}, Available: true, UpdatedAt: now}
	items := map[string]*Device{}
	ports := map[string]map[string]bool{}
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
			touched := map[string]bool{}
			for _, tuple := range tuples {
				srcPrivate := isPrivateIPv4(tuple.src)
				dstPrivate := isPrivateIPv4(tuple.dst)
				switch {
				case srcPrivate && !dstPrivate:
					touched[tuple.src] = true
					addDevicePort(ports, tuple.src, tuple.dport)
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
		if lease, ok := leases[ip]; ok && d.Hostname == "" {
			d.Hostname = lease.Hostname
		}
		d.Ports = len(ports[ip])
		d.Total = d.Download + d.Upload
		d.ScanSuspect = d.Connections >= 200 || d.Ports >= 80
		if d.Scope == "" {
			d.Scope = "routed"
		}
		if d.ScanSuspect && out.ScanHint == "" {
			out.ScanHint = fmt.Sprintf("%s（%s）连接数 %d、目标端口 %d，疑似扫描", d.IP, fallback(d.Hostname, d.MAC), d.Connections, d.Ports)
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
