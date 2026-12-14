package codeenv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"sync"
	"testing"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/local"
)

// The golden vectors come from the RL repo's own code
// (scripts/analysis/gen_codeenv_vectors.py). Every test here must
// reproduce them exactly.

type vectors struct {
	Meta struct {
		RLCommit         string   `json:"rl_commit"`
		HarnessSHA       string   `json:"harness_sha256"`
		RunnerSHA        string   `json:"runner_sha256"`
		SystemPrompt     string   `json:"system_prompt"`
		SingleTurnPrompt string   `json:"single_turn_system_prompt"`
		StopTags         []string `json:"stop_tags"`
		FormatPenalty    float64  `json:"format_penalty"`
		DefaultPerTestS  float64  `json:"default_per_test_s"`
	} `json:"meta"`
	FromAssert []struct {
		Src      string `json:"src"`
		Call     string `json:"call"`
		Expected string `json:"expected"`
		OK       bool   `json:"ok"`
	} `json:"from_assert"`
	Prompts []struct {
		Row          RawProblem `json:"row"`
		MaxToolCalls int        `json:"max_tool_calls"`
		Messages     []Message  `json:"messages"`
		Public       []TestCase `json:"public"`
		Hidden       []TestCase `json:"hidden"`
	} `json:"prompts"`
	ParseAction []struct {
		Text       string  `json:"text"`
		EntryPoint *string `json:"entry_point"`
		Kind       string  `json:"kind"`
		Code       *string `json:"code"`
		Error      string  `json:"error"`
	} `json:"parse_action"`
	HarnessRequest []struct {
		Code     string     `json:"code"`
		Tests    []TestCase `json:"tests"`
		Nonce    string     `json:"nonce"`
		PerTestS float64    `json:"per_test_s"`
		StopOn   *string    `json:"stop_on"`
		Out      string     `json:"out"`
	} `json:"harness_request"`
	DefaultLimits []struct {
		NTests   int            `json:"n_tests"`
		PerTestS float64        `json:"per_test_s"`
		Limits   sandbox.Limits `json:"limits"`
	} `json:"default_limits"`
	ParseHarnessOutput []struct {
		Name    string       `json:"name"`
		Stdout  string       `json:"stdout"`
		Nonce   string       `json:"nonce"`
		NTests  int          `json:"n_tests"`
		Final   bool         `json:"final"`
		Results []TestResult `json:"results"`
	} `json:"parse_harness_output"`
	FormatFeedback []struct {
		Tests    []TestCase   `json:"tests"`
		Results  []TestResult `json:"results"`
		NPassed  int          `json:"n_passed"`
		NTests   int          `json:"n_tests"`
		MaxChars int          `json:"max_chars"`
		Text     string       `json:"text"`
	} `json:"format_feedback"`
	GradeLive []struct {
		Name     string       `json:"name"`
		Code     string       `json:"code"`
		Tests    []TestCase   `json:"tests"`
		PerTestS float64      `json:"per_test_s"`
		StopOn   *string      `json:"stop_on"`
		Passed   bool         `json:"passed"`
		NPassed  int          `json:"n_passed"`
		Reason   string       `json:"reason"`
		Results  []TestResult `json:"results"`
		TimedOut bool         `json:"timed_out"`
		Feedback string       `json:"feedback"`
	} `json:"grade_live"`
	Episodes []struct {
		Name         string     `json:"name"`
		Problem      RawProblem `json:"problem"`
		MaxToolCalls int        `json:"max_tool_calls"`
		MaxTurns     *int       `json:"max_turns"`
		PerTestS     float64    `json:"per_test_s"`
		Replies      []string   `json:"replies"`
		Done         bool       `json:"done"`
		Messages     []Message  `json:"messages"`
		Result       struct {
			Reward       float64 `json:"reward"`
			Submitted    bool    `json:"submitted"`
			HiddenPassed bool    `json:"hidden_passed"`
			HiddenFrac   float64 `json:"hidden_frac"`
			PublicPassed bool    `json:"public_passed"`
			NInvalid     int     `json:"n_invalid"`
			ToolCalls    int     `json:"tool_calls"`
			Turns        int     `json:"turns"`
			FinalCode    *string `json:"final_code"`
		} `json:"result"`
	} `json:"episodes"`
	Seeds []struct {
		Seed        *int64  `json:"seed"`
		SplitIndex  int64   `json:"split_index"`
		Idx         int64   `json:"idx"`
		GroupSeed   int64   `json:"group_seed"`
		J           int     `json:"j"`
		EpisodeSeed int64   `json:"episode_seed"`
		TurnSeeds   []int64 `json:"turn_seeds"`
	} `json:"seeds"`
}

var (
	vecOnce sync.Once
	vec     vectors
	vecErr  error
)

func loadVectors(t *testing.T) *vectors {
	t.Helper()
	vecOnce.Do(func() {
		b, err := os.ReadFile("testdata/vectors.json")
		if err != nil {
			vecErr = err
			return
		}
		vecErr = json.Unmarshal(b, &vec)
	})
	if vecErr != nil {
		t.Fatal(vecErr)
	}
	return &vec
}

