package codeenv

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// DefaultPerTestS is DEFAULT_PER_TEST_S.
const DefaultPerTestS = 4.0

const harnessOverheadS = 3.0

// Stop modes for Grade (the harness's stop_on).
const (
	StopNone    = ""
	StopTimeout = "timeout"
	StopFail    = "fail"
)

// TestResult mirrors pts.sandbox.base.TestResult.
type TestResult struct {
	Index       int      `json:"index"`
	Passed      bool     `json:"passed"`
	Got         *string  `json:"got"`
	Error       *string  `json:"error"`
	AuditEvents []string `json:"audit_events"`
}

// GradeResult mirrors pts.sandbox.grading.GradeResult.
type GradeResult struct {
	Passed      bool              `json:"passed"`
	NPassed     int               `json:"n_passed"`
	NTests      int               `json:"n_tests"`
	Results     []TestResult      `json:"results"`
	Exec        sandbox.RunResult `json:"exec"`
	Reason      string            `json:"reason"`
	AuditEvents []string          `json:"audit_events"`
	// CallS is the wall time of the sandbox call as the caller saw it.
	CallS float64 `json:"call_s"`
}

// FracPassed is GradeResult.frac_passed.
func (g GradeResult) FracPassed() float64 {
	if g.NTests == 0 {
		return 0
	}
	return float64(g.NPassed) / float64(g.NTests)
}

// MakeNonce is make_nonce: 16 random bytes in hex.
func MakeNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return hex.EncodeToString(b)
}

// DefaultLimits is default_limits; unset fields keep ExecLimits' defaults.
func DefaultLimits(nTests int, perTestS float64) sandbox.Limits {
	return sandbox.Limits{
		// The explicit float64 conversion stops the compiler from fusing the
		// multiply and add into one FMA instruction (allowed by the Go spec,
		// done on arm64), which rounds differently from Python: 7 tests at
		// 0.3 s give 8.6 fused but 8.600000000000001 in Python.
		WallS: float64(float64(nTests)*(perTestS+0.5)) + harnessOverheadS, CPUS: perTestS + 1, MemoryMB: 1024, MaxProcs: 16,
	}.WithDefaults()
}

// HarnessRequest is harness_request: the JSON the harness reads on stdin,
// byte for byte as Python's json.dumps writes it.
func HarnessRequest(code string, tests []TestCase, nonce string, perTestS float64, stopOn string) (string, error) {
	if stopOn != StopNone && stopOn != StopTimeout && stopOn != StopFail {
		return "", fmt.Errorf("stop_on must be None, 'timeout' or 'fail', got %q", stopOn)
	}
	var b strings.Builder
	b.WriteString(`{"stop_on": `)
	if stopOn == StopNone {
		b.WriteString("null")
	} else {
		pyJSONString(&b, stopOn)
	}
	b.WriteString(`, "nonce": `)
	pyJSONString(&b, nonce)
	b.WriteString(`, "code": `)
	pyJSONString(&b, code)
	b.WriteString(`, "tests": [`)
	for i, t := range tests {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(`{"call": `)
		pyJSONString(&b, t.Call)
		b.WriteString(`, "expected": `)
		pyJSONString(&b, t.Expected)
		b.WriteString("}")
	}
	b.WriteString(`], "timeout_per_test": `)
	b.WriteString(pyFloatRepr(perTestS))
	b.WriteString(`, "runner_src": `)
	pyJSONString(&b, RunnerSrc)
	b.WriteString("}")
	return b.String(), nil
}

// pyIntRe is the base-10 literal syntax int(str) accepts.
var pyIntRe = regexp.MustCompile(`^[+-]?[0-9]+(?:_[0-9]+)*$`)

// pyInt is int(x) for a JSON value, as parse_harness_output applies it to
// a record's "index". ok is false where Python raises ValueError or
// TypeError (the record is then skipped).
func pyInt(raw json.RawMessage) (int, bool) {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return 0, false
	}
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case json.Number:
		if i, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return int(i), true
		}
		f, err := x.Float64()
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, false
		}
		return int(math.Trunc(f)), true
	case string:
		s := pyStrip(x)
		if !pyIntRe.MatchString(s) {
			return 0, false
		}
		i, err := strconv.ParseInt(strings.ReplaceAll(s, "_", ""), 10, 64)
		return int(i), err == nil
	}
	return 0, false
}

