package main

import (
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
)

func TestParseConntrackTuples(t *testing.T) {
	line := "ipv4 2 tcp 6 431999 ESTABLISHED " +
		"src=192.168.50.4 dst=1.1.1.1 sport=41000 dport=443 packets=8 bytes=1200 " +
		"src=1.1.1.1 dst=192.168.50.4 sport=443 dport=41000 packets=12 bytes=3400 mark=0 use=1"
	tuples := parseConntrackTuples(line)
	if len(tuples) != 2 {
		t.Fatalf("tuples=%d, want 2: %+v", len(tuples), tuples)
	}
	if tuples[0].src != "192.168.50.4" || tuples[0].dst != "1.1.1.1" ||
		tuples[0].sport != "41000" || tuples[0].dport != "443" || tuples[0].bytes != 1200 {
		t.Fatalf("upload tuple=%+v", tuples[0])
	}
	if tuples[1].src != "1.1.1.1" || tuples[1].dst != "192.168.50.4" ||
		tuples[1].sport != "443" || tuples[1].dport != "41000" || tuples[1].bytes != 3400 {
		t.Fatalf("download tuple=%+v", tuples[1])
	}
}

func TestBuildDeviceSummarySeparatesLANAndRoutedPeers(t *testing.T) {
	arp := map[string]string{
		"192.168.50.4":  "aa:bb:cc:dd:ee:04",
		"192.168.50.20": "aa:bb:cc:dd:ee:20",
	}
	leases := map[string]dhcpLease{
		"192.168.50.4":  {MAC: "aa:bb:cc:dd:ee:04", Hostname: "phone"},
		"192.168.50.15": {MAC: "aa:bb:cc:dd:ee:15", Hostname: "laptop"},
	}
	conntrack := "ipv4 2 tcp 6 431999 ESTABLISHED " +
		"src=192.168.50.4 dst=1.1.1.1 sport=41000 dport=443 packets=8 bytes=1200 " +
		"src=1.1.1.1 dst=192.168.50.4 sport=443 dport=41000 packets=12 bytes=3400\n" +
		"ipv4 2 tcp 6 431999 ESTABLISHED " +
		"src=10.20.30.40 dst=172.31.0.10 sport=50000 dport=8443 packets=2 bytes=300 " +
		"src=172.31.0.10 dst=10.20.30.40 sport=8443 dport=50000 packets=2 bytes=500\n"

	summary := buildDeviceSummary(arp, leases, conntrack, 1760000000)
	byIP := map[string]Device{}
	for _, device := range summary.Devices {
		byIP[device.IP] = device
	}

	phone := byIP["192.168.50.4"]
	if phone.Scope != "lan" || phone.Hostname != "phone" ||
		!reflect.DeepEqual(phone.Sources, []string{"arp", "dhcp", "conntrack"}) {
		t.Fatalf("direct phone=%+v", phone)
	}
	if phone.Connections != 1 || phone.Upload != 1200 || phone.Download != 3400 ||
		phone.Total != 4600 || phone.Ports != 1 {
		t.Fatalf("phone counters=%+v", phone)
	}
	if byIP["192.168.50.15"].Scope != "lan" || byIP["192.168.50.20"].Scope != "lan" {
		t.Fatalf("DHCP/ARP-only devices not direct: %+v", byIP)
	}

	for _, ip := range []string{"10.20.30.40", "172.31.0.10"} {
		device := byIP[ip]
		if device.Scope != "routed" || device.MAC != "" || device.Hostname != "" ||
			!reflect.DeepEqual(device.Sources, []string{"conntrack"}) {
			t.Fatalf("routed peer %s=%+v", ip, device)
		}
		if device.Connections != 1 {
			t.Fatalf("routed peer connections %s=%d", ip, device.Connections)
		}
	}
}

func TestBuildDeviceSummaryReportsNoInputs(t *testing.T) {
	summary := buildDeviceSummary(nil, nil, "", 1760000000)
	if summary.Available || summary.Error == "" || len(summary.Devices) != 0 {
		t.Fatalf("unexpected empty summary: %+v", summary)
	}
}

func TestBuildDeviceSummaryCountsDownloadWithSNATReply(t *testing.T) {
	conntrack := "ipv4 2 tcp 6 114 ESTABLISHED " +
		"src=192.168.31.20 dst=1.1.1.1 sport=50000 dport=443 packets=10 bytes=1200 " +
		"src=1.1.1.1 dst=203.0.113.10 sport=443 dport=50000 packets=20 bytes=3400 " +
		"[ASSURED] mark=0 use=1"
	summary := buildDeviceSummary(
		map[string]string{"192.168.31.20": "aa:bb:cc:dd:ee:20"},
		map[string]dhcpLease{"192.168.31.20": {MAC: "aa:bb:cc:dd:ee:20", Hostname: "phone"}},
		conntrack, 1760000000)
	phone := summary.Devices[0]
	if phone.Download != 3400 || phone.Upload != 1200 || phone.Total != 4600 ||
		phone.Connections != 1 || phone.Ports != 1 {
		t.Fatalf("NAT download was not attributed: %+v", phone)
	}
}

func TestBuildDeviceSummaryIgnoresUDPPeerPortsForScan(t *testing.T) {
	var conntrack strings.Builder
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&conntrack,
			"ipv4 2 udp 17 30 src=192.168.50.4 dst=203.0.113.20 sport=8526 dport=%d\n",
			10000+i)
	}

	summary := buildDeviceSummary(
		map[string]string{"192.168.50.4": "aa:bb:cc:dd:ee:04"},
		map[string]dhcpLease{"192.168.50.4": {MAC: "aa:bb:cc:dd:ee:04", Hostname: "phone"}},
		conntrack.String(), 1760000000)
	phone := summary.Devices[0]

	if phone.Ports != 120 {
		t.Fatalf("ports=%d, want 120", phone.Ports)
	}
	if phone.ScanSuspect || summary.ScanHint != "" {
		t.Fatalf("UDP peer ports should not be reported as a scan: %+v", summary)
	}
}

