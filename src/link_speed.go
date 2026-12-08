package main

import (
	"net"
	"strconv"
	"strings"
)

// parseBridgeFDBPorts maps device MACs to bridge ports from `bridge fdb show`.
// Only entries whose output device is a real bridge port are kept.
func parseBridgeFDBPorts(text string, ports map[string]bool) map[string]string {
	out := map[string]string{}
	for _, raw := range strings.Split(text, "\n") {
		fields := strings.Fields(raw)
		if len(fields) < 3 {
			continue
		}
		mac, err := net.ParseMAC(strings.TrimSuffix(fields[0], ":"))
		if err != nil || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
			continue
		}
		dev := ""
		for i := 1; i+1 < len(fields); i++ {
			if fields[i] == "dev" {
				dev = fields[i+1]
				break
			}
		}
		if !ports[dev] {
			continue
		}
		out[mac.String()] = dev
	}
	return out
}

// parseBrctlFDBPorts maps device MACs to bridge ports from `brctl showmacs`.
// portNumbers follows the interface order printed by `brctl show`.
func parseBrctlFDBPorts(text string, portNumbers []string) map[string]string {
	out := map[string]string{}
	for i, raw := range strings.Split(text, "\n") {
		if i == 0 {
			continue
		}
		fields := strings.Fields(raw)
		if len(fields) < 3 || fields[2] == "yes" {
			continue
		}
		port, err := strconv.Atoi(fields[0])
		if err != nil || port < 1 || port > len(portNumbers) {
			continue
		}
		mac, err := net.ParseMAC(strings.TrimSuffix(fields[1], ":"))
		if err != nil || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
			continue
		}
		out[mac.String()] = portNumbers[port-1]
	}
	return out
}