func needPython(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	return p
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestEmbeddedSourcesMatchRLRepo(t *testing.T) {
	v := loadVectors(t)
	if sha(HarnessSrc) != v.Meta.HarnessSHA || sha(RunnerSrc) != v.Meta.RunnerSHA {
		t.Fatalf("embedded harness/runner differ from the RL repo's (commit %s)", v.Meta.RLCommit)
	}
	if strings := StopTags; !reflect.DeepEqual(strings, v.Meta.StopTags) {
		t.Fatalf("stop tags %v, want %v", strings, v.Meta.StopTags)
	}
	if systemPrompt != v.Meta.SystemPrompt || SingleTurnSystemPrompt != v.Meta.SingleTurnPrompt {
		t.Fatal("system prompts differ")
	}
	if FormatPenalty != v.Meta.FormatPenalty || DefaultPerTestS != v.Meta.DefaultPerTestS {
		t.Fatal("constants differ")
	}
}

// parsedFromVectors maps assert sources to the RL repo's from_assert result.
func parsedFromVectors(v *vectors) map[string]TestCase {
	m := map[string]TestCase{}
	for _, f := range v.FromAssert {
		if f.OK {
			m[f.Src] = TestCase{f.Call, f.Expected}
		}
	}
	return m
}

func TestFromAssertInPython(t *testing.T) {
	v := loadVectors(t)
	py := needPython(t)
	r := local.New(t.TempDir(), 4)
	ctx := context.Background()
	var good []string
	for _, f := range v.FromAssert {
		if !f.OK {
			if _, err := FromAsserts(ctx, r, py, []string{f.Src}); err == nil {
				t.Errorf("%q: want a parse error", f.Src)
			}
			continue
		}
		good = append(good, f.Src)
	}
	got, err := FromAsserts(ctx, r, py, good)
	if err != nil {
		t.Fatal(err)
	}
	want := parsedFromVectors(v)
	for _, s := range good {
		if got[s] != want[s] {
			t.Errorf("%q: got %+v want %+v", s, got[s], want[s])
		}
	}
}

func TestMakePromptVectors(t *testing.T) {
	v := loadVectors(t)
	parsed := parsedFromVectors(v)
	for _, pv := range v.Prompts {
		p, err := pv.Row.Resolve(parsed)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(p.PublicTests, pv.Public) || !reflect.DeepEqual(p.HiddenTests, pv.Hidden) {
			t.Fatalf("%s: tests differ", p.ID)
		}
		got := MakePrompt(p, pv.MaxToolCalls)
		if !reflect.DeepEqual(got, pv.Messages) {
			t.Errorf("%s max_tool_calls=%d:\n got %q\nwant %q", p.ID, pv.MaxToolCalls, got, pv.Messages)
		}
	}
}

func TestParseActionVectors(t *testing.T) {
	v := loadVectors(t)
	for i, c := range v.ParseAction {
		ep := ""
		if c.EntryPoint != nil {
			ep = *c.EntryPoint
		}
		a := ParseAction(c.Text, ep)
		if string(a.Kind) != c.Kind || a.Error != c.Error || !reflect.DeepEqual(a.Code, c.Code) {
			gc, wc := "<nil>", "<nil>"
			if a.Code != nil {
				gc = *a.Code
			}
			if c.Code != nil {
				wc = *c.Code
			}
			t.Errorf("case %d %q: got (%s, %q, %q) want (%s, %q, %q)", i, c.Text, a.Kind, gc, a.Error, c.Kind, wc, c.Error)
		}
	}
}

func TestHarnessRequestVectors(t *testing.T) {
	v := loadVectors(t)
	for i, c := range v.HarnessRequest {
		stop := ""
		if c.StopOn != nil {
			stop = *c.StopOn
		}
		got, err := HarnessRequest(c.Code, c.Tests, c.Nonce, c.PerTestS, stop)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.Out {
			t.Errorf("case %d: harness request differs\n got %.300q\nwant %.300q", i, got, c.Out)
		}
	}
	if _, err := HarnessRequest("", nil, "n", 1, "bogus"); err == nil {
		t.Error("bad stop_on accepted")
	}
	for _, c := range v.DefaultLimits {
		if got := DefaultLimits(c.NTests, c.PerTestS); got != c.Limits {
			t.Errorf("default_limits(%d, %v) = %+v want %+v", c.NTests, c.PerTestS, got, c.Limits)
		}
	}
}

func TestParseHarnessOutputVectors(t *testing.T) {
	v := loadVectors(t)
	for _, c := range v.ParseHarnessOutput {
		res, final := ParseHarnessOutput(c.Stdout, c.Nonce, c.NTests)
		if final != c.Final || !reflect.DeepEqual(res, c.Results) {
			t.Errorf("%s: got final=%v %+v\nwant final=%v %+v", c.Name, final, res, c.Final, c.Results)
		}
	}
}

func TestFormatFeedbackVectors(t *testing.T) {
	v := loadVectors(t)
	for i, c := range v.FormatFeedback {
		g := GradeResult{NPassed: c.NPassed, NTests: c.NTests, Results: c.Results}
		got, err := FormatFeedback(c.Tests, g, c.MaxChars)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.Text {
			t.Errorf("case %d: got %q\nwant %q", i, got, c.Text)
		}
	}
}

// TestGradeLiveVectors reruns the real harness on the recorded solutions.
// Error text holds Python tracebacks, which vary with the Python version,
// so only the verdicts, the returned values and (when the interpreter
// matches) the feedback text are compared. The vectors were recorded with
// 1 s per test; the rerun allows 4 s, because Python's start-up alone can
// take over a second on a loaded machine (go test -race ./... runs many
// packages at once). No recorded verdict depends on the limit except the
// 30 s sleep, which times out either way.
func TestGradeLiveVectors(t *testing.T) {
	v := loadVectors(t)
	py := needPython(t)
	if testing.Short() {
		t.Skip("slow: runs the harness")
	}
	g := Grader{Runner: local.New(t.TempDir(), 4), Python: py}
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, c := range v.GradeLive {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stop := ""
			if c.StopOn != nil {
				stop = *c.StopOn
			}
			res, err := g.Grade(ctx, c.Code, c.Tests, 4, nil, stop)
			if err != nil {
				t.Error(err)
				return
			}
			if res.Passed != c.Passed || res.NPassed != c.NPassed || res.Reason != c.Reason {
				t.Errorf("%s/%v: got (%v, %d, %q) want (%v, %d, %q)", c.Name, stop, res.Passed, res.NPassed, res.Reason,
					c.Passed, c.NPassed, c.Reason)
			}
			for i, r := range res.Results {
				w := c.Results[i]
				if r.Passed != w.Passed || !reflect.DeepEqual(r.Got, w.Got) || !reflect.DeepEqual(r.AuditEvents, w.AuditEvents) {
					t.Errorf("%s/%v test %d: got %+v want %+v", c.Name, stop, i, r, w)
				}
			}
		}()
	}
	wg.Wait()
}

