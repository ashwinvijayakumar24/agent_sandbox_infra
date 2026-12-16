package kube

import (
	"context"
	"errors"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// bind plays the upstream controller: it marks claim id ready with an IP.
func bind(ctx context.Context, c client.Client, b *AgentSandbox, id string) {
	for ctx.Err() == nil {
		u := b.claim(id)
		if c.Get(ctx, client.ObjectKeyFromObject(u), u) == nil {
			u.Object["status"] = map[string]any{
				"sandbox":    map[string]any{"name": "s", "podIPs": []any{"10.0.0.9"}},
				"conditions": []any{map[string]any{"type": "Ready", "status": "True"}},
			}
			if c.Update(ctx, u) == nil {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func newAgentSandbox() *AgentSandbox {
	return &AgentSandbox{Client: fake.NewClientBuilder().Build(), Namespace: "asi", WarmPool: "p", Agent: "ag",
		Poll: 5 * time.Millisecond, Healthy: func(context.Context, string) error { return nil }}
}

func TestAgentSandboxClaimLifecycle(t *testing.T) {
	b := newAgentSandbox()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go bind(ctx, b.Client, b, "sb-1")
	ep, err := b.Create(ctx, "sb-1")
	if err != nil || ep != "tcp://10.0.0.9:7000" {
		t.Fatalf("create: %q %v", ep, err)
	}
	if ids, err := b.List(ctx); err != nil || len(ids) != 1 || ids[0] != "sb-1" {
		t.Fatalf("list: %v %v", ids, err)
	}
	for range 2 { // destroying a missing sandbox is not an error
		if err := b.Destroy(ctx, "sb-1"); err != nil {
			t.Fatal(err)
		}
	}
	if ids, _ := b.List(ctx); len(ids) != 0 {
		t.Fatalf("after destroy: %v", ids)
	}
}

func TestAgentSandboxUnboundClaimIsCleanedUp(t *testing.T) {
	b := newAgentSandbox()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := b.Create(ctx, "sb-1"); err == nil || !errors.Is(err, ErrNoWarmPod) && ctx.Err() == nil {
		t.Fatalf("want a timeout, got %v", err)
	}
	var l unstructured.UnstructuredList
	l.SetGroupVersionKind(claimGVK.GroupVersion().WithKind("SandboxClaimList"))
	if err := b.Client.List(context.Background(), &l); err != nil || len(l.Items) != 0 {
		t.Fatalf("claim left behind: %d %v", len(l.Items), err)
	}
}

func TestSetRateLimit(t *testing.T) {
	c := &rest.Config{QPS: -1}
	SetRateLimit(c, 0, 0)
	if c.QPS != -1 {
		t.Fatalf("qps 0 must keep the default, got %v", c.QPS)
	}
	SetRateLimit(c, 5, 10)
	if c.QPS != 5 || c.Burst != 10 {
		t.Fatalf("got %v/%v", c.QPS, c.Burst)
	}
}
