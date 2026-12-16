// Package eval runs benchmark evaluations through asi (docs/PLAN.md section 2.3
// and milestone M5): it loads a benchmark spec, submits one task per
// (problem, sample) through the store, and reports pass@1, pass@k and a
// bootstrap confidence interval computed exactly as the RL repo does.
package eval

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/codeenv"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/codellm"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// Spec is a benchmark spec: the JSON form of docs/PLAN.md 2.3's example.
type Spec struct {
	Name            string `json:"name"`
	Tenant          string `json:"tenant"`
	Kind            string `json:"kind,omitempty"` // eval
	Priority        int    `json:"priority,omitempty"`
	ClientRequestID string `json:"client_request_id,omitempty"`
	Benchmark       struct {
		// Source is a jsonl file of problem rows, "jsonl://path" or a plain
		// path; a relative path is resolved against the spec file's folder.
		Source string `json:"source"`
		SHA256 string `json:"sha256"` // required: the source is pinned
		// Split names the rows ("eval_id") and SplitIndex is its position
		// in the RL repo's eval sets (eval_id 0, eval_ood 1, canary 2), which
		// the per-episode seeds depend on.
		Split      string `json:"split"`
		SplitIndex int64  `json:"split_index"`
		Sample     struct {
			N int `json:"n"` // 0 = every row
			// Seed nil takes the first N rows (the RL repo's `limit`);
			// otherwise a seeded random subset, kept in file order.
			Seed *uint64 `json:"seed,omitempty"`
		} `json:"sample"`
		Repeats int  `json:"repeats"` // sampled episodes per problem (the RL repo's eval.samples)
		Greedy  bool `json:"greedy"`  // also one temperature-0 episode per problem
		// Seed is the RL repo's evaluation seed (evaluate_checkpoint's
		// seed); it sets the per-turn sampling seeds and the bootstrap seed.
		Seed    int64 `json:"seed"`
		NoSeeds bool  `json:"no_seeds,omitempty"` // send no sampling seeds at all
		NBoot   int   `json:"n_boot,omitempty"`   // default 1000, like eval.n_boot
	} `json:"benchmark"`
	Agent struct {
		Type               string            `json:"type"` // code_llm
		Model              codellm.ModelSpec `json:"model"`
		MaxToolCalls       *int              `json:"max_tool_calls,omitempty"`
		MaxTurns           int               `json:"max_turns,omitempty"`
		PerTestS           float64           `json:"per_test_s,omitempty"`
		Python             string            `json:"python,omitempty"`
		TranscriptMaxChars int               `json:"transcript_max_chars,omitempty"`
	} `json:"agent"`
	Sandbox struct {
		Pool     string `json:"pool"`
		ReuseMax int    `json:"reuse_max,omitempty"`
	} `json:"sandbox"`
	Verifier struct {
		Type string `json:"type"` // hidden_tests
	} `json:"verifier"`
	Timeouts struct {
		TaskS      float64 `json:"task_s"`
		HeartbeatS float64 `json:"heartbeat_s"`
	} `json:"timeouts"`
	Retries struct {
		Infra int `json:"infra"`
	} `json:"retries"`
	Quotas struct {
		MaxConcurrent int `json:"max_concurrent"`
	} `json:"quotas"`

	// Filled in by Load.
	Resolved *Resolved `json:"resolved,omitempty"`
}

// Resolved records what Load found, so the run's stored spec says exactly
// what was evaluated.
type Resolved struct {
	SourcePath string `json:"source_path"`
	SourceRows int    `json:"source_rows"`
	Problems   []int  `json:"problem_indices"`
	Tasks      int    `json:"tasks"`
}

// Row is one problem row with its position in the source file.
type Row struct {
	Index int
	ID    string
	Raw   json.RawMessage
}

// LoadSpec reads a spec file, fills defaults, checks the source's sha256
// and picks the problems.
func LoadSpec(path string) (*Spec, []Row, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var sp Spec
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sp); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	rows, err := sp.resolve(filepath.Dir(path))
	return &sp, rows, err
}