func TestBuildDeviceSummaryDetectsTCPPortScan(t *testing.T) {
	var conntrack strings.Builder
	for i := 0; i < 90; i++ {
		fmt.Fprintf(&conntrack,
			"ipv4 2 tcp 6 100 SYN_SENT src=192.168.50.4 dst=203.0.113.50 sport=%d dport=%d\n",
			40000+i, 1+i)
	}

	summary := buildDeviceSummary(
		map[string]string{"192.168.50.4": "aa:bb:cc:dd:ee:04"},
		map[string]dhcpLease{"192.168.50.4": {MAC: "aa:bb:cc:dd:ee:04", Hostname: "phone"}},
		conntrack.String(), 1760000000)
	phone := summary.Devices[0]

	if !phone.ScanSuspect {
		t.Fatalf("TCP port scan was not detected: %+v", summary)
	}
	if !strings.Contains(summary.ScanHint, "203.0.113.50") || !strings.Contains(summary.ScanHint, "TCP") {
		t.Fatalf("unexpected scan hint: %q", summary.ScanHint)
	}
}

func TestBuildDeviceSummaryIgnoresManyDestinationsOnOnePort(t *testing.T) {
	var conntrack strings.Builder
	for i := 0; i < 220; i++ {
		fmt.Fprintf(&conntrack,
			"ipv4 2 tcp 6 100 ESTABLISHED src=192.168.50.4 dst=198.51.100.%d sport=%d dport=443\n",
			i%254+1, 30000+i)
	}

	summary := buildDeviceSummary(
		map[string]string{"192.168.50.4": "aa:bb:cc:dd:ee:04"},
		map[string]dhcpLease{"192.168.50.4": {MAC: "aa:bb:cc:dd:ee:04", Hostname: "phone"}},
		conntrack.String(), 1760000000)
	phone := summary.Devices[0]

	if phone.Connections < scanConnectionThreshold {
		t.Fatalf("test requires at least %d connections, got %d", scanConnectionThreshold, phone.Connections)
	}
	if phone.ScanSuspect || summary.ScanHint != "" {
		t.Fatalf("many destinations on one port should not be reported as a scan: %+v", summary)
	}
}

func TestBuildDeviceSummaryFiltersStaleARPOnly(t *testing.T) {
	_, lan, err := net.ParseCIDR("192.168.31.0/24")
	if err != nil {
		t.Fatal(err)
	}
	summary := buildDeviceSummaryWithFilter(
		map[string]string{
			"192.168.31.9":  "d2:24:61:77:ff:2e",
			"192.168.31.10": "aa:bb:cc:dd:ee:10",
		},
		nil, "", 1760000000,
		deviceFilter{
			LocalNets: []*net.IPNet{lan},
			ARPStates: map[string]string{
				"192.168.31.9":  "STALE",
				"192.168.31.10": "REACHABLE",
			},
		})
	byIP := map[string]Device{}
	for _, device := range summary.Devices {
		byIP[device.IP] = device
	}
	if _, ok := byIP["192.168.31.9"]; ok {
		t.Fatalf("stale ARP-only device should be hidden: %+v", summary.Devices)
	}
	if _, ok := byIP["192.168.31.10"]; !ok {
		t.Fatalf("reachable ARP device should remain: %+v", summary.Devices)
	}
}

func TestBuildDeviceSummaryHidesOffLANARPOnly(t *testing.T) {
	_, lan, err := net.ParseCIDR("192.168.31.0/24")
	if err != nil {
		t.Fatal(err)
	}
	summary := buildDeviceSummaryWithFilter(
		map[string]string{"10.177.182.51": "28:16:7f:3a:06:90"},
		nil, "", 1760000000,
		deviceFilter{
			LocalNets: []*net.IPNet{lan},
			ARPStates: map[string]string{"10.177.182.51": "REACHABLE"},
		})
	if len(summary.Devices) != 0 {
		t.Fatalf("off-LAN ARP-only device should be hidden: %+v", summary.Devices)
	}
}

func TestBuildDeviceSummaryKeepsDHCPDeviceWithStaleARP(t *testing.T) {
	_, lan, err := net.ParseCIDR("192.168.31.0/24")
	if err != nil {
		t.Fatal(err)
	}
	mac := "aa:bb:cc:dd:ee:20"
	summary := buildDeviceSummaryWithFilter(
		map[string]string{"192.168.31.20": mac},
		map[string]dhcpLease{"192.168.31.20": {MAC: mac, Hostname: "idle-phone"}},
		"", 1760000000,
		deviceFilter{
			LocalNets: []*net.IPNet{lan},
			ARPStates: map[string]string{"192.168.31.20": "STALE"},
		})
	if len(summary.Devices) != 1 || summary.Devices[0].Hostname != "idle-phone" {
		t.Fatalf("DHCP device with stale ARP should remain: %+v", summary.Devices)
	}
	device := summary.Devices[0]
	if hasSource(device.Sources, "arp") {
		t.Fatalf("stale ARP must not be recorded as online evidence: %+v", device)
	}
	if !hasSource(device.Sources, "dhcp") || device.LastSeen != 0 {
		t.Fatalf("stale DHCP device should only retain lease evidence: %+v", device)
	}
}
