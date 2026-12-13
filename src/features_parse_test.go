package main

import "testing"

func TestParseIPNeigh(t *testing.T) {
	text := `192.168.31.9 dev br-lan lladdr d2:24:61:77:ff:2e STALE
10.177.182.51 dev br-lan lladdr 28:16:7f:3a:06:90 FAILED
192.168.31.255 dev br-lan lladdr ff:ff:ff:ff:ff:ff NOARP
192.168.31.77 dev br-lan  FAILED
`
	macs, states := parseIPNeigh(text)
	if macs["192.168.31.9"] != "d2:24:61:77:ff:2e" || states["192.168.31.9"] != "STALE" {
		t.Fatalf("stale entry=%+v %+v", macs, states)
	}
	if macs["10.177.182.51"] != "28:16:7f:3a:06:90" || states["10.177.182.51"] != "FAILED" {
		t.Fatalf("failed entry=%+v %+v", macs, states)
	}
	if _, ok := macs["192.168.31.255"]; ok {
		t.Fatalf("broadcast neighbor should be ignored: %+v", macs)
	}
	if _, ok := macs["192.168.31.77"]; ok {
		t.Fatalf("neighbor without lladdr should be ignored: %+v", macs)
	}
}

func TestParseIWInfo(t *testing.T) {
	text := `phy#0
	Interface wl0
		ifindex 8
		wdev 0x1
		addr 58:41:20:9a:11:04
		ssid RC06-5G
		type AP
		channel 149 (5745 MHz), width: 80 MHz, center1: 5775 MHz
		txpower 23.00 dBm
`
	channel, freq := parseIWInfo(text)
	if channel != 149 || freq != 5745 {
		t.Fatalf("channel=%d freq=%d, want 149/5745", channel, freq)
	}
}

func TestParseIWInfoFreqLine(t *testing.T) {
	channel, freq := parseIWInfo("Interface wl0\n\tfreq: 2412\n")
	if channel != 0 || freq != 2412 {
		t.Fatalf("channel=%d freq=%d, want 0/2412", channel, freq)
	}
}

func TestParseIWLNoiseMatchesFrequency(t *testing.T) {
	text := `Survey data from wl0
	frequency: 2412 MHz [in use]
	noise: -95 dBm
	frequency: 5745 MHz [in use]
	noise: -92 dBm
`
	if got := parseIWLNoise(text, 5745); got != -92 {
		t.Fatalf("noise=%d, want -92", got)
	}
	if got := parseIWLNoise(text, 5180); got != 0 {
		t.Fatalf("unknown frequency noise=%d, want 0", got)
	}
	if got := parseIWLNoise(text, 0); got != -92 {
		t.Fatalf("fallback noise=%d, want -92", got)
	}
}

func TestParseStationDump(t *testing.T) {
	text := `Station aa:bb:cc:dd:ee:01 (on wl0)
	inactive time:	120 ms
	rx bytes:	1048576
	rx packets:	1200
	tx bytes:	524288
	tx packets:	700
	tx retries:	5
	tx failed:	1
	signal:  	-58 [-61, -55] dBm
	connected time:	2310 seconds

Station
Station cc:dd:ee:ff:00:11 (on wl0)
	inactive time:	900 ms
	rx bytes:	2000
	tx bitrate:	72.2 MBit/s
	signal:  	-70 dBm
	noise:  	-93 dBm
	frequency:	2412
	connected time:	12800 seconds
`
	devices := map[string]Device{
		"aa:bb:cc:dd:ee:01": {IP: "192.168.31.101", Hostname: "laptop", MAC: "aa:bb:cc:dd:ee:01"},
	}
	clients := parseStationDump(text, "wl0", 5745, -92, devices)
	if len(clients) != 2 {
		t.Fatalf("clients=%d, want 2: %+v", len(clients), clients)
	}
	first := clients[0]
	if first.MAC != "aa:bb:cc:dd:ee:01" || first.IP != "192.168.31.101" || first.Hostname != "laptop" {
		t.Fatalf("device mapping missing: %+v", first)
	}
	if first.Band != "5G" || first.SignalDBM != -58 || first.NoiseDBM != -92 || first.SNRDB != 34 {
		t.Fatalf("radio metadata=%+v", first)
	}
	if first.RXBytes != 1048576 || first.TXBytes != 524288 || first.ConnectedSeconds != 2310 ||
		first.InactiveMillis != 120 || first.Retries != 5 || first.Failed != 1 ||
		!first.TrafficAvailable || !first.RetriesAvailable || !first.FailedAvailable {
		t.Fatalf("station counters=%+v", first)
	}
	second := clients[1]
	if second.Band != "2.4G" || second.Channel != 1 || second.RateMbps != 72.2 || second.SNRDB != 23 {
		t.Fatalf("second client=%+v", second)
	}
}

