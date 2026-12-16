package replay

import (
	"math"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/stats"
)

// Report summarizes a replay. Every field is defined in docs/PLAN.md section 3.2
// or below.
type Report struct {
	Episodes   int `json:"episodes"`
	Steps      int `json:"steps"`
	Errors     int `json:"errors"`
	Compared   int `json:"compared_steps"`
	Mismatches int `json:"mismatches"`
	// Nondeterministic counts compared steps that differed from the
	// recording but also differed between their own reruns; they are not
	// in Mismatches. See Options.Recheck.
	Nondeterministic int     `json:"nondeterministic_steps"`
	MismatchRate     float64 `json:"mismatch_rate"`
	TimedOutSteps    int     `json:"timed_out_steps"`
	WallS            float64 `json:"wall_s"`
	TrajPerHour      float64 `json:"trajectories_per_hour"`
	EpisodeP50S      float64 `json:"episode_latency_p50_s"`
	EpisodeP99S      float64 `json:"episode_latency_p99_s"`
	ExecP50S         float64 `json:"exec_wall_p50_s"`
	ExecP99S         float64 `json:"exec_wall_p99_s"`
	// ExecSlowdownP50 is the median of replayed exec wall time divided by
	// recorded exec wall time, for compared steps.
	ExecSlowdownP50 float64            `json:"exec_slowdown_p50"`
	ByClass         map[string]int     `json:"episodes_by_class"`
	MismatchSamples []MismatchSample   `json:"mismatch_samples,omitempty"`
	Extra           map[string]float64 `json:"extra,omitempty"`
}

// MismatchSample identifies one mismatching step for debugging.
type MismatchSample struct {
	Episode string `json:"episode"`
	Step    int    `json:"step"`
	WantRC  *int   `json:"want_exit_code"`
	GotRC   *int   `json:"got_exit_code"`
	WantLen int    `json:"want_stdout_len"`
	GotLen  int    `json:"got_stdout_len"`
	Err     string `json:"error,omitempty"`
}

// Summarize builds a Report from results and the run's wall time.
func Summarize(res []EpisodeResult, wall time.Duration) Report {
	rep := Report{Episodes: len(res), WallS: wall.Seconds(), ByClass: map[string]int{}}
	var epLat, exec, slow []float64
	for _, e := range res {
		rep.ByClass[e.Class]++
		epLat = append(epLat, e.End.Sub(e.Start).Seconds())
		for _, s := range e.Steps {
			rep.Steps++
			if s.Err != "" {
				rep.Errors++
				if len(rep.MismatchSamples) < 20 {
					rep.MismatchSamples = append(rep.MismatchSamples, MismatchSample{Episode: e.ID, Step: s.Step, Err: s.Err})
				}
				continue
			}
			exec = append(exec, s.Got.WallS)
			if s.Got.TimedOut || s.Recorded.TimedOut {
				rep.TimedOutSteps++
			}
			if s.Compared {
				rep.Compared++
				if s.Recorded.WallS > 0 {
					slow = append(slow, s.Got.WallS/s.Recorded.WallS)
				}
				if !s.Match && s.Nondeterministic {
					rep.Nondeterministic++
				} else if !s.Match {
					rep.Mismatches++
					if len(rep.MismatchSamples) < 20 {
						rep.MismatchSamples = append(rep.MismatchSamples, MismatchSample{
							Episode: e.ID, Step: s.Step, WantRC: s.Recorded.ExitCode, GotRC: s.Got.ExitCode,
							WantLen: s.Recorded.StdoutLen, GotLen: s.Got.StdoutLen,
						})
					}
				}
			}
		}
	}
	if rep.Compared > 0 {
		rep.MismatchRate = float64(rep.Mismatches) / float64(rep.Compared)
	}
	if rep.WallS > 0 {
		rep.TrajPerHour = float64(rep.Episodes) / rep.WallS * 3600
	}
	rep.EpisodeP50S = nz(stats.Percentile(epLat, 50))
	rep.EpisodeP99S = nz(stats.Percentile(epLat, 99))
	rep.ExecP50S = nz(stats.Percentile(exec, 50))
	rep.ExecP99S = nz(stats.Percentile(exec, 99))
	rep.ExecSlowdownP50 = nz(stats.Percentile(slow, 50))
	return rep
}

// nz maps NaN (no samples) to 0 so the report stays valid JSON.
func nz(x float64) float64 {
	if math.IsNaN(x) {
		return 0
	}
	return x
}