func (sp *Spec) resolve(specDir string) ([]Row, error) {
	if sp.Name == "" || sp.Tenant == "" {
		return nil, errors.New("spec needs a name and a tenant")
	}
	if sp.Kind == "" {
		sp.Kind = "eval"
	}
	if sp.Agent.Type == "" {
		sp.Agent.Type = "code_llm"
	}
	if sp.Agent.Type != "code_llm" {
		return nil, fmt.Errorf("agent.type %q: only code_llm is supported", sp.Agent.Type)
	}
	if sp.Verifier.Type == "" {
		sp.Verifier.Type = "hidden_tests"
	}
	if sp.Verifier.Type != "hidden_tests" {
		return nil, fmt.Errorf("verifier.type %q: only hidden_tests is supported", sp.Verifier.Type)
	}
	if sp.Agent.Model.BaseURL == "" || sp.Agent.Model.Name == "" {
		return nil, errors.New("agent.model needs base_url and name")
	}
	if sp.Benchmark.Repeats <= 0 {
		sp.Benchmark.Repeats = 1
	}
	if sp.Benchmark.NBoot <= 0 {
		sp.Benchmark.NBoot = 1000
	}
	if sp.Benchmark.Split == "" {
		sp.Benchmark.Split = "eval_id"
	}
	if sp.Sandbox.Pool == "" {
		sp.Sandbox.Pool = "default"
	}
	if sp.Timeouts.TaskS <= 0 {
		sp.Timeouts.TaskS = 1800
	}
	if sp.Timeouts.HeartbeatS <= 0 {
		sp.Timeouts.HeartbeatS = 15
	}
	if sp.Retries.Infra <= 0 {
		sp.Retries.Infra = 3
	}
	if sp.Benchmark.SHA256 == "" {
		return nil, errors.New("benchmark.sha256 is required: the source must be pinned")
	}
	src := strings.TrimPrefix(sp.Benchmark.Source, "jsonl://")
	if src == "" {
		return nil, errors.New("benchmark.source is required")
	}
	if !filepath.IsAbs(src) {
		if _, err := os.Stat(filepath.Join(specDir, src)); err == nil {
			src = filepath.Join(specDir, src)
		}
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != strings.ToLower(sp.Benchmark.SHA256) {
		return nil, fmt.Errorf("%s: sha256 is %s, the spec pins %s", src, got, sp.Benchmark.SHA256)
	}
	var all []Row
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rp codeenv.RawProblem
		if err := json.Unmarshal(line, &rp); err != nil {
			return nil, fmt.Errorf("%s row %d: %w", src, len(all), err)
		}
		if rp.ID == "" {
			return nil, fmt.Errorf("%s row %d: no id", src, len(all))
		}
		all = append(all, Row{Index: len(all), ID: rp.ID, Raw: append(json.RawMessage(nil), line...)})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	rows := pick(all, sp.Benchmark.Sample.N, sp.Benchmark.Sample.Seed)
	idx := make([]int, len(rows))
	for i, r := range rows {
		idx[i] = r.Index
	}
	n := len(rows) * sp.Benchmark.Repeats
	if sp.Benchmark.Greedy {
		n += len(rows)
	}
	sp.Resolved = &Resolved{SourcePath: src, SourceRows: len(all), Problems: idx, Tasks: n}
	return rows, nil
}

// pick chooses n rows: all of them, the first n, or a seeded subset kept in
// file order.
func pick(all []Row, n int, seed *uint64) []Row {
	if n <= 0 || n >= len(all) {
		return all
	}
	if seed == nil {
		return all[:n]
	}
	r := rand.New(rand.NewPCG(*seed, 0x5ca1ab1e))
	perm := r.Perm(len(all))[:n]
	sort.Ints(perm)
	out := make([]Row, n)
	for i, p := range perm {
		out[i] = all[p]
	}
	return out
}

// TaskSpecs builds one code_llm task spec per (problem, sample), plus one
// greedy episode per problem when asked. Sampled episode j of problem idx
// gets the RL repo's seeds for (split_index, idx, j).
func (sp *Spec) TaskSpecs(rows []Row) ([][]byte, error) {
	var out [][]byte
	add := func(r Row, kind string, j int, temp float64) error {
		m := sp.Agent.Model
		t := temp
		m.Temperature = &t
		ts := codellm.Spec{Agent: "code_llm", Problem: codeenv.RawProblem{}, Split: sp.Benchmark.Split, ProblemIndex: r.Index,
			Kind: kind, Sample: j, Model: m, MaxToolCalls: sp.Agent.MaxToolCalls, MaxTurns: sp.Agent.MaxTurns,
			PerTestS: sp.Agent.PerTestS, Python: sp.Agent.Python, TranscriptMaxChars: sp.Agent.TranscriptMaxChars}
		if !sp.Benchmark.NoSeeds {
			g := codeenv.GroupSeed(sp.Benchmark.Seed, sp.Benchmark.SplitIndex, int64(r.Index))
			ts.GroupSeed = &g
		}
		b, err := json.Marshal(ts)
		if err != nil {
			return err
		}
		// splice the whole row in (json.Marshal compacts it), so the task
		// carries every field of the RL repo's row, not just the ones asi reads
		var m2 map[string]json.RawMessage
		if err := json.Unmarshal(b, &m2); err != nil {
			return err
		}
		m2["problem"] = r.Raw
		b, err = json.Marshal(m2)
		out = append(out, b)
		return err
	}
	temp := 1.0
	if sp.Agent.Model.Temperature != nil {
		temp = *sp.Agent.Model.Temperature
	}
	for _, r := range rows {
		for j := 0; j < sp.Benchmark.Repeats; j++ {
			if err := add(r, "sampled", j, temp); err != nil {
				return nil, err
			}
		}
		if sp.Benchmark.Greedy {
			if err := add(r, "greedy", 0, 0); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// Submit creates the run. It returns the run id and whether it was new
// (a resubmit with the same client_request_id returns the old run).
func Submit(ctx context.Context, s *store.Store, sp *Spec, rows []Row) (string, bool, error) {
	tasks, err := sp.TaskSpecs(rows)
	if err != nil {
		return "", false, err
	}
	spec, err := json.Marshal(sp)
	if err != nil {
		return "", false, err
	}
	id := fmt.Sprintf("%s-%d", sp.Name, time.Now().UnixNano())
	return s.CreateRun(ctx, store.RunSpec{ID: id, ClientRequestID: sp.ClientRequestID, Tenant: sp.Tenant, Kind: sp.Kind,
		Priority: sp.Priority, Pool: sp.Sandbox.Pool, Spec: spec, MaxConcurrent: sp.Quotas.MaxConcurrent,
		InfraRetries: sp.Retries.Infra, HeartbeatS: sp.Timeouts.HeartbeatS, TaskTimeoutS: sp.Timeouts.TaskS,
		ReuseMax: sp.Sandbox.ReuseMax, Tasks: tasks})
}
