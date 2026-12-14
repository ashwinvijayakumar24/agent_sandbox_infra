// Package trace defines the recorded-episode format that drives the replay
// agent. One episode is one JSON object per line in a .jsonl or .jsonl.gz
// file. The Python RecordingSandbox (clients/python/asi_sandbox) writes the
// same format, so the hashing rules here and there must stay identical.
package trace

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// Version is bumped whenever the format or hashing rules change.
//
//   - 1: hashes only; per-run working directories normalized.
//   - 2: Python installation paths normalized too, and the normalized
//     stdout text (capped) stored next to its hash, so a later replay can
//     re-normalize both sides and show a real diff.
//   - 3: memory addresses in object reprs ("at 0x155554e71120") normalized;
//     they are stable on one machine but differ between machines.
const Version = 3

// MaxStoredOutput caps the stdout text kept in an Observation.
const MaxStoredOutput = 64 << 10

// Episode is one recorded agent trajectory.
type Episode struct {
	Version int    `json:"v"`
	ID      string `json:"id"`
	TaskID  string `json:"task_id"`
	// Class is the workload class: short, medium, adversarial, heavy.
	Class  string         `json:"class"`
	Source string         `json:"source"`
	Steps  []Step         `json:"steps"`
	Reward *float64       `json:"reward,omitempty"`
	Meta   map[string]any `json:"meta,omitempty"`
}

// Step is one model turn followed by one sandbox call. Concurrent sandbox
// calls from one turn (the RL repo grades hidden and public tests at once)
// share a Group number and are replayed concurrently.
type Step struct {
	Group            int                `json:"group"`
	ModelLatencyS    float64            `json:"model_latency_s"`
	PromptTokens     int                `json:"prompt_tokens,omitempty"`
	CompletionTokens int                `json:"completion_tokens,omitempty"`
	Run              sandbox.RunRequest `json:"run"`
	Obs              Observation        `json:"obs"`
}

// Observation is what the sandbox returned, reduced to hashes so traces stay
// small and comparisons are exact.
type Observation struct {
	ExitCode  *int    `json:"exit_code"`
	TimedOut  bool    `json:"timed_out"`
	StdoutSHA string  `json:"stdout_sha"`
	StderrSHA string  `json:"stderr_sha"`
	StdoutLen int     `json:"stdout_len"`
	StderrLen int     `json:"stderr_len"`
	WallS     float64 `json:"wall_s"`
	// Stdout is the normalized stdout text (version 2, capped at
	// MaxStoredOutput). StdoutTruncated is set when it was cut.
	Stdout          *string `json:"stdout,omitempty"`
	StdoutTruncated bool    `json:"stdout_truncated,omitempty"`
}

// tmpPath matches per-run working directories on Linux and macOS, which
// differ between recording and replay and must not cause mismatches.
var tmpPath = regexp.MustCompile(`(?:/private)?(?:/var/folders/[^\s'"]+?/T|/tmp)/[A-Za-z0-9_.\-]+`)

// pyLib matches a Python installation's library directory, which appears in
// tracebacks and differs between hosts, containers and symlinked paths to
// the same environment (the RL repo runs the realpath of sys.executable).
var pyLib = regexp.MustCompile(`[^\s'"\\]*/lib/python3\.\d+/`)

// hexAddr matches a memory address as Python prints it in a repr. Eight or
// more hex digits keeps ordinary small hex values (0xff) intact.
var hexAddr = regexp.MustCompile(`\b0x[0-9a-fA-F]{8,}\b`)

// Normalize removes run-specific noise from output before hashing, under
// the current version's rules.
func Normalize(s string) string { return NormalizeVersion(Version, s) }

// NormalizeVersion applies the rules of a given trace version. A replay of
// an older trace must hash with that trace's rules, or identical output
// would compare unequal to the stored hash.
func NormalizeVersion(v int, s string) string {
	if v >= 2 {
		s = pyLib.ReplaceAllString(s, "<PYLIB>/")
	}
	if v >= 3 {
		s = hexAddr.ReplaceAllString(s, "0x<ADDR>")
	}
	return tmpPath.ReplaceAllString(s, "<WORKDIR>")
}

