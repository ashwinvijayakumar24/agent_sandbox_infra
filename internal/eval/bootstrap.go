package eval

import (
	"math"
	"sort"
)

// The cluster bootstrap of pts.eval.bootstrap, ported exactly: the same
// resampling unit (one cluster per problem), the same resample weights for a
// given seed (NumPy's PCG64 stream, see nprand.go), metrics recomputed from
// the resampled clusters' summed statistics, undefined resamples dropped,
// and NumPy's default ("linear") percentile.

// ResampleWeights is resample_weights: w[b][c] is how many times cluster c
// appears in resample b.
func ResampleWeights(nClusters, nBoot int, seed uint64) [][]float64 {
	g := newPCG64(seed)
	w := make([][]float64, nBoot)
	for b := range w {
		w[b] = make([]float64, nClusters)
		for c := 0; c < nClusters; c++ {
			w[b][g.intn(uint64(nClusters))]++
		}
	}
	return w
}

// MetricFn computes metrics from the summed statistics of some clusters.
// A metric that is undefined (zero denominator) is NaN.
type MetricFn func(sums []float64) map[string]float64

// CI is a point estimate with a percentile interval.
type CI struct {
	Point float64 `json:"point"`
	Lo    float64 `json:"lo"`
	Hi    float64 `json:"hi"`
}

// BootstrapCI is bootstrap_ci: percentile CIs for every metric of fn,
// resampling the rows (clusters) of matrix.
func BootstrapCI(matrix [][]float64, fn MetricFn, nBoot int, seed uint64, alpha float64) map[string]CI {
	k := 0
	if len(matrix) > 0 {
		k = len(matrix[0])
	}
	total := make([]float64, k)
	for _, row := range matrix {
		for j, x := range row {
			total[j] += x
		}
	}
	point := fn(total)
	boots := map[string][]float64{}
	if len(matrix) > 0 {
		for _, w := range ResampleWeights(len(matrix), nBoot, seed) {
			s := make([]float64, k)
			for c, wc := range w {
				if wc == 0 {
					continue
				}
				for j, x := range matrix[c] {
					s[j] += float64(wc * x) // conversion: no fused multiply-add
				}
			}
			for name, v := range fn(s) {
				boots[name] = append(boots[name], v)
			}
		}
	}
	q := []float64{100 * alpha / 2, 100 * (1 - alpha/2)}
	out := map[string]CI{}
	for name, pt := range point {
		var vals []float64
		for _, v := range boots[name] {
			if !math.IsNaN(v) {
				vals = append(vals, v)
			}
		}
		ci := CI{Point: pt, Lo: math.NaN(), Hi: math.NaN()}
		if len(vals) > 0 && !math.IsNaN(pt) {
			ci.Lo, ci.Hi = Percentile(vals, q[0]), Percentile(vals, q[1])
		}
		out[name] = ci
	}
	return out
}

// Percentile is np.percentile(xs, q) with the default "linear" method,
// including NumPy's two-sided interpolation formula (_lerp), so results
// match to the last bit.
func Percentile(xs []float64, q float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	n := len(s)
	quant := q / 100
	virtual := float64(float64(n-1) * quant)
	prevF := math.Floor(virtual)
	prev := int(prevF)
	next := prev + 1
	if prev < 0 {
		prev = 0
	}
	if prev > n-1 {
		prev = n - 1
	}
	if next > n-1 {
		next = n - 1
	}
	gamma := virtual - prevF
	a, b := s[prev], s[next]
	diff := b - a
	if gamma >= 0.5 {
		return b - float64(diff*(1-gamma))
	}
	return a + float64(diff*gamma)
}

// PairedDiffCI is paired_diff_ci: a CI on metric(A) - metric(B) with both
// systems scored on the same clusters (rows in the same order), using the
// same resamples for both so shared item difficulty cancels.
func PairedDiffCI(a, b [][]float64, fn MetricFn, nBoot int, seed uint64, alpha float64) map[string]CI {
	sum := func(m [][]float64, w []float64) []float64 {
		k := len(ItemColumns)
		if len(m) > 0 {
			k = len(m[0])
		}
		s := make([]float64, k)
		for c, row := range m {
			wc := 1.0
			if w != nil {
				wc = w[c]
			}
			if wc == 0 {
				continue
			}
			for j, x := range row {
				s[j] += float64(wc * x)
			}
		}
		return s
	}
	pa, pb := fn(sum(a, nil)), fn(sum(b, nil))
	diffs := map[string][]float64{}
	if len(a) > 0 {
		for _, w := range ResampleWeights(len(a), nBoot, seed) {
			ma, mb := fn(sum(a, w)), fn(sum(b, w))
			for name := range pa {
				if d := ma[name] - mb[name]; !math.IsNaN(d) {
					diffs[name] = append(diffs[name], d)
				}
			}
		}
	}
	out := map[string]CI{}
	for name := range pa {
		ci := CI{Point: pa[name] - pb[name], Lo: math.NaN(), Hi: math.NaN()}
		if d := diffs[name]; len(d) > 0 {
			ci.Lo, ci.Hi = Percentile(d, 100*alpha/2), Percentile(d, 100*(1-alpha/2))
		}
		out[name] = ci
	}
	return out
}
