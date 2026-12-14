package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestScrapePeaksKeepsTheHighestValue(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := []int{2, 4, 3}[n.Add(1)%3] // the value moves; the peak must stick at 4
		_, _ = fmt.Fprintf(w, "# HELP asi_tenant_active x\nasi_tenant_active{tenant=\"fair-capped\"} %d\nasi_tenant_active{tenant=\"fair-a\"} 30\nasi_tenant_cap{tenant=\"fair-capped\"} 4\n", v)
	}))
	defer srv.Close()
	peak := map[string]float64{}
	var mu sync.Mutex
	ctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
	defer cancel()
	scrapePeaks(ctx, []string{srv.URL, "http://127.0.0.1:1/metrics"}, peak, &mu)
	mu.Lock()
	defer mu.Unlock()
	if peak["fair-capped"] != 4 || peak["fair-a"] != 30 || len(peak) != 2 {
		t.Fatalf("peaks %v", peak)
	}
}
