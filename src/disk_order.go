package main

import "strings"

func diskMountRank(mount string) int {
	switch {
	case mount == "/":
		return 0
	case mount == "/tmp" || strings.HasPrefix(mount, "/tmp/"):
		return 2
	case mount == "/mnt" || strings.HasPrefix(mount, "/mnt/"):
		return 3
	default:
		return 1
	}
}
