package main

import "testing"

func TestParseBridgeFDBPorts(t *testing.T) {
	text := "" +
		"10:ff:e0:85:62:81 dev eth0 master br-lan permanent\n" +
		"33:33:00:00:00:01 dev br-lan self permanent\n" +
		"aa:bb:cc:dd:ee:01 dev wl0 master br-lan\n" +
		"aa:bb:cc:dd:ee:02 dev eth9 master br-lan\n"
	ports := map[string]bool{"eth0": true, "wl0": true}
	got := parseBridgeFDBPorts(text, ports)
	if got["10:ff:e0:85:62:81"] != "eth0" {
		t.Fatalf("wired port not mapped: %+v", got)
	}
	if got["aa:bb:cc:dd:ee:01"] != "wl0" {
		t.Fatalf("wireless port not mapped: %+v", got)
	}
	if _, ok := got["aa:bb:cc:dd:ee:02"]; ok {
		t.Fatalf("unknown port should be ignored: %+v", got)
	}
	if _, ok := got["33:33:00:00:00:01"]; ok {
		t.Fatalf("multicast entry should be ignored: %+v", got)
	}
}

func TestParseBrctlFDBPorts(t *testing.T) {
	text := "" +
		"port no\tmac addr\t\tis local?\tageing timer\n" +
		"  2\t10:ff:e0:85:62:81\tno\t\t3.14\n" +
		"  1\taa:bb:cc:dd:ee:01\tyes\t\t0.00\n"
	got := parseBrctlFDBPorts(text, []string{"eth0", "eth1", "eth2"})
	if got["10:ff:e0:85:62:81"] != "eth1" {
		t.Fatalf("unexpected brctl mapping: %+v", got)
	}
	if _, ok := got["aa:bb:cc:dd:ee:01"]; ok {
		t.Fatalf("local brctl entry should be ignored: %+v", got)
	}
}
