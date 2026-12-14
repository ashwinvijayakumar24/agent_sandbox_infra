package codeenv

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// EpisodeReward is episode_reward.
func EpisodeReward(hiddenPassed bool, nInvalid int, formatPenalty float64) float64 {
	r := 0.0
	if hiddenPassed {
		r = 1.0
	}
	if nInvalid > 0 {
		r -= formatPenalty
	}
	return r
}

// Options configures an Episode. Zero values take the RL repo's defaults
// except MaxToolCalls, whose zero is meaningful (the single-turn baseline):
// set it explicitly.
type Options struct {
	MaxToolCalls  int
	MaxTurns      int     // 0 means MaxToolCalls + 2
	PerTestS      float64 // 0 means DefaultPerTestS
	FormatPenalty *float64
}

// Episode is CodeEpisode: call Step with each model reply, then Finish.
type Episode struct {
	Problem       Problem
	Grader        Grader
	MaxToolCalls  int
	MaxTurns      int
	PerTestS      float64
	FormatPenalty float64

	Messages  []Message
	Code      *string
	ToolCalls int
	NInvalid  int
	Turns     int
	Submitted bool
	Done      bool
	ToolWaitS float64
	// Grades holds every public-test run during the episode, in order.
	Grades []GradeResult
}

// NewEpisode starts an episode with the prompt already in Messages.
func NewEpisode(p Problem, g Grader, o Options) *Episode {
	e := &Episode{Problem: p, Grader: g, MaxToolCalls: o.MaxToolCalls, MaxTurns: o.MaxTurns, PerTestS: o.PerTestS,
		FormatPenalty: FormatPenalty}
	if e.MaxTurns <= 0 {
		e.MaxTurns = o.MaxToolCalls + 2
	}
	if e.PerTestS <= 0 {
		e.PerTestS = DefaultPerTestS
	}
	if o.FormatPenalty != nil {
		e.FormatPenalty = *o.FormatPenalty
	}
	e.Messages = MakePrompt(p, o.MaxToolCalls)
	return e
}

// ErrEpisodeOver is returned by Step after the episode ended.
var ErrEpisodeOver = errors.New("episode is over")

// Step is CodeEpisode.step. It returns the environment's reply (nil when
// the episode is over) and whether the episode is done. An error is a
// sandbox failure, not a model mistake.
func (e *Episode) Step(ctx context.Context, modelText string) (*string, bool, error) {
	if e.Done {
		return nil, true, ErrEpisodeOver
	}
	e.Messages = append(e.Messages, Message{Role: "assistant", Content: modelText})
	e.Turns++
	a := ParseAction(modelText, e.Problem.EntryPoint)
	if a.Code != nil {
		e.Code = a.Code
	}
	var obs string
	switch {
	case a.Kind == ActInvalid:
		e.NInvalid++
		obs = "Invalid action: " + a.Error + "."
	case e.Code == nil:
		e.NInvalid++
		obs = "Invalid action: no ```python code block found."
	case a.Kind == ActSubmit:
		e.Submitted = true
		e.Done = true
		return nil, true, nil
	case e.ToolCalls >= e.MaxToolCalls:
		e.NInvalid++
		obs = "No test runs left. Reply with your final code and " + SubmitTag + "."
	default:
		e.ToolCalls++
		t0 := time.Now()
		// feedback the model reads: report every ordinary failure, but stop
		// after a timeout (the rest would very likely time out too)
		g, err := e.Grader.Grade(ctx, *e.Code, e.Problem.PublicTests, e.PerTestS, nil, StopTimeout)
		e.ToolWaitS += time.Since(t0).Seconds()
		if err != nil {
			return nil, false, fmt.Errorf("public tests: %w", err)
		}
		e.Grades = append(e.Grades, g)
		obs, err = FormatFeedback(e.Problem.PublicTests, g, 2000)
		if err != nil {
			return nil, false, err
		}
	}
	if e.Turns >= e.MaxTurns {
		e.Done = true
		return nil, true, nil
	}
	e.Messages = append(e.Messages, Message{Role: "user", Content: obs})
	return &obs, false, nil
}

// Result mirrors EpisodeResult (without the transcript, which the caller
// already holds in Messages).
type Result struct {
	Reward       float64      `json:"reward"`
	Submitted    bool         `json:"submitted"`
	HiddenPassed bool         `json:"hidden_passed"`
	HiddenFrac   float64      `json:"hidden_frac"`
	PublicPassed bool         `json:"public_passed"`
	NInvalid     int          `json:"n_invalid"`
	ToolCalls    int          `json:"tool_calls"`
	Turns        int          `json:"turns"`
	FinalCode    *string      `json:"final_code"`
	ToolWaitS    float64      `json:"tool_wait_s"`
	Hidden       *GradeResult `json:"-"`
	Public       *GradeResult `json:"-"`
	// HiddenS is the wall time of the final grading (both grade calls,
	// run at the same time), including the optional sandbox reset.
	HiddenS float64 `json:"hidden_s"`
}

// Finish is CodeEpisode.finish: if code was submitted, grade it on the
// hidden and the public tests at once, both with stop_on="fail". before,
// if not nil, runs first (the hidden_tests verifier resets the sandbox
// there, so the final grading sees a clean one).
func (e *Episode) Finish(ctx context.Context, before func(context.Context) error) (Result, error) {
	r := Result{Submitted: e.Submitted, NInvalid: e.NInvalid, ToolCalls: e.ToolCalls, Turns: e.Turns,
		FinalCode: e.Code, ToolWaitS: e.ToolWaitS}
	if e.Submitted && e.Code != nil {
		t0 := time.Now()
		if before != nil {
			if err := before(ctx); err != nil {
				return r, fmt.Errorf("before hidden grading: %w", err)
			}
		}
		var hid, pub GradeResult
		var herr, perr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			hid, herr = e.Grader.Grade(ctx, *e.Code, e.Problem.HiddenTests, e.PerTestS, nil, StopFail)
		}()
		go func() {
			defer wg.Done()
			pub, perr = e.Grader.Grade(ctx, *e.Code, e.Problem.PublicTests, e.PerTestS, nil, StopFail)
		}()
		wg.Wait()
		r.HiddenS = time.Since(t0).Seconds()
		if herr != nil {
			return r, fmt.Errorf("hidden tests: %w", herr)
		}
		if perr != nil {
			return r, fmt.Errorf("public tests: %w", perr)
		}
		r.Hidden, r.Public = &hid, &pub
		r.HiddenPassed = hid.Passed
		r.HiddenFrac = hid.FracPassed()
		r.PublicPassed = pub.Passed
	}
	r.Reward = EpisodeReward(r.HiddenPassed, e.NInvalid, e.FormatPenalty)
	return r, nil
}

// ValidProtocol is valid_protocol: the episode submitted code and never
// made a malformed action.
func ValidProtocol(submitted bool, nInvalid int) bool { return submitted && nInvalid == 0 }
