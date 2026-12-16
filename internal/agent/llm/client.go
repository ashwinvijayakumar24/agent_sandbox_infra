// Package llm is a small OpenAI-compatible chat-completions client for the
// model gateway (docs/PLAN.md section 2.1): plain net/http and JSON, a shared
// token-bucket rate limiter, and retries with backoff on 429, 5xx and
// connection errors. Errors left after the retries are infrastructure
// errors for the caller, never a task's failure.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Message is one chat turn.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Config says where the model is and how hard to retry.
type Config struct {
	BaseURL string // e.g. http://host:8000/v1
	Model   string
	APIKey  string // sent as a Bearer token when set; never logged
	// VLLM turns on vLLM's extensions: include_stop_str_in_output in the
	// request and stop_reason in the response.
	VLLM bool
	// MaxRetries is how many times a failed request is retried (so at most
	// MaxRetries+1 attempts).
	MaxRetries     int
	BaseBackoff    time.Duration // first retry delay before jitter
	MaxBackoff     time.Duration
	RequestTimeout time.Duration // per attempt; 0 means 10 minutes
}

// Client sends chat-completion requests.
type Client struct {
	Cfg     Config
	HTTP    *http.Client
	Limiter *Limiter
	sleep   func(context.Context, time.Duration) error
}

// New returns a client. limiter may be nil (no rate limit).
func New(cfg Config, hc *http.Client, limiter *Limiter) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = 500 * time.Millisecond
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 30 * time.Second
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 10 * time.Minute
	}
	return &Client{Cfg: cfg, HTTP: hc, Limiter: limiter, sleep: sleepCtx}
}

// Request is one chat turn to generate.
type Request struct {
	Messages    []Message
	Temperature float64
	TopP        float64
	MaxTokens   int
	Stop        []string
	Seed        *int64
}

