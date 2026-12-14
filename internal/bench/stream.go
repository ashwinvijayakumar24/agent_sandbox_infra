package bench

import (
	"context"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"

	runv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/run/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/run/v1/runv1connect"
)

// StreamStats is what a resuming StreamResults consumer saw.
type StreamStats struct {
	Received   int  `json:"received"`
	Duplicates int  `json:"duplicates"`
	Gaps       int  `json:"gaps"`
	Reconnects int  `json:"reconnects"`
	Complete   bool `json:"complete"`
}

// Follow consumes StreamResults for a run through the API at baseURL,
// reconnecting from the last sequence number after any error (for example
// an API restart), until it has n results or ctx ends. It checks that the
// sequence numbers arrive exactly once and in order.
func Follow(ctx context.Context, baseURL, runID string, n int) StreamStats {
	c := runv1connect.NewRunServiceClient(http.DefaultClient, baseURL)
	var st StreamStats
	var mu sync.Mutex
	seen := map[int64]bool{}
	var last int64
	for ctx.Err() == nil {
		s, err := c.StreamResults(ctx, connect.NewRequest(&runv1.StreamResultsRequest{RunId: runID, AfterSeq: last, Follow: true}))
		if err == nil {
			for s.Receive() {
				r := s.Msg().Result
				mu.Lock()
				if seen[r.Seq] {
					st.Duplicates++
				} else if r.Seq != last+1 {
					st.Gaps++
				}
				seen[r.Seq] = true
				if r.Seq > last {
					last = r.Seq
				}
				st.Received++
				mu.Unlock()
			}
			err = s.Err()
			_ = s.Close()
		}
		if err == nil && int(last) >= n {
			st.Complete = len(seen) == n
			return st
		}
		st.Reconnects++
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	return st
}
