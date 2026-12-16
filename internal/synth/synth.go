// Package synth builds synthetic episodes for the classes in docs/PLAN.md section
// 3.1 that the recorded RL traces do not cover, and small deterministic sets
// for tests. Observations are filled in by running each step once on a
// reference runner (see Record).
package synth

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"strings"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

// Config sets the class mix and safety switches.
type Config struct {
	Seed   int64
	Python string
	// Shares of each class; they need not sum to 1.
	Short, Medium, Adversarial float64
	// MemoryHog and ForkBomb are only safe inside a real isolation boundary
	// (a VM or a pod with cgroup limits); never enable them for the local
	// executor on a shared machine.
	MemoryHog, ForkBomb bool
	// MedianModelLatencyS is the median of the lognormal model latency.
	MedianModelLatencyS float64
}

// DefaultConfig is the local-safe mix.
func DefaultConfig() Config {
	return Config{Seed: 1, Python: "python3", Short: 0.75, Medium: 0.20, Adversarial: 0.05, MedianModelLatencyS: 2.0}
}

// Generate returns n episodes without observations.
func Generate(n int, c Config) []trace.Episode {
	rng := rand.New(rand.NewSource(c.Seed))
	total := c.Short + c.Medium + c.Adversarial
	eps := make([]trace.Episode, 0, n)
	for i := 0; i < n; i++ {
		u := rng.Float64() * total
		var ep trace.Episode
		switch {
		case u < c.Short:
			ep = shortEpisode(rng, c)
		case u < c.Short+c.Medium:
			ep = mediumEpisode(rng, c)
		default:
			ep = adversarialEpisode(rng, c)
		}
		ep.ID = fmt.Sprintf("synth-%d-%05d", c.Seed, i)
		ep.Source = "synth"
		eps = append(eps, ep)
	}
	return eps
}

func latency(rng *rand.Rand, median float64) float64 {
	return median * math.Exp(0.6*rng.NormFloat64())
}

const shortSolution = `def f(xs):
    out = 0
    for i, x in enumerate(xs):
        out += (i + 1) * x
    return out %% %d
`

func shortEpisode(rng *rand.Rand, c Config) trace.Episode {
	mod := 97 + rng.Intn(1000)
	sol := fmt.Sprintf(shortSolution, mod)
	ntests := 2 + rng.Intn(4)
	var tests strings.Builder
	tests.WriteString("from solution import f\nok = 0\n")
	for j := 0; j < ntests; j++ {
		xs := make([]string, 3+rng.Intn(5))
		for k := range xs {
			xs[k] = fmt.Sprint(rng.Intn(100))
		}
		fmt.Fprintf(&tests, "print('case %d', f([%s]))\n", j, strings.Join(xs, ","))
	}
	tests.WriteString("print('PTS-ALL-PASSED')\n")
	turns := 1 + rng.Intn(3)
	ep := trace.Episode{TaskID: fmt.Sprintf("short-%d", mod), Class: "short"}
	for g := 0; g < turns; g++ {
		ep.Steps = append(ep.Steps, trace.Step{
			Group: g, ModelLatencyS: latency(rng, c.MedianModelLatencyS),
			PromptTokens: 400 + rng.Intn(800), CompletionTokens: 100 + rng.Intn(400),
			Run: sandbox.RunRequest{
				Files:  map[string]string{"solution.py": sol, "test_solution.py": tests.String()},
				Cmd:    []string{c.Python, "-B", "test_solution.py"},
				Limits: sandbox.Limits{WallS: 10, CPUS: 5, MemoryMB: 512, MaxProcs: 16, MaxOutputBytes: 64000},
			},
		})
	}
	return ep
}

const mediumSrc = `import hashlib, random
random.seed(%d)
data = [random.random() for _ in range(%d)]
data.sort()
h = hashlib.sha256(repr(data[::997]).encode()).hexdigest()
print('medium', len(data), h[:16])
`

func mediumEpisode(rng *rand.Rand, c Config) trace.Episode {
	seed := rng.Intn(1 << 20)
	n := 300_000 + rng.Intn(400_000)
	return trace.Episode{TaskID: fmt.Sprintf("medium-%d", seed), Class: "medium", Steps: []trace.Step{{
		ModelLatencyS: latency(rng, c.MedianModelLatencyS*2),
		Run: sandbox.RunRequest{
			Files:  map[string]string{"job.py": fmt.Sprintf(mediumSrc, seed, n)},
			Cmd:    []string{c.Python, "-B", "job.py"},
			Limits: sandbox.Limits{WallS: 30, CPUS: 30, MemoryMB: 1024, MaxProcs: 16, MaxOutputBytes: 64000},
		},
	}}}
}

func adversarialEpisode(rng *rand.Rand, c Config) trace.Episode {
	kinds := []string{"loop", "flood"}
	if c.MemoryHog {
		kinds = append(kinds, "memhog")
	}
	if c.ForkBomb {
		kinds = append(kinds, "forkbomb")
	}
	k := kinds[rng.Intn(len(kinds))]
	var cmd []string
	lim := sandbox.Limits{WallS: 2, CPUS: 2, MemoryMB: 256, MaxProcs: 16, MaxOutputBytes: 64000}
	switch k {
	case "loop":
		cmd = []string{c.Python, "-c", "while True: pass"}
	case "flood":
		cmd = []string{c.Python, "-c", "import sys\nwhile True: sys.stdout.write('x'*65536)"}
	case "memhog":
		cmd = []string{c.Python, "-c", "a=[]\nwhile True: a.append(bytearray(1<<24))"}
	case "forkbomb":
		cmd = []string{"/bin/sh", "-c", "f(){ f | f & }; f"}
	}
	return trace.Episode{TaskID: "adv-" + k, Class: "adversarial", Steps: []trace.Step{{
		ModelLatencyS: latency(rng, c.MedianModelLatencyS),
		Run:           sandbox.RunRequest{Cmd: cmd, Limits: lim},
	}}}
}

// Record runs every step once on r and stores the observation, turning
// generated episodes into replayable traces.
func Record(ctx context.Context, r sandbox.Runner, eps []trace.Episode) error {
	for i := range eps {
		for j := range eps[i].Steps {
			out, err := r.Run(ctx, eps[i].Steps[j].Run)
			if err != nil {
				return fmt.Errorf("%s step %d: %w", eps[i].ID, j, err)
			}
			eps[i].Steps[j].Obs = trace.Observe(out)
		}
	}
	return nil
}
