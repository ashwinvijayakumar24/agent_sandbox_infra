package stats

import (
	"math"
	"testing"
)

func TestPercentile(t *testing.T) {
	xs := []float64{4, 1, 3, 2, 5}
	if Percentile(xs, 50) != 3 || Percentile(xs, 0) != 1 || Percentile(xs, 100) != 5 {
		t.Fatal("bad percentiles")
	}
	if math.Abs(Percentile([]float64{0, 10}, 99)-9.9) > 1e-9 {
		t.Fatal("interpolation")
	}
	if !math.IsNaN(Percentile(nil, 50)) {
		t.Fatal("empty")
	}
}

func TestJain(t *testing.T) {
	if JainIndex([]float64{1, 1, 1}) != 1 {
		t.Fatal("equal shares should be 1")
	}
	if math.Abs(JainIndex([]float64{1, 0, 0, 0})-0.25) > 1e-9 {
		t.Fatal("one tenant should be 1/n")
	}
}