// Hash returns the hex SHA-256 of the normalized text.
func Hash(s string) string { return HashVersion(Version, s) }

// HashVersion hashes under a given trace version's rules.
func HashVersion(v int, s string) string {
	h := sha256.Sum256([]byte(NormalizeVersion(v, s)))
	return hex.EncodeToString(h[:])
}

// Observe reduces a result to an Observation under the current rules.
func Observe(r sandbox.RunResult) Observation { return ObserveVersion(Version, r) }

// ObserveVersion reduces a result to an Observation whose hashes follow a
// given trace version's rules, for comparison with a recording of that
// version. The stored text always uses the current rules.
func ObserveVersion(v int, r sandbox.RunResult) Observation {
	o := Observation{
		ExitCode: r.ExitCode, TimedOut: r.TimedOut,
		StdoutSHA: HashVersion(v, r.Stdout), StderrSHA: HashVersion(v, r.Stderr),
		StdoutLen: len(r.Stdout), StderrLen: len(r.Stderr), WallS: r.WallS,
	}
	n := Normalize(r.Stdout)
	if len(n) > MaxStoredOutput {
		n, o.StdoutTruncated = n[:MaxStoredOutput], true
	}
	o.Stdout = &n
	return o
}

// WithoutText returns the observation without its stored text.
func (o Observation) WithoutText() Observation {
	o.Stdout, o.StdoutTruncated = nil, false
	return o
}

// Matches reports whether a replayed observation equals the recorded one.
// Only stdout and the exit code are compared: stderr carries interpreter
// warnings and timing noise that the agent never sees in the RL repo, which
// parses results from stdout.
func (o Observation) Matches(other Observation) bool {
	if (o.ExitCode == nil) != (other.ExitCode == nil) {
		return false
	}
	if o.ExitCode != nil && *o.ExitCode != *other.ExitCode {
		return false
	}
	// When both sides carry full text, re-normalize under the current rules,
	// so traces recorded before a normalization rule existed still compare.
	if o.Stdout != nil && other.Stdout != nil && !o.StdoutTruncated && !other.StdoutTruncated {
		return Normalize(*o.Stdout) == Normalize(*other.Stdout)
	}
	return o.StdoutSHA == other.StdoutSHA
}

// Groups returns the step indices grouped by Group, in order.
func (e Episode) Groups() [][]int {
	var out [][]int
	for i, s := range e.Steps {
		if i == 0 || s.Group != e.Steps[i-1].Group {
			out = append(out, nil)
		}
		out[len(out)-1] = append(out[len(out)-1], i)
	}
	return out
}

// ReadDir loads every .jsonl and .jsonl.gz file under dir (sorted by name).
func ReadDir(dir string) ([]Episode, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(p, ".jsonl") || strings.HasSuffix(p, ".jsonl.gz")) {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var eps []Episode
	for _, f := range files {
		got, err := ReadFile(f)
		if err != nil {
			return nil, err
		}
		eps = append(eps, got...)
	}
	return eps, nil
}

// ReadFile loads one trace file.
func ReadFile(path string) ([]Episode, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		defer gz.Close()
		r = gz
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var eps []Episode
	line := 0
	for sc.Scan() {
		line++
		if len(strings.TrimSpace(sc.Text())) == 0 {
			continue
		}
		var e Episode
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		// Older versions stay readable: version 1 only lacks stored text,
		// and its steps are compared by hash.
		if e.Version < 1 || e.Version > Version {
			return nil, fmt.Errorf("%s:%d: trace version %d, want 1 to %d", path, line, e.Version, Version)
		}
		eps = append(eps, e)
	}
	return eps, sc.Err()
}

// Writer appends episodes to a JSONL file.
type Writer struct {
	f   *os.File
	enc *json.Encoder
}

// Create opens path for writing.
func Create(path string) (*Writer, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &Writer{f: f, enc: json.NewEncoder(f)}, nil
}

// Write appends one episode.
func (w *Writer) Write(e Episode) error {
	e.Version = Version
	return w.enc.Encode(e)
}

// Close flushes and closes the file.
func (w *Writer) Close() error { return w.f.Close() }
