package trace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

func TestNormalizeWorkdirs(t *testing.T) {
	a := Hash(`File "/tmp/asi-run-123/x.py", line 1`)
	b := Hash(`File "/private/var/folders/ab/cd_ef/T/asi-run-999/x.py", line 1`)
	if a != b {
		t.Fatal("workdir paths should normalize to the same hash")
	}
}

func TestRoundTripAndGroups(t *testing.T) {
	zero := 0
	ep := Episode{ID: "e1", TaskID: "t1", Class: "short", Steps: []Step{
		{Group: 0, Run: sandbox.RunRequest{Cmd: []string{"true"}}, Obs: Observation{ExitCode: &zero}},
		{Group: 1, Run: sandbox.RunRequest{Cmd: []string{"true"}}},
		{Group: 1, Run: sandbox.RunRequest{Cmd: []string{"true"}}},
	}}
	p := filepath.Join(t.TempDir(), "a.jsonl")
	w, err := Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(ep); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	got, err := ReadDir(filepath.Dir(p))
	if err != nil || len(got) != 1 || got[0].ID != "e1" {
		t.Fatalf("got %v %v", got, err)
	}
	g := got[0].Groups()
	if len(g) != 2 || len(g[1]) != 2 {
		t.Fatalf("groups %v", g)
	}
}

func TestMatches(t *testing.T) {
	one, two := 1, 2
	a := Observation{ExitCode: &one, StdoutSHA: "x"}
	if !a.Matches(Observation{ExitCode: &one, StdoutSHA: "x", StderrSHA: "different"}) {
		t.Fatal("stderr must not matter")
	}
	if a.Matches(Observation{ExitCode: &two, StdoutSHA: "x"}) || a.Matches(Observation{StdoutSHA: "x"}) {
		t.Fatal("exit code must matter")
	}
}

func TestHashVectorsMatchPython(t *testing.T) {
	b, err := os.ReadFile("../../testdata/hash_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []struct{ Text, Sha string }
	if err := json.Unmarshal(b, &vs); err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		if Hash(v.Text) != v.Sha {
			t.Errorf("hash mismatch for %q", v.Text)
		}
	}
}

func TestReadsOlderVersions(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/t.jsonl"
	if err := os.WriteFile(p, []byte(`{"v":1,"id":"a","steps":[]}`+"\n"+`{"v":2,"id":"b","steps":[]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eps, err := ReadFile(p)
	if err != nil || len(eps) != 2 {
		t.Fatalf("read: %v %d", err, len(eps))
	}
	if err := os.WriteFile(p, []byte(`{"v":99,"id":"a","steps":[]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(p); err == nil {
		t.Fatal("future version accepted")
	}
}
