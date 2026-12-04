package main

import "testing"

func TestDiskMountRankPutsTmpAndMntAtBottom(t *testing.T) {
	cases := []struct {
		mount string
		rank  int
	}{
		{"/", 0},
		{"/overlay", 1},
		{"/data", 1},
		{"/tmp", 2},
		{"/mnt", 3},
		{"/mnt/usb", 3},
	}
	for _, tc := range cases {
		if got := diskMountRank(tc.mount); got != tc.rank {
			t.Fatalf("diskMountRank(%q)=%d, want %d", tc.mount, got, tc.rank)
		}
	}
}
