package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/replay"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/local"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

// verdict is what the agent in a Job's pod reports, through the container's
// termination message. Times are Unix seconds on the node's clock.
type verdict struct {
	Episode          string  `json:"episode"`
	Start            float64 `json:"start"`
	End              float64 `json:"end"`
	ModelS           float64 `json:"model_s"`
	SandboxS         float64 `json:"sandbox_s"`
	Compared         int     `json:"compared"`
	Mismatches       int     `json:"mismatches"`
	Nondeterministic int     `json:"nondeterministic"`
}

func unix(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

// agentMain replays one episode inside the pod, with the same replay loop
// the asi worker uses. A mismatch is a result, not a crash, so it exits 0;
// only an infrastructure error exits non-zero and spends the Job's retries.
func agentMain(args []string) {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	dir := fs.String("episodes", "/episodes", "directory of one-episode trace files")
	index := fs.Int("index", 0, "episode to replay")
	scale := fs.Float64("latency-scale", 0.2, "model latency multiplier")
	recheck := fs.Int("recheck", 8, "reruns of a mismatching step")
	out := fs.String("out", "/dev/termination-log", "where to write the verdict")
	_ = fs.Parse(args)
	start := time.Now()
	eps, err := trace.ReadFile(episodeFile(*dir, *index))
	if err != nil || len(eps) != 1 {
		log.Fatalf("episode %d: %d read, %v", *index, len(eps), err)
	}
	r := replay.Episode(context.Background(), local.New("/tmp", 4), eps[0],
		replay.Options{LatencyScale: *scale, Python: "python3", Recheck: *recheck})
	v, err := judge(r)
	if err != nil {
		log.Fatal(err)
	}
	v.Start, v.End = unix(start), unix(time.Now())
	b, _ := json.Marshal(v)
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		log.Fatal(err)
	}
}

func judge(r replay.EpisodeResult) (verdict, error) {
	v := verdict{Episode: r.ID, ModelS: r.ModelS, SandboxS: r.SandboxS}
	for _, s := range r.Steps {
		switch {
		case s.Err != "":
			return v, fmt.Errorf("step %d: %s", s.Step, s.Err)
		case !s.Compared:
		case s.Match:
			v.Compared++
		case s.Nondeterministic:
			v.Compared++
			v.Nondeterministic++
		default:
			v.Compared++
			v.Mismatches++
		}
	}
	return v, nil
}

func episodeFile(dir string, i int) string { return fmt.Sprintf("%s/%06d.jsonl.gz", dir, i) }
