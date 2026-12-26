package main

import "testing"

func TestWatchdogFailureNeedsTwoConsecutiveChecks(t *testing.T) {
	var monitor watchdogMonitor
	for i, step := range []struct {
		healthy bool
		stop    bool
	}{{false, false}, {true, false}, {false, false}, {false, true}, {true, false}} {
		if got := monitor.observe(step.healthy); got != step.stop {
			t.Fatalf("step %d: got stop=%v", i, got)
		}
	}
}