func TestParseStationDumpWithoutNoiseDoesNotInventSNR(t *testing.T) {
	text := "Station aa:bb:cc:dd:ee:01\n\tsignal:\t-60 dBm\n"
	clients := parseStationDump(text, "wl0", 0, 0, nil)
	if len(clients) != 1 {
		t.Fatalf("clients=%d, want 1", len(clients))
	}
	if clients[0].SNRDB != 0 || clients[0].NoiseDBM != 0 {
		t.Fatalf("missing noise produced fake values: %+v", clients[0])
	}
}

func TestParseRate(t *testing.T) {
	cases := map[string]float64{
		"866.7 MBit/s VHT-MCS 9": 866.7,
		"72.2 Mbit/s":            72.2,
		"54.0":                   54,
		"":                       0,
	}
	for input, want := range cases {
		if got := parseRate(input); got != want {
			t.Fatalf("parseRate(%q)=%v, want %v", input, got, want)
		}
	}
}

func TestBandAndChannelHelpers(t *testing.T) {
	if got := channelToFrequency(149); got != 5745 {
		t.Fatalf("channelToFrequency(149)=%d", got)
	}
	if got := channelToFrequency(14); got != 2484 {
		t.Fatalf("channelToFrequency(14)=%d", got)
	}
	if bandFromFrequency(2412) != "2.4G" || bandFromFrequency(5745) != "5G" ||
		bandFromFrequency(6115) != "6G" || bandFromFrequency(0) != "" {
		t.Fatal("unexpected band mapping")
	}
	if frequencyToChannel(2442) != 7 || frequencyToChannel(5200) != 40 ||
		frequencyToChannel(5745) != 149 || frequencyToChannel(5955) != 1 ||
		frequencyToChannel(0) != 0 {
		t.Fatal("unexpected frequency-to-channel mapping")
	}
}

func TestParseIwinfoTrafficBothOrders(t *testing.T) {
	rx, tx := parseIwinfoTraffic("TX: 2.5 MBytes, RX: 1.5 MBytes")
	if rx != 1572864 || tx != 2621440 {
		t.Fatalf("tx-first rx=%d tx=%d", rx, tx)
	}
	rx, tx = parseIwinfoTraffic("RX: 4096 Bytes, TX: 2048 Bytes")
	if rx != 4096 || tx != 2048 {
		t.Fatalf("rx-first rx=%d tx=%d", rx, tx)
	}
}

