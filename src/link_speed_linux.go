//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func enrichDeviceLinkSpeeds(summary *DeviceSummary) {
	if summary == nil || len(summary.Devices) == 0 {
		return
	}
	bridges, speeds := readBridgePorts()
	if len(bridges) == 0 || len(speeds) == 0 {
		return
	}
	macPort := bridgeFDBPorts(bridges)
	if len(macPort) == 0 {
		return
	}
	for i := range summary.Devices {
		device := &summary.Devices[i]
		if device.MAC == "" {
			continue
		}
		port := macPort[strings.ToLower(device.MAC)]
		if port == "" {
			continue
		}
		if speed := speeds[port]; speed > 0 {
			device.LinkSpeedMbps = speed
			device.LinkPort = port
		}
	}
}

func bridgeFDBPorts(bridges []string) map[string]string {
	ports := map[string]bool{}
	for _, bridge := range bridges {
		for _, port := range bridgePorts(bridge) {
			ports[port] = true
		}
	}
	out := map[string]string{}
	if hasCommand("bridge") {
		if text, ok := runCommand(3*time.Second, "bridge", "fdb", "show"); ok {
			for mac, port := range parseBridgeFDBPorts(text, ports) {
				out[mac] = port
			}
		}
	}
	if len(out) > 0 || !hasCommand("brctl") {
		return out
	}
	for _, bridge := range bridges {
		show, ok := runCommand(2*time.Second, "brctl", "show", bridge)
		if !ok {
			continue
		}
		portNumbers := parseBrctlPorts(show)
		if len(portNumbers) == 0 {
			continue
		}
		text, ok := runCommand(2*time.Second, "brctl", "showmacs", bridge)
		if !ok {
			continue
		}
		for mac, port := range parseBrctlFDBPorts(text, portNumbers) {
			out[mac] = port
		}
	}
	return out
}

func readBridgePorts() ([]string, map[string]int) {
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return nil, nil
	}
	bridges := []string{}
	speeds := map[string]int{}
	for _, entry := range entries {
		name := entry.Name()
		if _, err := os.Stat(filepath.Join("/sys/class/net", name, "bridge")); err != nil {
			continue
		}
		bridges = append(bridges, name)
		for _, port := range bridgePorts(name) {
			if _, seen := speeds[port]; seen {
				continue
			}
			if speed := readLinkSpeed(port); speed > 0 {
				speeds[port] = speed
			}
		}
	}
	return bridges, speeds
}

func bridgePorts(bridge string) []string {
	entries, err := os.ReadDir(filepath.Join("/sys/class/net", bridge, "brif"))
	if err != nil {
		return nil
	}
	ports := make([]string, 0, len(entries))
	for _, entry := range entries {
		ports = append(ports, entry.Name())
	}
	return ports
}

func readLinkSpeed(name string) int {
	data, err := os.ReadFile(filepath.Join("/sys/class/net", name, "speed"))
	if err != nil {
		return 0
	}
	speed, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || speed <= 0 || speed > 1000000 {
		return 0
	}
	return speed
}
