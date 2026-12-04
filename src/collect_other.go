//go:build !linux

package main

import "time"

// The production target is Linux. On other systems use --demo for UI preview.
func (s *sampler) realStats(now time.Time) Snapshot {
	return s.demoStats(now)
}