func TestParseIwinfoAssoclist(t *testing.T) {
	text := `aa:bb:cc:dd:ee:01  -52 dBm / -95 dBm (SNR 43)  120 ms ago
	866.7 MBit/s, VHT-MCS 9, 80MHz, short GI
	TX: 2.5 MBytes, RX: 1.5 MBytes
cc:dd:ee:ff:00:11  -70 dBm / -93 dBm (SNR 23)  900 ms ago
	72.2 MBit/s, MCS 7, 20MHz
	RX: 4096 Bytes, TX: 2048 Bytes
`
	devices := map[string]Device{
		"aa:bb:cc:dd:ee:01": {IP: "192.168.31.101", Hostname: "laptop"},
	}
	clients := parseIwinfoAssoclist(text, "wl0", 5180, -96, devices)
	if len(clients) != 2 {
		t.Fatalf("clients=%d, want 2: %+v", len(clients), clients)
	}
	first := clients[0]
	if first.SignalDBM != -52 || first.NoiseDBM != -95 || first.SNRDB != 43 ||
		first.InactiveMillis != 120 || first.RXBytes != 1572864 || first.TXBytes != 2621440 ||
		first.IP != "192.168.31.101" || first.Hostname != "laptop" {
		t.Fatalf("first client=%+v", first)
	}
	if first.Band != "5G" || first.RateMbps != 866.7 {
		t.Fatalf("first radio=%+v", first)
	}
	second := clients[1]
	if second.RXBytes != 4096 || second.TXBytes != 2048 {
		t.Fatalf("second traffic=%+v", second)
	}
}

func TestParseIwinfoQCAAssoclist(t *testing.T) {
	text := `ifname: wl0
ssid: "Example-5G"
channel: 40
noise: -97 dBm
stacount: 1
CLIENT_MAC       |PHY|SECU|RSSI|NOISE|SNR|RX_RATE|RX_UC(pkt)|RX_UC(kbyte)|RX_MC(pkt)|RX_MC(kbyte)|TX_RATE|TX_UC(pkt)|TX_UC(kbyte)|TX_MC(pkt)|TX_MC(kbyte)|IDLE(ms)|MBAND|expected throughput|MLD
AA:BB:CC:DD:EE:05   n WPA2PSK -25 dBm -97 dBm  72     150          0            0    2769913            0       6        756       553448          0            1     3000 0 unknown               0
`
	devices := map[string]Device{
		"aa:bb:cc:dd:ee:05": {IP: "192.168.50.105", Hostname: "camera"},
	}
	clients := parseIwinfoAssoclist(text, "wl0", 5200, -97, devices)
	if len(clients) != 1 {
		t.Fatalf("clients=%d, want 1: %+v", len(clients), clients)
	}
	got := clients[0]
	if got.SignalDBM != -25 || got.NoiseDBM != -97 || got.SNRDB != 72 ||
		got.RateMbps != 6 || got.RXBytes != 0 || got.TXBytes != uint64(553449*1024) ||
		got.InactiveMillis != 3000 || got.Band != "5G" || got.Channel != 40 ||
		!got.TrafficAvailable || got.Hostname != "camera" || got.IP != "192.168.50.105" {
		t.Fatalf("client=%+v", got)
	}
}

func TestParseHostapdStaList(t *testing.T) {
	text := `aa:bb:cc:dd:ee:01
flags=[AUTH][ASSOC][AUTHORIZED]
aid=1
capability=0x411
supported_rates=02 04
signal=-55
rx_packets=100
tx_packets=80
rx_bytes=4096
tx_bytes=2048
connected_time=320
inactive_msec=45
tx_retries=2
tx_failed=1
freq=5745

cc:dd:ee:ff:00:11
flags=[AUTH][ASSOC][AUTHORIZED]
signal=-68
connected_time=90
`
	clients := parseHostapdStaList(text, "wl0", 5180, -95, nil)
	if len(clients) != 2 {
		t.Fatalf("clients=%d, want 2: %+v", len(clients), clients)
	}
	first := clients[0]
	if first.SignalDBM != -55 || first.NoiseDBM != -95 || first.SNRDB != 40 ||
		first.RXBytes != 4096 || first.TXBytes != 2048 || first.ConnectedSeconds != 320 ||
		first.InactiveMillis != 45 || first.Retries != 2 || first.Failed != 1 || first.Band != "5G" {
		t.Fatalf("first client=%+v", first)
	}
}

