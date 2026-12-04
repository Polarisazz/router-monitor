package main

import (
	"reflect"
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
