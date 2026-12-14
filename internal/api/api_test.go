package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"

	runv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/run/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/run/v1/runv1connect"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

func setup(t *testing.T) (*store.Store, runv1connect.RunServiceClient) {
	dsn := os.Getenv("ASI_TEST_DSN")
	if dsn == "" {
		t.Skip("ASI_TEST_DSN not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("api_%d", time.Now().UnixNano())
	boot, err := store.Open(ctx, dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = boot.Pool.Exec(ctx, "CREATE SCHEMA "+schema)
	boot.Close()
	s, err := store.Open(ctx, dsn+"&search_path="+schema, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	path, h := runv1connect.NewRunServiceHandler(&Server{S: s, Poll: 20 * time.Millisecond, MaxTasks: 10})
	mux.Handle(path, h)
	hs := httptest.NewServer(mux)
	t.Cleanup(func() {
		hs.Close()
		_, _ = s.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		s.Close()
	})
	return s, runv1connect.NewRunServiceClient(hs.Client(), hs.URL)
}

func TestSubmitStreamCancel(t *testing.T) {
	_, c := setup(t)
	ctx := context.Background()
	tasks := [][]byte{[]byte(`{"agent":"replay"}`), []byte(`{"agent":"replay"}`), []byte(`{"agent":"replay"}`)}
	sub := &runv1.SubmitRunRequest{ClientRequestId: "req-1", Tenant: "t", Kind: "eval", TasksJson: tasks}
	r1, err := c.SubmitRun(ctx, connect.NewRequest(sub))
	if err != nil || !r1.Msg.Created {
		t.Fatalf("submit: %v %v", r1, err)
	}
	r2, err := c.SubmitRun(ctx, connect.NewRequest(sub))
	if err != nil || r2.Msg.Created || r2.Msg.RunId != r1.Msg.RunId {
		t.Fatalf("retried submit must return the same run: %v %v", r2, err)
	}
	id := r1.Msg.RunId

	// Follow the stream while the run is cancelled; all 3 results must
	// arrive and the stream must end by itself.
	got := make(chan []int64, 1)
	go func() {
		st, err := c.StreamResults(ctx, connect.NewRequest(&runv1.StreamResultsRequest{RunId: id, Follow: true}))
		if err != nil {
			got <- nil
			return
		}
		var seqs []int64
		for st.Receive() {
			seqs = append(seqs, st.Msg().Result.Seq)
		}
		got <- seqs
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := c.CancelRun(ctx, connect.NewRequest(&runv1.CancelRunRequest{RunId: id})); err != nil {
		t.Fatal(err)
	}
	select {
	case seqs := <-got:
		if len(seqs) != 3 || seqs[0] != 1 || seqs[2] != 3 {
			t.Fatalf("streamed seqs %v, want [1 2 3]", seqs)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("followed stream did not end after the run finished")
	}

	// Resuming from a cursor returns only what comes after it.
	st, err := c.StreamResults(ctx, connect.NewRequest(&runv1.StreamResultsRequest{RunId: id, AfterSeq: 2}))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for st.Receive() {
		n++
		if st.Msg().Result.State != store.Cancelled {
			t.Fatalf("state %s", st.Msg().Result.State)
		}
	}
	if n != 1 {
		t.Fatalf("resume after seq 2 gave %d results, want 1", n)
	}

	g, err := c.GetRun(ctx, connect.NewRequest(&runv1.GetRunRequest{RunId: id}))
	if err != nil || g.Msg.ByState[store.Cancelled] != 3 || g.Msg.Results != 3 {
		t.Fatalf("get run: %v %v", g, err)
	}
}

func TestErrors(t *testing.T) {
	_, c := setup(t)
	ctx := context.Background()
	_, err := c.GetRun(ctx, connect.NewRequest(&runv1.GetRunRequest{RunId: "nope"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run: %v", err)
	}
	_, err = c.SubmitRun(ctx, connect.NewRequest(&runv1.SubmitRunRequest{Tenant: "t"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("empty run: %v", err)
	}
	many := make([][]byte, 11)
	for i := range many {
		many[i] = []byte(`{}`)
	}
	_, err = c.SubmitRun(ctx, connect.NewRequest(&runv1.SubmitRunRequest{Tenant: "t", TasksJson: many}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("oversized run: %v", err)
	}
}