func TestParseUbusClients(t *testing.T) {
	text := `{
		"freq": 5180,
		"clients": {
			"aa:bb:cc:dd:ee:01": {
				"auth": true,
				"assoc": true,
				"authorized": true,
				"aid": 3,
				"signal": -54,
				"connected_time": 600,
				"inactive": 80,
				"bytes": {"rx": 1572864, "tx": 2621440},
				"rate": {"rx": 433500, "tx": 600000}
			}
		}
	}`
	devices := map[string]Device{
		"aa:bb:cc:dd:ee:01": {IP: "192.168.31.101", Hostname: "phone"},
	}
	clients := parseUbusClients(text, "wl0", 0, -96, devices)
	if len(clients) != 1 {
		t.Fatalf("clients=%d, want 1: %+v", len(clients), clients)
	}
	got := clients[0]
	if got.SignalDBM != -54 || got.NoiseDBM != -96 || got.SNRDB != 42 ||
		got.RateMbps != 600 || got.RXBytes != 1572864 || got.TXBytes != 2621440 ||
		got.ConnectedSeconds != 600 || got.InactiveMillis != 80 || got.Band != "5G" ||
		got.IP != "192.168.31.101" || got.Hostname != "phone" {
		t.Fatalf("client=%+v", got)
	}
}

func TestParseIwinfoRPC(t *testing.T) {
	text := `{
		"results": [{
			"mac": "aa:bb:cc:dd:ee:01",
			"signal": -55,
			"noise": -96,
			"inactive": 56,
			"connected_time": 1234,
			"rx": {"bytes": 4096, "packets": 20, "rate": 433500},
			"tx": {"bytes": 8192, "packets": 30, "rate": 72200, "retries": 5, "failed": 2}
		}]
	}`
	devices := map[string]Device{
		"aa:bb:cc:dd:ee:01": {IP: "192.168.31.101", Hostname: "laptop"},
	}
	clients := parseIwinfoRPC(text, "wl0", 5745, -97, devices)
	if len(clients) != 1 {
		t.Fatalf("clients=%d, want 1: %+v", len(clients), clients)
	}
	got := clients[0]
	if got.SignalDBM != -55 || got.NoiseDBM != -96 || got.SNRDB != 41 ||
		got.RateMbps != 72.2 || got.RXBytes != 4096 || got.TXBytes != 8192 ||
		got.ConnectedSeconds != 1234 || got.InactiveMillis != 56 ||
		got.Retries != 5 || got.Failed != 2 || got.Band != "5G" || got.Channel != 149 ||
		!got.TrafficAvailable || !got.RetriesAvailable || !got.FailedAvailable ||
		got.Hostname != "laptop" || got.IP != "192.168.31.101" {
		t.Fatalf("client=%+v", got)
	}
}

func TestParseBridgeFDB(t *testing.T) {
	text := `aa:bb:cc:dd:ee:00 dev wl0 master br-lan permanent
aa:bb:cc:dd:ee:01 dev wl0 master br-lan
bb:cc:dd:ee:ff:02 dev eth0 master br-lan
cc:dd:ee:ff:00:11 dev wl13 master br-miot
01:00:5e:00:00:01 dev wl0 master br-lan permanent
`
	wireless := map[string]bool{"wl0": true, "wl13": true}
	local := map[string]bool{"aa:bb:cc:dd:ee:00": true}
	clients := parseBridgeFDB(text, wireless, local)
	if len(clients) != 2 {
		t.Fatalf("clients=%d, want 2: %+v", len(clients), clients)
	}
	if clients[0].MAC != "aa:bb:cc:dd:ee:01" || clients[0].Interface != "wl0" {
		t.Fatalf("first client=%+v", clients[0])
	}
	if clients[1].MAC != "cc:dd:ee:ff:00:11" || clients[1].Interface != "wl13" {
		t.Fatalf("second client=%+v", clients[1])
	}
}