// Response is the generated turn and what it cost.
type Response struct {
	Text             string  `json:"-"`
	FinishReason     string  `json:"finish_reason"`
	StopReason       any     `json:"stop_reason,omitempty"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	LatencyS         float64 `json:"latency_s"`   // from the first attempt to the final answer
	RateWaitS        float64 `json:"rate_wait_s"` // time spent waiting on the limiter
	Attempts         int     `json:"attempts"`
	// TagReappended is true when the server matched a stop string but
	// left it out of the text, and the client put it back.
	TagReappended bool `json:"tag_reappended,omitempty"`
}

// HTTPError is a non-2xx answer.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

// retryable reports whether an attempt's failure may succeed on retry.
func retryable(err error) bool {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status == 429 || he.Status == 408 || he.Status >= 500
	}
	return true // connection errors, timeouts, truncated bodies
}

type chatPayload struct {
	Model                  string    `json:"model"`
	Messages               []Message `json:"messages"`
	Temperature            float64   `json:"temperature"`
	TopP                   float64   `json:"top_p"`
	MaxTokens              int       `json:"max_tokens"`
	N                      int       `json:"n"`
	Stop                   []string  `json:"stop,omitempty"`
	Seed                   *int64    `json:"seed,omitempty"`
	IncludeStopStrInOutput *bool     `json:"include_stop_str_in_output,omitempty"`
}

type chatAnswer struct {
	Choices []struct {
		Message struct {
			Content *string `json:"content"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
		StopReason   any     `json:"stop_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Chat generates one turn.
func (c *Client) Chat(ctx context.Context, req Request) (Response, error) {
	p := chatPayload{Model: c.Cfg.Model, Messages: req.Messages, Temperature: req.Temperature, TopP: req.TopP,
		MaxTokens: req.MaxTokens, N: 1, Stop: req.Stop, Seed: req.Seed}
	if c.Cfg.VLLM && len(req.Stop) > 0 {
		t := true
		p.IncludeStopStrInOutput = &t
	}
	body, err := json.Marshal(p)
	if err != nil {
		return Response{}, err
	}
	chars := 0
	for _, m := range req.Messages {
		chars += len(m.Content)
	}
	estimate := float64(req.MaxTokens + chars/4)
	var ans chatAnswer
	resp := Response{}
	start := time.Now()
	attempts, wait, err := c.do(ctx, strings.TrimRight(c.Cfg.BaseURL, "/")+"/chat/completions", body, estimate, &ans)
	resp.Attempts, resp.RateWaitS = attempts, wait.Seconds()
	resp.LatencyS = time.Since(start).Seconds()
	if err != nil {
		return resp, err
	}
	c.Limiter.Settle(float64(ans.Usage.PromptTokens+ans.Usage.CompletionTokens) - estimate)
	if len(ans.Choices) == 0 {
		return resp, errors.New("model gateway: no choices in the answer")
	}
	ch := ans.Choices[0]
	if ch.Message.Content != nil {
		resp.Text = *ch.Message.Content
	}
	if ch.FinishReason != nil {
		resp.FinishReason = *ch.FinishReason
	}
	resp.StopReason = ch.StopReason
	resp.PromptTokens, resp.CompletionTokens = ans.Usage.PromptTokens, ans.Usage.CompletionTokens
	// vLLM reports which stop string ended generation in stop_reason. If a
	// server matched one but dropped it from the text, put it back: the
	// episode reads the action from the tag.
	if s, ok := ch.StopReason.(string); ok && resp.FinishReason == "stop" {
		for _, tag := range req.Stop {
			if s == tag && !strings.HasSuffix(resp.Text, tag) {
				resp.Text += tag
				resp.TagReappended = true
			}
		}
	}
	return resp, nil
}

// Tokenize returns how many tokens messages take with the chat template and
// a generation prompt, using vLLM's /tokenize endpoint at url.
func (c *Client) Tokenize(ctx context.Context, url string, messages []Message) (int, error) {
	body, err := json.Marshal(map[string]any{"model": c.Cfg.Model, "messages": messages, "add_generation_prompt": true})
	if err != nil {
		return 0, err
	}
	var ans struct {
		Count  *int  `json:"count"`
		Tokens []int `json:"tokens"`
	}
	if _, _, err := c.do(ctx, url, body, 0, &ans); err != nil {
		return 0, err
	}
	if ans.Count != nil {
		return *ans.Count, nil
	}
	if ans.Tokens != nil {
		return len(ans.Tokens), nil
	}
	return 0, errors.New("tokenize: no count in the answer")
}

// do POSTs body to url with rate limiting and retries, decoding the JSON
// answer into out.
func (c *Client) do(ctx context.Context, url string, body []byte, tokens float64, out any) (int, time.Duration, error) {
	var last error
	var waited time.Duration
	for attempt := 0; attempt <= c.Cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			if err := c.sleep(ctx, c.backoff(attempt, last)); err != nil {
				return attempt, waited, err
			}
		}
		w0 := time.Now()
		if err := c.Limiter.Wait(ctx, tokens); err != nil {
			return attempt, waited, err
		}
		waited += time.Since(w0)
		err := c.once(ctx, url, body, out)
		if err == nil {
			return attempt + 1, waited, nil
		}
		if ctx.Err() != nil {
			return attempt + 1, waited, ctx.Err()
		}
		last = err
		if !retryable(err) {
			return attempt + 1, waited, fmt.Errorf("model gateway (not retried): %w", err)
		}
	}
	return c.Cfg.MaxRetries + 1, waited, fmt.Errorf("model gateway: giving up after %d attempts: %w", c.Cfg.MaxRetries+1, last)
}

// retryAfter carries a server's Retry-After hint.
type retryAfter struct {
	error
	d time.Duration
}

func (r retryAfter) Unwrap() error { return r.error }

func (c *Client) once(ctx context.Context, url string, body []byte, out any) error {
	actx, cancel := context.WithTimeout(ctx, c.Cfg.RequestTimeout)
	defer cancel()
	hr, err := http.NewRequestWithContext(actx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "application/json")
	if c.Cfg.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+c.Cfg.APIKey)
	}
	res, err := c.HTTP.Do(hr)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		msg := string(b)
		if len(msg) > 500 {
			msg = msg[:500]
		}
		var e error = &HTTPError{Status: res.StatusCode, Body: msg}
		if s := res.Header.Get("Retry-After"); s != "" {
			if secs, perr := strconv.ParseFloat(s, 64); perr == nil && secs >= 0 {
				e = retryAfter{e, time.Duration(secs * float64(time.Second))}
			}
		}
		return e
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("decoding the answer: %w", err)
	}
	return nil
}

// backoff is exponential with full jitter, or the server's Retry-After.
func (c *Client) backoff(attempt int, last error) time.Duration {
	var ra retryAfter
	if errors.As(last, &ra) && ra.d > 0 {
		return min(ra.d, c.Cfg.MaxBackoff)
	}
	d := float64(c.Cfg.BaseBackoff) * math.Pow(2, float64(attempt-1))
	d = math.Min(d, float64(c.Cfg.MaxBackoff))
	return time.Duration(d/2 + rand.Float64()*d/2)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
