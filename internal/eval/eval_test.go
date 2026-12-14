package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/codeenv"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

type bootVec struct {
	NBoot  int     `json:"n_boot"`
	Seed   uint64  `json:"seed"`
	Items  []Item  `json:"items"`
	Head   [][]int `json:"weights_head"`
	ColSum []int   `json:"weights_col_sums"`
	CI     map[string]struct {
		Point float64  `json:"point"`
		Lo    *float64 `json:"lo"`
		Hi    *float64 `json:"hi"`
	} `json:"ci"`
}

type vecFile struct {
	Bootstrap []bootVec `json:"bootstrap"`
	RNG       []struct {
		Seed   uint64   `json:"seed"`
		N      uint64   `json:"n"`
		Values []uint64 `json:"values"`
	} `json:"rng_integers"`
	PassAtK []struct {
		N, C, K int
		Value   float64 `json:"value"`
	} `json:"pass_at_k"`
}

func loadVec(t *testing.T) vecFile {
	t.Helper()
	b, err := os.ReadFile("../agent/codeenv/testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vecFile
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestNumpyIntegers pins the PCG64 + SeedSequence port to NumPy's draws.
func TestNumpyIntegers(t *testing.T) {
	for _, c := range loadVec(t).RNG {
		g := newPCG64(c.Seed)
		for i, want := range c.Values {
			if got := g.intn(c.N); got != want {
				t.Fatalf("seed %d n %d draw %d: got %d want %d", c.Seed, c.N, i, got, want)
			}
		}
	}
}

// TestBootstrapMatchesRLRepo checks the weights and every CI bit for bit.
func TestBootstrapMatchesRLRepo(t *testing.T) {
	for _, c := range loadVec(t).Bootstrap {
		w := ResampleWeights(len(c.Items), c.NBoot, c.Seed)
		for b, row := range c.Head {
			for j, x := range row {
				if int(w[b][j]) != x {
					t.Fatalf("seed %d: weight[%d][%d] = %v want %d", c.Seed, b, j, w[b][j], x)
				}
			}
		}
		for j, x := range c.ColSum {
			s := 0.0
			for b := range w {
				s += w[b][j]
			}
			if int(s) != x {
				t.Fatalf("seed %d: column %d sums to %v want %d", c.Seed, j, s, x)
			}
		}
		ci := BootstrapCI(ItemMatrix(c.Items), ItemMetrics, c.NBoot, c.Seed, 0.05)
		for name, want := range c.CI {
			got := ci[name]
			lo, hi := math.NaN(), math.NaN()
			if want.Lo != nil {
				lo, hi = *want.Lo, *want.Hi
			}
			if got.Point != want.Point || !same(got.Lo, lo) || !same(got.Hi, hi) {
				t.Errorf("n=%d seed %d %s: got %+v want point %v lo %v hi %v", len(c.Items), c.Seed, name, got, want.Point, lo, hi)
			}
		}
	}
}

func same(a, b float64) bool { return a == b || (math.IsNaN(a) && math.IsNaN(b)) }

func TestPassAtKUnbiased(t *testing.T) {
	for _, c := range loadVec(t).PassAtK {
		if got := PassAtKUnbiased(c.N, c.C, c.K); math.Abs(got-c.Value) > 1e-12 {
			t.Errorf("pass@%d n=%d c=%d: got %v want %v", c.K, c.N, c.C, got, c.Value)
		}
	}
}

func TestPercentileLinear(t *testing.T) {
	xs := []float64{3, 1, 2, 4}
	for q, want := range map[float64]float64{0: 1, 100: 4, 50: 2.5, 2.5: 1.075, 97.5: 3.925} {
		if got := Percentile(xs, q); math.Abs(got-want) > 1e-12 {
			t.Errorf("q=%v: %v want %v", q, got, want)
		}
	}
	if Percentile([]float64{7}, 97.5) != 7 {
		t.Error("single value")
	}
}

// episodesFromItems expands per-problem counts back into episodes.
func episodesFromItems(items []Item) []Episode {
	var eps []Episode
	for _, it := range items {
		for j := 0; j < it.NSampled; j++ {
			p := j < it.SampledPass
			v := (p && j < it.SampledPassValid) || (!p && j-it.SampledPass < it.SampledValid-it.SampledPassValid)
			st := store.Failed
			if p {
				st = store.Succeeded
			}
			eps = append(eps, Episode{State: st, ProblemID: it.ID, Kind: "sampled", Sample: j,
				Output: &EpisodeOutput{HiddenPassed: p, ValidProtocol: v, Submitted: v, FinishReason: "submit"}})
		}
		eps = append(eps, Episode{State: store.Succeeded, ProblemID: it.ID, Kind: "greedy",
			Output: &EpisodeOutput{HiddenPassed: it.GreedyPass == 1, ValidProtocol: it.GreedyValid == 1}})
	}
	// tasks come back in submit order, not id order; PerItem must sort
	for i, j := 0, len(eps)-1; i < j; i, j = i+1, j-1 {
		eps[i], eps[j] = eps[j], eps[i]
	}
	return eps
}

func TestComputeMatchesRLMetrics(t *testing.T) {
	c := loadVec(t).Bootstrap[3]
	eps := episodesFromItems(c.Items)
	// an ERRORED task is reported but never scored
	eps = append(eps, Episode{State: store.Errored, ProblemID: c.Items[0].ID, Kind: "sampled", Error: "model gateway: giving up"})
	items := PerItem(eps)
	for i := range items {
		w := c.Items[i]
		w.NGreedy = 1
		if items[i] != w {
			t.Fatalf("item %d: %+v want %+v", i, items[i], w)
		}
	}
	r := Compute("run", eps, c.NBoot, c.Seed)
	want := c.CI["pass1_sampled"]
	if float64(r.Pass1.Point) != want.Point || float64(r.Pass1.Lo) != *want.Lo || float64(r.Pass1.Hi) != *want.Hi {
		t.Fatalf("pass1 %+v want %+v", r.Pass1, want)
	}
	if r.Errored != 1 || r.Pass1Greedy == nil || float64(r.Pass1Greedy.Point) != c.CI["pass1_greedy"].Point {
		t.Fatalf("report %+v", r)
	}
	// unbiased pass@k at k = n equals the "any sample passed" rate
	if math.Abs(float64(r.PassAtK["8"])-float64(r.PassAtKAny.Point)) > 1e-12 {
		t.Fatalf("pass@8 %v vs any %v", r.PassAtK["8"], r.PassAtKAny.Point)
	}
	if _, err := json.Marshal(r); err != nil {
		t.Fatal(err)
	}
}

func TestComputeTimedOutAndEmpty(t *testing.T) {
	eps := []Episode{
		{State: store.Succeeded, ProblemID: "a", Kind: "sampled", Output: &EpisodeOutput{HiddenPassed: true, ValidProtocol: true}},
		{State: store.TimedOut, ProblemID: "a", Kind: "sampled", Sample: 1},
		{State: store.Cancelled, ProblemID: "b", Kind: "sampled"},
	}
	r := Compute("r", eps, 100, 0)
	if r.TimedOut != 1 || r.Cancelled != 1 || r.Problems != 1 || float64(r.Pass1.Point) != 0.5 || float64(r.Pass1ExclTimedOut) != 1 {
		t.Fatalf("%+v", r)
	}
	r = Compute("r", nil, 100, 0)
	if !math.IsNaN(float64(r.Pass1.Point)) {
		t.Fatal("empty run must have an undefined pass@1")
	}
	if b, err := json.Marshal(r); err != nil || !strings.Contains(string(b), `"point":null`) {
		t.Fatalf("%s %v", b, err)
	}
}

const rowA = `{"id": "p/a", "statement": "Return x.", "entry_point": "ident", "public_tests": ["assert ident(1) == 1"], "hidden_tests": ["assert ident(2) == 2"], "source": "x"}`
const rowB = `{"id": "p/b", "statement": "Return twice x.", "entry_point": "twice", "public_tests": ["assert twice(1) == 2"], "hidden_tests": ["assert twice(2) == 4", "assert twice(0) == 0"]}`
const rowC = `{"id": "p/c", "statement": "Return x + 1.", "entry_point": "inc", "public_tests": ["assert inc(1) == 2"], "hidden_tests": ["assert inc(2) == 3"]}`

func writeSpec(t *testing.T, mutate func(m map[string]any)) string {
	t.Helper()
	dir := t.TempDir()
	data := rowA + "\n" + rowB + "\n" + rowC + "\n"
	if err := os.WriteFile(filepath.Join(dir, "bench.jsonl"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(data))
	m := map[string]any{
		"name": "toy", "tenant": "t",
		"benchmark": map[string]any{"source": "jsonl://bench.jsonl", "sha256": hex.EncodeToString(sum[:]),
			"split": "eval_id", "split_index": 0, "repeats": 2, "greedy": true, "seed": 0},
		"agent":   map[string]any{"type": "code_llm", "model": map[string]any{"base_url": "http://x/v1", "name": "m", "temperature": 1.0}, "max_tool_calls": 3},
		"sandbox": map[string]any{"pool": "p"},
	}
	if mutate != nil {
		mutate(m)
	}
	b, _ := json.Marshal(m)
	p := filepath.Join(dir, "spec.json")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadSpecAndTasks(t *testing.T) {
	sp, rows, err := LoadSpec(writeSpec(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || sp.Resolved.Tasks != 9 || sp.Timeouts.TaskS != 1800 || sp.Retries.Infra != 3 {
		t.Fatalf("%+v %+v", sp.Resolved, sp)
	}
	tasks, err := sp.TaskSpecs(rows)
	if err != nil {
		t.Fatal(err)
	}
	type ts struct {
		Agent        string          `json:"agent"`
		Problem      json.RawMessage `json:"problem"`
		ProblemIndex int             `json:"problem_index"`
		Kind         string          `json:"kind"`
		Sample       int             `json:"sample"`
		GroupSeed    *int64          `json:"group_seed"`
		Model        struct {
			Temperature float64 `json:"temperature"`
		} `json:"model"`
	}
	var got []ts
	for _, b := range tasks {
		var x ts
		if err := json.Unmarshal(b, &x); err != nil {
			t.Fatal(err)
		}
		got = append(got, x)
	}
	if len(got) != 9 || got[0].Kind != "sampled" || got[1].Sample != 1 || got[2].Kind != "greedy" || got[2].Model.Temperature != 0 ||
		got[0].Model.Temperature != 1 || got[3].ProblemIndex != 1 || *got[3].GroupSeed != codeenv.GroupSeed(0, 0, 1) {
		t.Fatalf("%+v", got)
	}
	// the RL repo's row travels whole
	var a, b any
	_ = json.Unmarshal(got[4].Problem, &a)
	_ = json.Unmarshal([]byte(rowB), &b)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("row was re-encoded: %s", got[4].Problem)
	}

	// first-n sampling (the RL repo's limit) and a seeded subset
	sp, rows, err = LoadSpec(writeSpec(t, func(m map[string]any) {
		m["benchmark"].(map[string]any)["sample"] = map[string]any{"n": 2}
	}))
	if err != nil || len(rows) != 2 || rows[1].ID != "p/b" || !reflect.DeepEqual(sp.Resolved.Problems, []int{0, 1}) {
		t.Fatalf("%v %+v", err, rows)
	}
	_, rows, err = LoadSpec(writeSpec(t, func(m map[string]any) {
		m["benchmark"].(map[string]any)["sample"] = map[string]any{"n": 2, "seed": 5}
	}))
	if err != nil || len(rows) != 2 || rows[0].Index >= rows[1].Index {
		t.Fatalf("%v %+v", err, rows)
	}
}

func TestLoadSpecRejects(t *testing.T) {
	for name, mut := range map[string]func(m map[string]any){
		"bad sha":       func(m map[string]any) { m["benchmark"].(map[string]any)["sha256"] = strings.Repeat("0", 64) },
		"no sha":        func(m map[string]any) { delete(m["benchmark"].(map[string]any), "sha256") },
		"unknown field": func(m map[string]any) { m["bogus"] = 1 },
		"other agent":   func(m map[string]any) { m["agent"].(map[string]any)["type"] = "replay" },
		"no model":      func(m map[string]any) { m["agent"].(map[string]any)["model"] = map[string]any{} },
	} {
		if _, _, err := LoadSpec(writeSpec(t, mut)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPairedDiffMatchesRLRepo(t *testing.T) {
	b, err := os.ReadFile("../agent/codeenv/testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Paired []struct {
			A, B  []Item
			NBoot int    `json:"n_boot"`
			Seed  uint64 `json:"seed"`
			CI    map[string]struct{ Point, Lo, Hi float64 }
		} `json:"paired"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Paired) == 0 {
		t.Fatal("no paired vectors")
	}
	for _, c := range v.Paired {
		got := PairedDiffCI(ItemMatrix(c.A), ItemMatrix(c.B), ItemMetrics, c.NBoot, c.Seed, 0.05)
		for name, want := range c.CI {
			if name == "reward_pass1_sampled" {
				continue // the vectors' rows use a leaky reward column; asi's is always the honest verdict
			}
			g := got[name]
			if g.Point != want.Point || g.Lo != want.Lo || g.Hi != want.Hi {
				t.Errorf("%s: got %+v want %+v", name, g, want)
			}
		}
	}
	cmp := Compare(v.Paired[0].B, v.Paired[0].A, 1000, 0)
	if float64(cmp.Diff.Point) != v.Paired[0].CI["pass1_sampled"].Point || cmp.SharedProblems != 200 {
		t.Fatalf("compare %+v", cmp)
	}
}