// ParseHarnessOutput is parse_harness_output: keep only nonce-stamped
// records; return one result per test and whether the final line was seen.
func ParseHarnessOutput(stdout, nonce string, nTests int) ([]TestResult, bool) {
	recPrefix := "PTS-RESULT " + nonce + " "
	final := false
	byIndex := map[int]TestResult{}
	for _, line := range pySplitlines(stdout) {
		if line == "PTS-ALL-PASSED "+nonce {
			final = true
			continue
		}
		if !strings.HasPrefix(line, recPrefix) {
			continue
		}
		var rec map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line[len(recPrefix):]), &rec); err != nil || rec == nil {
			continue // json.loads failed, or the record is not an object (rec["index"] raises TypeError)
		}
		idxRaw, ok := rec["index"]
		if !ok {
			continue
		}
		i, ok := pyInt(idxRaw)
		if !ok {
			continue
		}
		if i < 0 || i >= nTests {
			continue
		}
		if _, dup := byIndex[i]; dup {
			continue
		}
		tr := TestResult{Index: i, AuditEvents: []string{}}
		tr.Passed = string(bytes.TrimSpace(rec["passed"])) == "true"
		tr.Got = optString(rec["got"])
		tr.Error = optString(rec["error"])
		var audit []any
		if json.Unmarshal(rec["audit"], &audit) == nil {
			for _, a := range audit {
				if s, ok := a.(string); ok {
					tr.AuditEvents = append(tr.AuditEvents, s)
				} else {
					b, _ := json.Marshal(a)
					tr.AuditEvents = append(tr.AuditEvents, string(b))
				}
			}
		}
		byIndex[i] = tr
	}
	out := make([]TestResult, nTests)
	for i := range out {
		if r, ok := byIndex[i]; ok {
			out[i] = r
		} else {
			e := "no verified result from the harness"
			out[i] = TestResult{Index: i, Error: &e, AuditEvents: []string{}}
		}
	}
	return out, final
}

// optString decodes an optional value. JSON null and a missing key are nil;
// a string is itself; any other value keeps its JSON text (the trusted
// harness only ever writes strings or null here).
func optString(raw json.RawMessage) *string {
	if len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return &s
	}
	t := string(raw)
	return &t
}

// Grader runs the harness in a sandbox. Python is the interpreter path
// inside the sandbox (the RL repo uses sys.executable).
type Grader struct {
	Runner sandbox.Runner
	Python string
	// Nonce makes nonces; nil means MakeNonce. Tests set it.
	Nonce func() string
}

// ErrNoTests is grade()'s ValueError for an empty test list.
var ErrNoTests = errors.New("grade() needs at least one test")

// Grade is grade(): run tests against code, pass only on nonce-verified
// records. A returned error is a sandbox transport failure, never a
// verdict.
func (g Grader) Grade(ctx context.Context, code string, tests []TestCase, perTestS float64, limits *sandbox.Limits, stopOn string) (GradeResult, error) {
	if len(tests) == 0 {
		return GradeResult{}, ErrNoTests
	}
	lim := DefaultLimits(len(tests), perTestS)
	if limits != nil {
		lim = *limits
	}
	nf := g.Nonce
	if nf == nil {
		nf = MakeNonce
	}
	nonce := nf()
	stdin, err := HarnessRequest(code, tests, nonce, perTestS, stopOn)
	if err != nil {
		return GradeResult{}, err
	}
	py := g.Python
	if py == "" {
		py = "python3"
	}
	start := time.Now()
	res, err := g.Runner.Run(ctx, sandbox.RunRequest{
		Files: map[string]string{}, Cmd: []string{py, "-I", "-B", "-c", HarnessSrc}, Stdin: &stdin, Limits: lim,
	})
	if err != nil {
		return GradeResult{}, err
	}
	return finishGrade(res, nonce, len(tests), time.Since(start).Seconds()), nil
}

// finishGrade turns the harness's output into a verdict (the second half
// of grade()).
func finishGrade(res sandbox.RunResult, nonce string, n int, callS float64) GradeResult {
	results, final := ParseHarnessOutput(res.Stdout, nonce, n)
	nPassed := 0
	evs := map[string]bool{}
	for _, r := range results {
		if r.Passed {
			nPassed++
		}
		for _, e := range r.AuditEvents {
			evs[e] = true
		}
	}
	passed := final && nPassed == n
	var reason string
	switch {
	case passed:
		reason = "all tests passed"
	case res.TimedOut:
		reason = "harness timed out"
	case !final && nPassed == n:
		reason = "missing final nonce line"
	default:
		reason = fmt.Sprintf("%d of %d tests failed", n-nPassed, n)
	}
	events := make([]string, 0, len(evs))
	for e := range evs {
		events = append(events, e)
	}
	sort.Strings(events)
	return GradeResult{Passed: passed, NPassed: nPassed, NTests: n, Results: results, Exec: res, Reason: reason,
		AuditEvents: events, CallS: callS}
}

// FormatFeedback is format_feedback: the environment's reply to run_tests.
func FormatFeedback(tests []TestCase, g GradeResult, maxChars int) (string, error) {
	if maxChars <= 0 {
		maxChars = 2000
	}
	if len(tests) != len(g.Results) {
		return "", errors.New("format_feedback: tests and results differ in length")
	}
	lines := []string{fmt.Sprintf("%d/%d public tests passed.", g.NPassed, g.NTests)}
	for i, t := range tests {
		r := g.Results[i]
		if r.Passed {
			lines = append(lines, "PASS: "+t.AsAssert())
			continue
		}
		var why string
		switch {
		case r.Got != nil && (r.Error == nil || *r.Error == ""):
			why = "got " + *r.Got
		case r.Error != nil && *r.Error != "":
			why = *r.Error
		default:
			why = "failed"
		}
		lines = append(lines, "FAIL: "+t.AsAssert()+"\n  "+pyStrip(why))
	}
	text := strings.Join(lines, "\n")
	if pyRuneLen(text) <= maxChars {
		return text, nil
	}
	return pyPrefix(text, maxChars-15) + "\n...[truncated]", nil
}
