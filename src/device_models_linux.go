//go:build linux

package main

import (
	"net"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	modelDiscoveryInterval = 2 * time.Minute
	modelRecordTTL         = 24 * time.Hour
	modelIPOnlyTTL         = 10 * time.Minute
)

var modelDiscoveryCache = struct {
	sync.Mutex
	byIP      map[string]deviceModelRecord
	byMAC     map[string]deviceModelRecord
	scannedAt time.Time
}{
	byIP:  map[string]deviceModelRecord{},
	byMAC: map[string]deviceModelRecord{},
}

func enrichDeviceModels(summary *DeviceSummary) {
	if summary == nil || len(summary.Devices) == 0 {
		return
	}
	now := time.Now()
	modelDiscoveryCache.Lock()
	defer modelDiscoveryCache.Unlock()

	if modelDiscoveryCache.scannedAt.IsZero() || now.Sub(modelDiscoveryCache.scannedAt) >= modelDiscoveryInterval {
		observations := scanLocalDeviceModels(2500 * time.Millisecond)
		mergeDeviceModelObservations(summary, observations, now)
		modelDiscoveryCache.scannedAt = now
	}
	pruneDeviceModelCache(now)
	linkDeviceModelsToMACs(summary, now.Unix())
	applyDeviceModels(summary, modelDiscoveryCache.byIP, modelDiscoveryCache.byMAC)
}

func mergeDeviceModelObservations(summary *DeviceSummary, observations []deviceModelObservation, now time.Time) {
	deviceByIP := map[string]Device{}
	if summary != nil {
		for _, device := range summary.Devices {
			if device.IP != "" {
				deviceByIP[device.IP] = device
			}
		}
	}
	for _, observation := range observations {
		ip := strings.TrimSpace(observation.IP)
		if !isPrivateIPv4(ip) || observation.Model == "" {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(observation.MAC))
		if !macAddressPattern.MatchString(mac) {
			mac = ""
		}
		if device, ok := deviceByIP[ip]; ok {
			deviceMAC := strings.ToLower(strings.TrimSpace(device.MAC))
			if macAddressPattern.MatchString(deviceMAC) {
				mac = deviceMAC
			}
		}
		record := deviceModelRecord{
			Model: observation.Model, ModelID: observation.ModelID,
			Source: observation.Source, MAC: mac, SeenAt: now.Unix(),
		}
		updateModelCacheRecord(modelDiscoveryCache.byIP, ip, record)
		if mac != "" {
			updateModelCacheRecord(modelDiscoveryCache.byMAC, mac, record)
		}
	}
}

func updateModelCacheRecord(cache map[string]deviceModelRecord, key string, record deviceModelRecord) {
	current, exists := cache[key]
	if exists && modelSourcePriority(current.Source) > modelSourcePriority(record.Source) {
		return
	}
	if exists && record.MAC == "" && current.MAC != "" {
		record.MAC = current.MAC
	}
	cache[key] = record
}

func modelSourcePriority(source string) int {
	switch source {
	case modelSourceMDNS:
		return 3
	case "miio":
		return 2
	case modelSourceHostname:
		return 1
	default:
		return 0
	}
}

func pruneDeviceModelCache(now time.Time) {
	nowUnix := now.Unix()
	for key, record := range modelDiscoveryCache.byIP {
		ttl := int64(modelRecordTTL / time.Second)
		if record.MAC == "" {
			ttl = int64(modelIPOnlyTTL / time.Second)
		}
		if nowUnix-record.SeenAt > ttl {
			delete(modelDiscoveryCache.byIP, key)
		}
	}
	for key, record := range modelDiscoveryCache.byMAC {
		if nowUnix-record.SeenAt > int64(modelRecordTTL/time.Second) {
			delete(modelDiscoveryCache.byMAC, key)
		}
	}
}

func linkDeviceModelsToMACs(summary *DeviceSummary, nowUnix int64) {
	for _, device := range summary.Devices {
		mac := strings.ToLower(strings.TrimSpace(device.MAC))
		if mac == "" || device.IP == "" {
			continue
		}
		record, ok := modelDiscoveryCache.byIP[device.IP]
		if !ok || (record.MAC != "" && !strings.EqualFold(record.MAC, mac)) {
			continue
		}
		record.MAC = mac
		record.SeenAt = nowUnix
		modelDiscoveryCache.byIP[device.IP] = record
		updateModelCacheRecord(modelDiscoveryCache.byMAC, mac, record)
	}
}

func scanLocalDeviceModels(timeout time.Duration) []deviceModelObservation {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	query := buildMDNSQuery("_miio._udp.local")
	deadline := time.Now().Add(timeout)
	results := make(chan []deviceModelObservation, 64)
	var wg sync.WaitGroup

	for i := range ifaces {
		iface := ifaces[i]
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") || name == "br-docker" {
			continue
		}
		conn, err := net.ListenMulticastUDP("udp4", &iface, group)
		if err != nil {
			continue
		}
		if ipv4 := firstInterfaceIPv4(iface); ipv4 != nil {
			setMulticastInterface(conn, ipv4)
		}
		_ = conn.SetReadBuffer(64 * 1024)
		_ = conn.SetReadDeadline(deadline)
		wg.Add(1)
		go func(conn *net.UDPConn) {
			defer wg.Done()
			defer conn.Close()
			buffer := make([]byte, 12000)
			for {
				n, addr, err := conn.ReadFromUDP(buffer)
				if err != nil {
					return
				}
				if observations := parseMDNSResponse(buffer[:n], addr.IP); len(observations) > 0 {
					results <- observations
				}
			}
		}(conn)
		_, _ = conn.WriteToUDP(query, group)
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	byIP := map[string]deviceModelObservation{}
	for batch := range results {
		for _, observation := range batch {
			current, exists := byIP[observation.IP]
			if !exists || modelSourcePriority(observation.Source) > modelSourcePriority(current.Source) {
				byIP[observation.IP] = observation
			}
		}
	}
	out := make([]deviceModelObservation, 0, len(byIP))
	for _, observation := range byIP {
		out = append(out, observation)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

func firstInterfaceIPv4(iface net.Interface) net.IP {
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	for _, addr := range addrs {
		var ip net.IP
		switch value := addr.(type) {
		case *net.IPNet:
			ip = value.IP
		case *net.IPAddr:
			ip = value.IP
		}
		if ipv4 := ip.To4(); ipv4 != nil && ipv4.IsPrivate() {
			return ipv4
		}
	}
	return nil
}

func setMulticastInterface(conn *net.UDPConn, ipv4 net.IP) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	var address [4]byte
	copy(address[:], ipv4.To4())
	_ = raw.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, address)
	})
}
