package codeenv

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/local"
)

// TestReferenceSolutionsPassHeldOut grades every reference solution of the
// RL repo's held-out split with the Go grader. The RL repo validated the
// same solutions with its own grade() when it built the split, so all of
// them must pass here too. Set ASI_RL_REPO to the RL repo's checkout to run.
func TestReferenceSolutionsPassHeldOut(t *testing.T) {
	repo := os.Getenv("ASI_RL_REPO")
	if repo == "" {
		t.Skip("ASI_RL_REPO not set")
	}
	py := needPython(t)
	f, err := os.Open(filepath.Join(repo, "data/code/eval_id.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	type row struct {
		RawProblem
		Ref string `json:"reference_solution"`
	}
	var rows []row
	var srcs []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var r row
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		s, _ := r.assertSrcs()
		srcs = append(srcs, s...)
		rows = append(rows, r)
	}
	ctx := context.Background()
	runner := local.New(t.TempDir(), 8)
	parsed, err := FromAsserts(ctx, runner, py, srcs)
	if err != nil {
		t.Fatal(err)
	}
	g := Grader{Runner: runner, Python: py}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, r := range rows {
		p, err := r.Resolve(parsed)
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			res, err := g.Grade(ctx, r.Ref, p.HiddenTests, DefaultPerTestS, nil, StopFail)
			if err != nil {
				t.Error(err)
				return
			}
			if !res.Passed {
				t.Errorf("%s: reference solution failed: %s %+v", p.ID, res.Reason, res.Results)
			}
		}()
	}
	wg.Wait()
	t.Logf("%d reference solutions graded", len(rows))
}
