package eval

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
)

// ReadRLItems reads the RL repo's per_item_<split>.jsonl (written by
// pts.train.code_task.write_code_eval).
func ReadRLItems(path string) ([]Item, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Item
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var it Item
		if err := json.Unmarshal(sc.Bytes(), &it); err != nil {
			return nil, err
		}
		if it.GreedyPass+it.GreedyValid > 0 || it.NSampled > 0 {
			it.NGreedy = 1 // the RL repo always runs one greedy episode
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, sc.Err()
}

// Comparison is the eval-match check: asi's numbers next to the RL repo's,
// each with its own bootstrap CI, and a paired CI on the difference over
// the problems both scored.
type Comparison struct {
	RLPass1        JCI    `json:"rl_pass1_sampled"`
	ASIPass1       JCI    `json:"asi_pass1_sampled"`
	RLGreedy       JCI    `json:"rl_pass1_greedy"`
	ASIGreedy      *JCI   `json:"asi_pass1_greedy,omitempty"`
	Diff           JCI    `json:"diff_pass1_sampled"` // asi - RL, paired
	DiffGreedy     *JCI   `json:"diff_pass1_greedy,omitempty"`
	DiffValidRate  JCI    `json:"diff_valid_rate"`
	SharedProblems int    `json:"shared_problems"`
	OnlyRL         int    `json:"only_rl"`
	OnlyASI        int    `json:"only_asi"`
	ASIInRLCI      bool   `json:"asi_pass1_inside_rl_ci"`
	DiffCIHasZero  bool   `json:"diff_ci_contains_zero"`
	Verdict        string `json:"verdict"`
}

// Compare builds the comparison. Both sides use the same bootstrap seed and
// resample count, so on identical problem sets they see identical resamples.
func Compare(rl, asi []Item, nBoot int, seed uint64) Comparison {
	var c Comparison
	rlCI := BootstrapCI(ItemMatrix(rl), ItemMetrics, nBoot, seed, 0.05)
	asiCI := BootstrapCI(ItemMatrix(asi), ItemMetrics, nBoot, seed, 0.05)
	c.RLPass1, c.ASIPass1, c.RLGreedy = jci(rlCI["pass1_sampled"]), jci(asiCI["pass1_sampled"]), jci(rlCI["pass1_greedy"])
	hasGreedy := false
	for _, it := range asi {
		hasGreedy = hasGreedy || it.NGreedy > 0
	}
	if hasGreedy {
		g := jci(asiCI["pass1_greedy"])
		c.ASIGreedy = &g
	}
	byID := map[string]Item{}
	for _, it := range rl {
		byID[it.ID] = it
	}
	var a, b []Item
	seen := map[string]bool{}
	for _, it := range asi {
		seen[it.ID] = true
		if r, ok := byID[it.ID]; ok {
			a, b = append(a, it), append(b, r)
		} else {
			c.OnlyASI++
		}
	}
	for _, it := range rl {
		if !seen[it.ID] {
			c.OnlyRL++
		}
	}
	c.SharedProblems = len(a)
	d := PairedDiffCI(ItemMatrix(a), ItemMatrix(b), ItemMetrics, nBoot, seed, 0.05)
	c.Diff, c.DiffValidRate = jci(d["pass1_sampled"]), jci(d["valid_rate"])
	if hasGreedy {
		g := jci(d["pass1_greedy"])
		c.DiffGreedy = &g
	}
	c.ASIInRLCI = c.ASIPass1.Point >= c.RLPass1.Lo && c.ASIPass1.Point <= c.RLPass1.Hi
	c.DiffCIHasZero = c.Diff.Lo <= 0 && c.Diff.Hi >= 0
	switch {
	case c.ASIInRLCI && c.DiffCIHasZero:
		c.Verdict = "match: asi's pass@1 is inside the RL repo's CI and the paired difference CI contains 0"
	case c.ASIInRLCI:
		c.Verdict = "borderline: inside the RL repo's CI, but the paired difference CI excludes 0"
	default:
		c.Verdict = "MISMATCH: asi's pass@1 is outside the RL repo's CI; something in asi changes the task"
	}
	return c
}

// Print writes the comparison for people.
func (c Comparison) Print(w io.Writer) {
	pf := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	ci := func(x JCI) string {
		return fmt.Sprintf("%.4f [%.4f, %.4f]", float64(x.Point), float64(x.Lo), float64(x.Hi))
	}
	pf("pass@1 sampled  RL %s   asi %s\n", ci(c.RLPass1), ci(c.ASIPass1))
	if c.ASIGreedy != nil {
		pf("pass@1 greedy   RL %s   asi %s\n", ci(c.RLGreedy), ci(*c.ASIGreedy))
	}
	pf("asi - RL (paired over %d shared problems): sampled %s", c.SharedProblems, ci(c.Diff))
	if c.DiffGreedy != nil {
		pf(", greedy %s", ci(*c.DiffGreedy))
	}
	pf(", valid rate %s\n", ci(c.DiffValidRate))
	if c.OnlyRL+c.OnlyASI > 0 {
		pf("problems only in RL: %d, only in asi: %d\n", c.OnlyRL, c.OnlyASI)
	}
	pf("%s\n", c.Verdict)
}
