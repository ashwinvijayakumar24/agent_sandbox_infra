package sandboxd

import (
	"slices"
	"testing"
)

func TestKillTargets(t *testing.T) {
	pids := []int{1, 7, 42, 99}
	// As PID 1 of its own namespace, sandboxd kills everything but itself.
	if got := killTargets(pids, 1, false); !slices.Equal(got, []int{7, 42, 99}) {
		t.Fatalf("as init: got %v", got)
	}
	// In a pod's shared namespace, the pause process (PID 1) must survive:
	// killing it would end the pod.
	if got := killTargets(pids, 42, true); !slices.Equal(got, []int{7, 99}) {
		t.Fatalf("in a pod: got %v", got)
	}
}
