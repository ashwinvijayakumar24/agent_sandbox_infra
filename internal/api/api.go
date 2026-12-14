// Package api implements RunService, the client-facing front door of the
// control plane. It is a thin layer over the store: all state lives in
// Postgres, so any number of API replicas can run.
package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	runv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/run/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/run/v1/runv1connect"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// Server implements runv1connect.RunServiceHandler.
type Server struct {
	S *store.Store
	// Poll is how often StreamResults checks for new results while
	// following a run.
	Poll time.Duration
	// MaxTasks bounds one submission.
	MaxTasks int
}

var _ runv1connect.RunServiceHandler = (*Server)(nil)

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewError(connect.CodeNotFound, errors.New("run not found"))
	}
	return err
}

// SubmitRun implements RunService.
func (s *Server) SubmitRun(ctx context.Context, req *connect.Request[runv1.SubmitRunRequest]) (*connect.Response[runv1.SubmitRunResponse], error) {
	m := req.Msg
	if len(m.TasksJson) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a run needs at least one task"))
	}
	if s.MaxTasks > 0 && len(m.TasksJson) > s.MaxTasks {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%d tasks exceeds the limit of %d", len(m.TasksJson), s.MaxTasks))
	}
	if m.Tenant == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("tenant is required"))
	}
	pool := m.Pool
	if pool == "" {
		pool = "default"
	}
	hb, to := m.HeartbeatS, m.TaskTimeoutS
	if hb <= 0 {
		hb = 10
	}
	if to <= 0 {
		to = 600
	}
	retries := int(m.InfraRetries)
	if retries <= 0 {
		retries = 3
	}
	id := fmt.Sprintf("run-%d", time.Now().UnixNano())
	runID, created, err := s.S.CreateRun(ctx, store.RunSpec{ID: id, ClientRequestID: m.ClientRequestId, Tenant: m.Tenant,
		Kind: m.Kind, Priority: int(m.Priority), Pool: pool, Spec: m.SpecJson, MaxConcurrent: int(m.MaxConcurrent),
		InfraRetries: retries, HeartbeatS: hb, TaskTimeoutS: to, ReuseMax: int(m.ReuseMax), Tasks: m.TasksJson})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&runv1.SubmitRunResponse{RunId: runID, Created: created}), nil
}

// GetRun implements RunService.
func (s *Server) GetRun(ctx context.Context, req *connect.Request[runv1.GetRunRequest]) (*connect.Response[runv1.GetRunResponse], error) {
	st, err := s.S.GetRun(ctx, req.Msg.RunId)
	if err != nil {
		return nil, notFound(err)
	}
	out := &runv1.GetRunResponse{RunId: st.ID, Tenant: st.Tenant, Kind: st.Kind, Status: st.Status,
		NTasks: int32(st.NTasks), Results: st.Results, ByState: map[string]int32{}}
	for k, v := range st.ByState {
		out.ByState[k] = int32(v)
	}
	return connect.NewResponse(out), nil
}

// StreamResults implements RunService.
func (s *Server) StreamResults(ctx context.Context, req *connect.Request[runv1.StreamResultsRequest], stream *connect.ServerStream[runv1.StreamResultsResponse]) error {
	poll := s.Poll
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}
	runID, after := req.Msg.RunId, req.Msg.AfterSeq
	if _, err := s.S.GetRun(ctx, runID); err != nil {
		return notFound(err)
	}
	for {
		rs, err := s.S.ResultsAfter(ctx, runID, after, 500)
		if err != nil {
			return err
		}
		for _, r := range rs {
			tr := &runv1.TaskResult{Seq: r.Seq, TaskId: r.TaskID, Attempt: int32(r.Attempt), State: r.State, Score: r.Score, OutputJson: r.Output}
			if err := stream.Send(&runv1.StreamResultsResponse{Result: tr}); err != nil {
				return err
			}
			after = r.Seq
		}
		if len(rs) == 500 {
			continue // more are waiting
		}
		if !req.Msg.Follow {
			return nil
		}
		st, err := s.S.GetRun(ctx, runID)
		if err != nil {
			return err
		}
		// A run is finished when every task has its one result. Check the
		// cursor against the count so the final results are always sent.
		if after >= int64(st.NTasks) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// CancelRun implements RunService.
func (s *Server) CancelRun(ctx context.Context, req *connect.Request[runv1.CancelRunRequest]) (*connect.Response[runv1.CancelRunResponse], error) {
	if _, err := s.S.GetRun(ctx, req.Msg.RunId); err != nil {
		return nil, notFound(err)
	}
	if err := s.S.CancelRun(ctx, req.Msg.RunId); err != nil {
		return nil, err
	}
	return connect.NewResponse(&runv1.CancelRunResponse{}), nil
}
