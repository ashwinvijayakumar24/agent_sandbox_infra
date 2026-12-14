package poolmgr

import (
	"testing"
	"time"
)

func TestSizing(t *testing.T) {
	z := Sizing{Min: 2, Max: 100}
	// 20 claims/s over 2 agents, 1.5 s p90 create: 10 × 1.5 × 1.5 = 22.5 → 23.
	if got := z.Next(10, 20, 2, 1500*time.Millisecond, 0); got != 23 {
		t.Fatalf("formula: %d", got)
	}
	// Tasks waiting: grow by half even if the measured rate says less.
	if got := z.Next(10, 1, 1, time.Second, 50); got != 15 {
		t.Fatalf("grow on backlog: %d", got)
	}
	// Idle: decay by at most a quarter per update, and never below Min.
	if got := z.Next(40, 0, 1, time.Second, 0); got != 30 {
		t.Fatalf("decay: %d", got)
	}
	if got := z.Next(2, 0, 1, time.Second, 0); got != 2 {
		t.Fatalf("min: %d", got)
	}
	if got := z.Next(90, 1000, 1, time.Second, 10); got != 100 {
		t.Fatalf("max: %d", got)
	}
}

func TestOnDemandFollowsWaitingTasks(t *testing.T) {
	z := Sizing{Max: 16, OnDemand: true}
	if got := z.Next(10, 100, 2, time.Second, 0); got != 0 {
		t.Fatalf("no waiting tasks must mean no warm sandboxes, got %d", got)
	}
	if got := z.Next(0, 0, 2, time.Second, 5); got != 3 {
		t.Fatalf("5 waiting over 2 agents: want 3, got %d", got)
	}
	if got := z.Next(0, 0, 1, time.Second, 100); got != 16 {
		t.Fatalf("bounded by Max: got %d", got)
	}
}
