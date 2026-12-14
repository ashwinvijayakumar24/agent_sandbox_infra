package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fastClient(url string, retries int) *Client {
	c := New(Config{BaseURL: url, Model: "m", APIKey: "k", VLLM: true, MaxRetries: retries,
		BaseBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond}, nil, nil)
	return c
}

func TestChatRequestAndAnswer(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "bad path or auth", http.StatusNotFound)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"code <run_tests/>"},"finish_reason":"stop","stop_reason":"<run_tests/>"}],
			"usage":{"prompt_tokens":11,"completion_tokens":7}}`))
	}))
	defer srv.Close()
	seed := int64(42)
	res, err := fastClient(srv.URL+"/v1/", 0).Chat(context.Background(), Request{
		Messages: []Message{{"user", "hi"}}, Temperature: 0, TopP: 1, MaxTokens: 768,
		Stop: []string{"<run_tests/>", "<submit/>"}, Seed: &seed})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "code <run_tests/>" || res.PromptTokens != 11 || res.CompletionTokens != 7 || res.TagReappended {
		t.Fatalf("answer %+v", res)
	}
	if got["include_stop_str_in_output"] != true || got["temperature"] != 0.0 || got["seed"] != 42.0 ||
		got["max_tokens"] != 768.0 || got["model"] != "m" || len(got["stop"].([]any)) != 2 {
		t.Fatalf("payload %v", got)
	}
}

func TestTagReappendedWhenServerDropsIt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"code "},"finish_reason":"stop","stop_reason":"<submit/>"}]}`))
	}))
	defer srv.Close()
	res, err := fastClient(srv.URL, 0).Chat(context.Background(), Request{Stop: []string{"<run_tests/>", "<submit/>"}})
	if err != nil || res.Text != "code <submit/>" || !res.TagReappended {
		t.Fatalf("%v %+v", err, res)
	}
	// EOS (stop_reason null or a token id) must not get a tag
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"done"},"finish_reason":"stop","stop_reason":128009}]}`))
	}))
	defer srv2.Close()
	res, err = fastClient(srv2.URL, 0).Chat(context.Background(), Request{Stop: []string{"<submit/>"}})
	if err != nil || res.Text != "done" {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestRetriesThenSucceeds(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "0")
			http.Error(w, "slow down", http.StatusTooManyRequests)
		case 2:
			http.Error(w, "boom", http.StatusServiceUnavailable)
		case 3:
			// a dropped connection
			hj, _ := w.(http.Hijacker)
			c, _, _ := hj.Hijack()
			_ = c.Close()
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"length"}]}`))
		}
	}))
	defer srv.Close()
	res, err := fastClient(srv.URL, 5).Chat(context.Background(), Request{})
	if err != nil || res.Text != "ok" || res.Attempts != 4 || res.FinishReason != "length" {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestGivesUpAndDoesNotRetry400(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if strings.Contains(r.URL.Path, "bad") {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	_, err := fastClient(srv.URL, 2).Chat(context.Background(), Request{})
	var he *HTTPError
	if err == nil || !errors.As(err, &he) || he.Status != 502 || n.Load() != 3 {
		t.Fatalf("want 3 attempts ending in 502, got %v after %d", err, n.Load())
	}
	n.Store(0)
	_, err = fastClient(srv.URL+"/bad", 5).Chat(context.Background(), Request{})
	if err == nil || n.Load() != 1 {
		t.Fatalf("400 must not be retried: %v after %d", err, n.Load())
	}
}

func TestTokenize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		if r.URL.Path != "/tokenize" || p["add_generation_prompt"] != true {
			http.Error(w, "no", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"count": 321, "tokens": [1]}`))
	}))
	defer srv.Close()
	n, err := fastClient(srv.URL+"/v1", 0).Tokenize(context.Background(), srv.URL+"/tokenize", []Message{{"user", "x"}})
	if err != nil || n != 321 {
		t.Fatal(n, err)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewLimiter(2, 100)
	l.now = func() time.Time { return now }
	l.last = now
	ctx := context.Background()
	// two requests fit the request burst, then the bucket is empty
	for i := 0; i < 2; i++ {
		if err := l.Wait(ctx, 10); err != nil {
			t.Fatal(err)
		}
	}
	if l.reqAvail != 0 || l.tokAvail != 80 {
		t.Fatalf("after two: %v %v", l.reqAvail, l.tokAvail)
	}
	// settling real usage can drive the token bucket into debt
	l.Settle(150)
	if l.tokAvail != -70 {
		t.Fatalf("debt %v", l.tokAvail)
	}
	// a blocked Wait returns when the context ends
	cctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := l.Wait(cctx, 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline, got %v", err)
	}
	// refilling a second restores 2 requests (capped at the burst) and 100 tokens
	now = now.Add(time.Second)
	if err := l.Wait(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if l.reqAvail != 1 || l.tokAvail != 20 {
		t.Fatalf("after refill: %v %v", l.reqAvail, l.tokAvail)
	}
	var nilL *Limiter
	if err := nilL.Wait(ctx, 1e9); err != nil {
		t.Fatal(err)
	}
}

func TestLimiterPacesRealTime(t *testing.T) {
	l := NewLimiter(50, 0) // 50 req/s with a burst of 50
	start := time.Now()
	for i := 0; i < 60; i++ {
		if err := l.Wait(context.Background(), 1); err != nil {
			t.Fatal(err)
		}
	}
	// 50 from the burst, 10 more at 50/s: about 0.2 s
	if el := time.Since(start); el < 150*time.Millisecond {
		t.Fatalf("limiter did not pace: %v", el)
	}
}
