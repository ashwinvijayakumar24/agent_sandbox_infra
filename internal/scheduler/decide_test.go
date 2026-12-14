package scheduler

import (
	"fmt"
	"math"
	"testing"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

func state(tenants map[string]int, weights map[string]float64, warm, free int) store.SchedState {
	st := store.SchedState{TenantWeight: weights, TenantCap: map[string]int{}, TenantActive: map[string]int{},
		RunCap: map[string]int{}, RunActive: map[string]int{}, WorkerFree: map[string]int{"w1": free / 2, "w2": free - free/2},
		WarmByPool: map[string]int{"p": warm}}
	for t, n := range tenants {
		for i := 0; i < n; i++ {
			st.Candidates = append(st.Candidates, store.Candidate{TaskID: fmt.Sprintf("%s-%d", t, i), RunID: "run-" + t, Tenant: t, Pool: "p"})
		}
	}
	return st
}

func count(ds []store.Decision, prefix string) int {
	n := 0
	for _, d := range ds {
		if d.TaskID[:len(prefix)] == prefix {
			n++
		}
	}
	return n
}

func TestWeightedShares(t *testing.T) {
	st := state(map[string]int{"a": 100, "b": 100}, map[string]float64{"a": 2, "b": 1}, 1000, 90)
	ds := Decide(st, 0)
	if len(ds) != 90 {
		t.Fatalf("decisions %d", len(ds))
	}
	a, b := count(ds, "a-"), count(ds, "b-")
	if math.Abs(float64(a)/float64(b)-2) > 0.1 {
		t.Fatalf("shares a=%d b=%d, want 2:1", a, b)
	}
}

func TestExistingUsageCounts(t *testing.T) {
	st := state(map[string]int{"a": 50, "b": 50}, map[string]float64{"a": 1, "b": 1}, 1000, 20)
	st.TenantActive["a"] = 20 // a already holds 20 slots
	ds := Decide(st, 0)
	if count(ds, "b-") != 20 {
		t.Fatalf("b got %d of 20 new slots; a is already at 20", count(ds, "b-"))
	}
}

func TestCapsAndWarmLimit(t *testing.T) {
	st := state(map[string]int{"a": 50, "b": 50}, map[string]float64{"a": 1, "b": 1}, 30, 100)
	st.TenantCap["a"] = 5
	st.RunCap["run-b"] = 12
	ds := Decide(st, 0)
	if count(ds, "a-") != 5 || count(ds, "b-") != 12 {
		t.Fatalf("a=%d (cap 5) b=%d (run cap 12)", count(ds, "a-"), count(ds, "b-"))
	}
	st = state(map[string]int{"a": 50}, map[string]float64{"a": 1}, 7, 100)
	if n := len(Decide(st, 0)); n != 7 {
		t.Fatalf("assigned %d with 7 warm sandboxes", n)
	}
}

func TestWorkerBalance(t *testing.T) {
	st := state(map[string]int{"a": 100}, map[string]float64{"a": 1}, 100, 40)
	ds := Decide(st, 0)
	per := map[string]int{}
	for _, d := range ds {
		per[d.WorkerID]++
	}
	if per["w1"] != 20 || per["w2"] != 20 {
		t.Fatalf("worker split %v", per)
	}
}

func TestPriorityTierBeatsFairShare(t *testing.T) {
	// Tenant "batch" has weight 10 and no usage; tenant "rl" has weight 1
	// and is already busy. Fair share alone would favor "batch"; the RL
	// tier must still take every slot while it has candidates.
	st := store.SchedState{
		TenantWeight: map[string]float64{"batch": 10, "rl": 1},
		TenantActive: map[string]int{"rl": 5},
		WorkerFree:   map[string]int{"w": 4},
		WarmByPool:   map[string]int{"p": 10},
	}
	for i := 0; i < 3; i++ {
		st.Candidates = append(st.Candidates,
			store.Candidate{TaskID: fmt.Sprintf("b%d", i), RunID: "rb", Tenant: "batch", Priority: PriorityBatch, Pool: "p"},
			store.Candidate{TaskID: fmt.Sprintf("r%d", i), RunID: "rr", Tenant: "rl", Priority: PriorityRL, Pool: "p"})
	}
	ds := Decide(st, 0)
	if len(ds) != 4 {
		t.Fatalf("want 4 decisions, got %d", len(ds))
	}
	for i, d := range ds[:3] {
		if d.RunID != "rr" {
			t.Fatalf("decision %d went to %s before the RL tier was empty", i, d.RunID)
		}
	}
	if ds[3].RunID != "rb" {
		t.Fatalf("the last slot should fall through to batch, got %s", ds[3].RunID)
	}
}

func TestReserveWarmHoldsBackBatch(t *testing.T) {
	st := store.SchedState{
		WorkerFree:  map[string]int{"w": 10},
		WarmByPool:  map[string]int{"p": 5},
		ReserveWarm: map[string]int{"p": 2},
	}
	for i := 0; i < 10; i++ {
		st.Candidates = append(st.Candidates, store.Candidate{TaskID: fmt.Sprintf("b%d", i), RunID: "rb", Tenant: "t", Priority: PriorityBatch, Pool: "p"})
	}
	if ds := Decide(st, 0); len(ds) != 3 {
		t.Fatalf("batch may use 5 warm minus 2 reserved = 3, got %d", len(ds))
	}
	st.Candidates = append([]store.Candidate{{TaskID: "i0", RunID: "ri", Tenant: "u", Priority: PriorityInteractive, Pool: "p"},
		{TaskID: "i1", RunID: "ri", Tenant: "u", Priority: PriorityInteractive, Pool: "p"}}, st.Candidates...)
	ds := Decide(st, 0)
	// Interactive takes 2 (5 warm -> 3); batch may then take only 3-2 = 1.
	if len(ds) != 3 || ds[0].RunID != "ri" || ds[1].RunID != "ri" || ds[2].RunID != "rb" {
		t.Fatalf("interactive first, then batch only above the reserve: %+v", ds)
	}
}
