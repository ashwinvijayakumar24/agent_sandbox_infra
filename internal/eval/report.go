package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// Episode is one task of an eval run, as the report sees it.
type Episode struct {
	TaskID    string             `json:"task_id"`
	State     string             `json:"state"`
	ProblemID string             `json:"problem_id"`
	Kind      string             `json:"kind"`
	Sample    int                `json:"sample"`
	Output    *EpisodeOutput     `json:"output,omitempty"`
	Error     string             `json:"error,omitempty"`
	Timings   map[string]float64 `json:"timings,omitempty"`
}

// EpisodeOutput is the part of codellm.Output the report reads.
type EpisodeOutput struct {
	Reward           float64 `json:"reward"`
	HiddenPassed     bool    `json:"hidden_passed"`
	PublicPassed     bool    `json:"public_passed"`
	Submitted        bool    `json:"submitted"`
	ValidProtocol    bool    `json:"valid_protocol"`
	NInvalid         int     `json:"n_invalid"`
	ToolCalls        int     `json:"tool_calls"`
	Turns            int     `json:"turns"`
	FinishReason     string  `json:"finish_reason"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	ModelS           float64 `json:"model_s"`
	SandboxExecS     float64 `json:"sandbox_exec_s"`
}

// scored says whether an episode counts toward the score. SUCCEEDED and
// FAILED are results; TIMED_OUT is the task's fault (docs/PLAN.md 2.2), so it
// counts as a failure. ERRORED (the infrastructure could not produce an
// answer) and CANCELLED are left out and reported separately.
func scored(state string) bool {
	return state == store.Succeeded || state == store.Failed || state == store.TimedOut
}

func (e Episode) passed() bool { return e.Output != nil && e.Output.HiddenPassed }
func (e Episode) valid() bool  { return e.Output != nil && e.Output.ValidProtocol }

// Item is one problem's counts, as pts.train.code_task.per_item builds them.
type Item struct {
	ID               string `json:"id"`
	GreedyPass       int    `json:"greedy_pass"`
	GreedyValid      int    `json:"greedy_valid"`
	NGreedy          int    `json:"n_greedy"`
	NSampled         int    `json:"n_sampled"`
	SampledPass      int    `json:"sampled_pass"`
	SampledValid     int    `json:"sampled_valid"`
	SampledPassValid int    `json:"sampled_pass_valid"`
	PassAtK          int    `json:"pass_at_k"`
}

// PerItem groups scored episodes by problem, sorted by id (the order the RL
// repo's bootstrap resamples in).
func PerItem(eps []Episode) []Item {
	by := map[string]*Item{}
	for _, e := range eps {
		if !scored(e.State) {
			continue
		}
		it := by[e.ProblemID]
		if it == nil {
			it = &Item{ID: e.ProblemID}
			by[e.ProblemID] = it
		}
		p, v := b2i(e.passed()), b2i(e.valid())
		if e.Kind == "greedy" {
			it.GreedyPass, it.GreedyValid = p, v
			it.NGreedy = 1
			continue
		}
		it.NSampled++
		it.SampledPass += p
		it.SampledValid += v
		it.SampledPassValid += p * v
		it.PassAtK = max(it.PassAtK, p)
	}
	ids := make([]string, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Item, len(ids))
	for i, id := range ids {
		out[i] = *by[id]
	}
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ItemColumns is the RL repo's _COLS order (sampled_reward_pass is always
// the honest verdict here, since asi has no leaky reward mode).
var ItemColumns = []string{"sampled_pass", "n_sampled", "greedy_pass", "one", "sampled_valid", "sampled_pass_valid", "pass_at_k", "sampled_reward_pass"}

// ItemMatrix is item_matrix.
func ItemMatrix(items []Item) [][]float64 {
	m := make([][]float64, len(items))
	for i, it := range items {
		m[i] = []float64{float64(it.SampledPass), float64(it.NSampled), float64(it.GreedyPass), 1,
			float64(it.SampledValid), float64(it.SampledPassValid), float64(it.PassAtK), float64(it.SampledPass)}
	}
	return m
}

// ItemMetrics is item_metrics.
func ItemMetrics(s []float64) map[string]float64 {
	if len(s) < len(ItemColumns) { // no items at all: every metric is 0/0
		s = append(s, make([]float64, len(ItemColumns)-len(s))...)
	}
	return map[string]float64{
		"pass1_sampled":        s[0] / s[1],
		"pass1_greedy":         s[2] / s[3],
		"pass_at_k":            s[6] / s[3],
		"valid_rate":           s[4] / s[1],
		"pass_given_valid":     s[5] / s[4],
		"reward_pass1_sampled": s[7] / s[1],
	}
}

// PassAtKUnbiased is the unbiased estimator 1 - C(n-c, k) / C(n, k) for one
// problem with n samples and c passes (Chen et al. 2021), computed as a
// product to stay stable for large n.
func PassAtKUnbiased(n, c, k int) float64 {
	if n-c < k {
		return 1
	}
	p := 1.0
	for i := n - c + 1; i <= n; i++ {
		p *= 1 - float64(k)/float64(i)
	}
	return 1 - p
}

// F is a float that encodes NaN as JSON null.
type F float64

// MarshalJSON implements json.Marshaler.
func (f F) MarshalJSON() ([]byte, error) {
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
		return []byte("null"), nil
	}
	return json.Marshal(float64(f))
}

// JCI is a CI for JSON.
type JCI struct {
	Point F `json:"point"`
	Lo    F `json:"lo"`
	Hi    F `json:"hi"`
}

func jci(c CI) JCI { return JCI{F(c.Point), F(c.Lo), F(c.Hi)} }

// Report is eval_report.json.
type Report struct {
	RunID        string         `json:"run_id"`
	Name         string         `json:"name,omitempty"`
	Model        string         `json:"model,omitempty"`
	Split        string         `json:"split,omitempty"`
	Tasks        int            `json:"tasks"`
	ByState      map[string]int `json:"by_state"`
	Scored       int            `json:"scored_episodes"`
	Errored      int            `json:"errored"`
	TimedOut     int            `json:"timed_out"`
	Cancelled    int            `json:"cancelled"`
	Unfinished   int            `json:"unfinished"`
	Problems     int            `json:"problems"`
	SamplesPer   map[int]int    `json:"problems_by_scored_samples"`
	Pass1        JCI            `json:"pass1_sampled"`
	Pass1Greedy  *JCI           `json:"pass1_greedy,omitempty"`
	PassAtKAny   JCI            `json:"pass_at_k_any"` // the RL repo's pass_at_k: any sample passed
	ValidRate    JCI            `json:"valid_rate"`
	PassGivValid JCI            `json:"pass_given_valid"`
	PassAtK      map[string]F   `json:"pass_at_k_unbiased"`
	// Pass1ExclTimedOut leaves TIMED_OUT episodes out instead of counting
	// them as failures, to show how much the choice matters.
	Pass1ExclTimedOut F              `json:"pass1_sampled_excluding_timed_out"`
	MeanReward        F              `json:"mean_reward"`
	NBoot             int            `json:"n_boot"`
	BootSeed          uint64         `json:"bootstrap_seed"`
	FinishReasons     map[string]int `json:"finish_reasons"`
	MeanTurns         F              `json:"mean_turns"`
	MeanToolCalls     F              `json:"mean_tool_calls"`
	PromptTokens      int64          `json:"prompt_tokens"`
	CompletionTokens  int64          `json:"completion_tokens"`
	ModelS            F              `json:"model_s"`
	SandboxExecS      F              `json:"sandbox_exec_s"`
	SandboxHoldS      F              `json:"sandbox_hold_s"`
	ErrorSamples      []string       `json:"error_samples,omitempty"`
}

// Compute builds the report from a run's episodes.
func Compute(runID string, eps []Episode, nBoot int, seed uint64) Report {
	r := Report{RunID: runID, Tasks: len(eps), ByState: map[string]int{}, FinishReasons: map[string]int{},
		PassAtK: map[string]F{}, NBoot: nBoot, BootSeed: seed, SamplesPer: map[int]int{}}
	var turns, tools, reward float64
	var nOut int
	passNoTO, nNoTO := 0, 0
	for _, e := range eps {
		r.ByState[e.State]++
		switch {
		case e.State == store.Errored:
			r.Errored++
			if len(r.ErrorSamples) < 10 && e.Error != "" {
				r.ErrorSamples = append(r.ErrorSamples, e.Error)
			}
		case e.State == store.TimedOut:
			r.TimedOut++
		case e.State == store.Cancelled:
			r.Cancelled++
		case !scored(e.State):
			r.Unfinished++
		}
		if scored(e.State) {
			r.Scored++
			if e.Kind != "greedy" && e.State != store.TimedOut {
				nNoTO++
				passNoTO += b2i(e.passed())
			}
		}
		if t := e.Timings["attempt_s"]; t > 0 {
			r.SandboxHoldS += F(t)
		}
		if o := e.Output; o != nil {
			nOut++
			r.FinishReasons[o.FinishReason]++
			turns += float64(o.Turns)
			tools += float64(o.ToolCalls)
			reward += o.Reward
			r.PromptTokens += int64(o.PromptTokens)
			r.CompletionTokens += int64(o.CompletionTokens)
			r.ModelS += F(o.ModelS)
			r.SandboxExecS += F(o.SandboxExecS)
		}
	}
	if nOut > 0 {
		r.MeanTurns, r.MeanToolCalls, r.MeanReward = F(turns/float64(nOut)), F(tools/float64(nOut)), F(reward/float64(nOut))
	}
	r.Pass1ExclTimedOut = F(float64(passNoTO) / float64(nNoTO))
	items := PerItem(eps)
	r.Problems = len(items)
	hasGreedy := false
	for _, it := range items {
		r.SamplesPer[it.NSampled]++
		hasGreedy = hasGreedy || it.NGreedy > 0
	}
	ci := BootstrapCI(ItemMatrix(items), ItemMetrics, nBoot, seed, 0.05)
	r.Pass1, r.PassAtKAny = jci(ci["pass1_sampled"]), jci(ci["pass_at_k"])
	r.ValidRate, r.PassGivValid = jci(ci["valid_rate"]), jci(ci["pass_given_valid"])
	if hasGreedy {
		g := jci(ci["pass1_greedy"])
		r.Pass1Greedy = &g
	}
	maxN := 0
	for _, it := range items {
		maxN = max(maxN, it.NSampled)
	}
	for k := 1; k <= maxN; k++ {
		sum, n := 0.0, 0
		for _, it := range items {
			if it.NSampled >= k {
				sum += PassAtKUnbiased(it.NSampled, it.SampledPass, k)
				n++
			}
		}
		if n > 0 {
			r.PassAtK[fmt.Sprint(k)] = F(sum / float64(n))
		}
	}
	return r
}

// LoadEpisodes reads every task of a run with its result.
func LoadEpisodes(ctx context.Context, s *store.Store, runID string) ([]Episode, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT t.id, t.state, coalesce(sp.spec->'problem'->>'id', ''), coalesce(sp.spec->>'kind', 'sampled'),
		       coalesce((sp.spec->>'sample')::int, 0), r.output,
		       (SELECT timings FROM attempts a WHERE a.task_id=t.id AND a.attempt=r.attempt),
		       (SELECT failure FROM attempts a WHERE a.task_id=t.id AND a.failure IS NOT NULL ORDER BY attempt DESC LIMIT 1)
		FROM tasks t LEFT JOIN results r ON r.task_id=t.id
		LEFT JOIN task_specs ts ON ts.hash=t.spec_ref
		CROSS JOIN LATERAL (SELECT coalesce(t.spec, ts.body) AS spec) sp
		WHERE t.run_id=$1 ORDER BY t.idx`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Episode
	for rows.Next() {
		var e Episode
		var output, timings []byte
		var reason *string
		if err := rows.Scan(&e.TaskID, &e.State, &e.ProblemID, &e.Kind, &e.Sample, &output, &timings, &reason); err != nil {
			return nil, err
		}
		if (e.State == store.Succeeded || e.State == store.Failed) && len(output) > 0 {
			var o EpisodeOutput
			if err := json.Unmarshal(output, &o); err == nil {
				e.Output = &o
			}
		}
		if len(timings) > 0 {
			_ = json.Unmarshal(timings, &e.Timings)
		}
		if reason != nil {
			e.Error = *reason
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RunSpec reads the spec an eval run was submitted with.
func RunSpec(ctx context.Context, s *store.Store, runID string) (*Spec, error) {
	var b []byte
	if err := s.Pool.QueryRow(ctx, `SELECT spec FROM runs WHERE id=$1`, runID).Scan(&b); err != nil {
		return nil, err
	}
	var sp Spec
	if err := json.Unmarshal(b, &sp); err != nil {
		return nil, err
	}
	return &sp, nil
}

// Print writes a short human-readable summary.
func (r Report) Print(w io.Writer) {
	pf := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	f := func(x F) string {
		if math.IsNaN(float64(x)) {
			return "n/a"
		}
		return fmt.Sprintf("%.4f", float64(x))
	}
	c := func(x JCI) string { return fmt.Sprintf("%s [%s, %s]", f(x.Point), f(x.Lo), f(x.Hi)) }
	pf("run %s (%s, %s)\n", r.RunID, r.Model, r.Split)
	pf("tasks %d: scored %d, ERRORED %d (excluded), TIMED_OUT %d (counted as failures), cancelled %d, unfinished %d\n",
		r.Tasks, r.Scored, r.Errored, r.TimedOut, r.Cancelled, r.Unfinished)
	pf("problems %d, samples per problem %v\n", r.Problems, r.SamplesPer)
	pf("pass@1 (sampled)  %s   95%% bootstrap CI, %d resamples, seed %d\n", c(r.Pass1), r.NBoot, r.BootSeed)
	if r.Pass1Greedy != nil {
		pf("pass@1 (greedy)   %s\n", c(*r.Pass1Greedy))
	}
	ks := make([]string, 0, len(r.PassAtK))
	for k := range r.PassAtK {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return len(ks[i]) < len(ks[j]) || (len(ks[i]) == len(ks[j]) && ks[i] < ks[j]) })
	var parts []string
	for _, k := range ks {
		parts = append(parts, fmt.Sprintf("@%s=%s", k, f(r.PassAtK[k])))
	}
	pf("pass@k (unbiased) %s\n", strings.Join(parts, " "))
	pf("valid protocol    %s; pass given valid %s\n", c(r.ValidRate), c(r.PassGivValid))
	pf("mean reward %s, turns %s, tool calls %s, finish %v\n", f(r.MeanReward), f(r.MeanTurns), f(r.MeanToolCalls), r.FinishReasons)
	pf("tokens: %d prompt + %d completion; model %ss; sandbox exec %ss, held %ss\n",
		r.PromptTokens, r.CompletionTokens, f(r.ModelS), f(r.SandboxExecS), f(r.SandboxHoldS))
}
