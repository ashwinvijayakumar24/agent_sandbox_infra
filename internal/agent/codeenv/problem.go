package codeenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// TestCase is one test: Call is a Python expression that calls the
// solution ("add(1, 2)"), Expected a plain literal ("3"). It mirrors
// pts.sandbox.grading.TestCase.
type TestCase struct {
	Call     string `json:"call"`
	Expected string `json:"expected"`
}

// AsAssert is how the test is shown to the model.
func (t TestCase) AsAssert() string { return "assert " + t.Call + " == " + t.Expected }

// Problem mirrors pts.envs.code_env.CodeProblem.
type Problem struct {
	ID          string     `json:"id"`
	Statement   string     `json:"statement"`
	EntryPoint  string     `json:"entry_point"`
	PublicTests []TestCase `json:"public_tests"`
	HiddenTests []TestCase `json:"hidden_tests"`
	Canary      bool       `json:"canary"`
}

// RawProblem is a problem row as the RL repo stores it: tests are either
// "assert f(x) == y" strings or {"call", "expected"} objects. Extra fields
// (reference_solution, source, ...) are ignored, as CodeProblem.from_dict
// ignores them.
type RawProblem struct {
	ID          string            `json:"id"`
	Statement   string            `json:"statement"`
	EntryPoint  string            `json:"entry_point"`
	PublicTests []json.RawMessage `json:"public_tests"`
	HiddenTests []json.RawMessage `json:"hidden_tests"`
	Canary      any               `json:"canary"`
}

// pyTruthy is bool(x) for a decoded JSON value.
func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// assertSrcs returns the "assert ..." strings among tests, in order.
func (r RawProblem) assertSrcs() ([]string, error) {
	var out []string
	for _, xs := range [][]json.RawMessage{r.PublicTests, r.HiddenTests} {
		for _, x := range xs {
			var s string
			if json.Unmarshal(x, &s) == nil {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// Resolve converts the row into a Problem. String tests are looked up in
// parsed, which maps each "assert ..." source to the TestCase that
// TestCase.from_assert gives for it (see FromAsserts).
func (r RawProblem) Resolve(parsed map[string]TestCase) (Problem, error) {
	conv := func(xs []json.RawMessage) ([]TestCase, error) {
		out := make([]TestCase, 0, len(xs))
		for _, x := range xs {
			var s string
			if json.Unmarshal(x, &s) == nil {
				tc, ok := parsed[s]
				if !ok {
					return nil, fmt.Errorf("test %q was not parsed", s)
				}
				out = append(out, tc)
				continue
			}
			var tc TestCase
			if err := json.Unmarshal(x, &tc); err != nil {
				return nil, fmt.Errorf("test %s: %w", x, err)
			}
			out = append(out, tc)
		}
		return out, nil
	}
	pub, err := conv(r.PublicTests)
	if err != nil {
		return Problem{}, err
	}
	hid, err := conv(r.HiddenTests)
	if err != nil {
		return Problem{}, err
	}
	if r.ID == "" || r.EntryPoint == "" {
		return Problem{}, errors.New("problem needs an id and an entry_point")
	}
	return Problem{ID: r.ID, Statement: r.Statement, EntryPoint: r.EntryPoint, PublicTests: pub, HiddenTests: hid,
		Canary: pyTruthy(r.Canary)}, nil
}

// fromAssertSrc is TestCase.from_assert run over a JSON list of sources. It
// is the RL repo's own logic (ast.parse, ast.unparse, ast.literal_eval), so
// the call and expected text, which appear in the prompt, are exactly
// Python's. Go cannot reproduce ast.unparse, so this runs in Python.
const fromAssertSrc = `import ast, json, sys
out = []
for src in json.loads(sys.stdin.read()):
    try:
        node = ast.parse(src.strip()).body[0]
        if not (isinstance(node, ast.Assert) and isinstance(node.test, ast.Compare)
                and len(node.test.ops) == 1 and isinstance(node.test.ops[0], ast.Eq)):
            raise ValueError(f"not of the form 'assert <call> == <literal>': {src!r}")
        expected = ast.unparse(node.test.comparators[0])
        ast.literal_eval(expected)
        out.append({"call": ast.unparse(node.test.left), "expected": expected})
    except Exception as e:
        out.append({"error": f"{type(e).__name__}: {e}"})
sys.stdout.write(json.dumps(out))
`

// FromAsserts parses "assert <call> == <literal>" sources the way
// TestCase.from_assert does, by running that logic with python in r (a
// fresh sandbox, before any untrusted code has run in it). A source that
// from_assert would reject is an error: the RL repo fails to load such a
// problem too.
func FromAsserts(ctx context.Context, r sandbox.Runner, python string, srcs []string) (map[string]TestCase, error) {
	out := map[string]TestCase{}
	if len(srcs) == 0 {
		return out, nil
	}
	in, _ := json.Marshal(srcs)
	stdin := string(in)
	res, err := r.Run(ctx, sandbox.RunRequest{
		Files: map[string]string{}, Cmd: []string{python, "-I", "-B", "-c", fromAssertSrc}, Stdin: &stdin,
		Limits: sandbox.Limits{WallS: 30, CPUS: 30, MaxOutputBytes: 8_000_000}.WithDefaults(),
	})
	if err != nil {
		return nil, err
	}
	if res.ExitCode == nil || *res.ExitCode != 0 || res.StdoutTruncated {
		return nil, fmt.Errorf("parsing tests failed (exit %v, timed out %v): %s", res.ExitCode, res.TimedOut, res.Stderr)
	}
	var parsed []struct {
		Call     string `json:"call"`
		Expected string `json:"expected"`
		Error    string `json:"error"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &parsed); err != nil || len(parsed) != len(srcs) {
		return nil, fmt.Errorf("parsing tests: bad output: %v", err)
	}
	for i, p := range parsed {
		if p.Error != "" {
			return nil, fmt.Errorf("test %q: %s", srcs[i], p.Error)
		}
		out[srcs[i]] = TestCase{Call: p.Call, Expected: p.Expected}
	}
	return out, nil
}

// LoadProblem resolves a raw row into a Problem, parsing any string tests
// with python in r.
func LoadProblem(ctx context.Context, r sandbox.Runner, python string, raw RawProblem) (Problem, error) {
	srcs, _ := raw.assertSrcs()
	parsed, err := FromAsserts(ctx, r, python, srcs)
	if err != nil {
		return Problem{}, err
	}
	return raw.Resolve(parsed)
}