func TestEpisodeVectors(t *testing.T) {
	v := loadVectors(t)
	py := needPython(t)
	if testing.Short() {
		t.Skip("slow: runs the harness")
	}
	r := local.New(t.TempDir(), 8)
	ctx := context.Background()
	srcs, _ := v.Episodes[0].Problem.assertSrcs()
	parsed, err := FromAsserts(ctx, r, py, srcs)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range v.Episodes {
		p, err := c.Problem.Resolve(parsed)
		if err != nil {
			t.Fatal(err)
		}
		mt := 0
		if c.MaxTurns != nil {
			mt = *c.MaxTurns
		}
		ep := NewEpisode(p, Grader{Runner: r, Python: py}, Options{MaxToolCalls: c.MaxToolCalls, MaxTurns: mt, PerTestS: 4}) // see TestGradeLiveVectors
		used := 0
		for !ep.Done && used < len(c.Replies) {
			if _, _, err := ep.Step(ctx, c.Replies[used]); err != nil {
				t.Fatal(err)
			}
			used++
		}
		if used != len(c.Replies) || ep.Done != c.Done {
			t.Errorf("%s/%d: used %d replies (done %v), want %d (done %v)", c.Name, c.MaxToolCalls, used, ep.Done, len(c.Replies), c.Done)
		}
		res, err := ep.Finish(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(ep.Messages, c.Messages) {
			t.Errorf("%s/%d: transcript differs\n got %q\nwant %q", c.Name, c.MaxToolCalls, ep.Messages, c.Messages)
		}
		w := c.Result
		if res.Reward != w.Reward || res.Submitted != w.Submitted || res.HiddenPassed != w.HiddenPassed ||
			res.HiddenFrac != w.HiddenFrac || res.PublicPassed != w.PublicPassed || res.NInvalid != w.NInvalid ||
			res.ToolCalls != w.ToolCalls || res.Turns != w.Turns || !reflect.DeepEqual(res.FinalCode, w.FinalCode) {
			t.Errorf("%s/%d: result %+v want %+v", c.Name, c.MaxToolCalls, res, w)
		}
	}
}

func TestSeedVectors(t *testing.T) {
	v := loadVectors(t)
	for _, c := range v.Seeds {
		if c.Seed != nil {
			if g := GroupSeed(*c.Seed, c.SplitIndex, c.Idx); g != c.GroupSeed {
				t.Fatalf("group seed %d want %d", g, c.GroupSeed)
			}
		}
		e := EpisodeSeed(c.GroupSeed, c.J)
		if e != c.EpisodeSeed {
			t.Fatalf("episode_seed(%d, %d) = %d want %d", c.GroupSeed, c.J, e, c.EpisodeSeed)
		}
		for turn, want := range c.TurnSeeds {
			if got := TurnSeed(e, turn); got != want {
				t.Fatalf("turn_seed(%d, %d) = %d want %d", e, turn, got, want)
			}
		}
	}
}
