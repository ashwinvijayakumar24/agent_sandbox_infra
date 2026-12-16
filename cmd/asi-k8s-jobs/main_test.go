package main

import (
	"os"
	"path/filepath"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

func TestSplitKeepsOrder(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "t.jsonl")
	if err := os.WriteFile(src, []byte("{\"v\":2,\"id\":\"a\"}\n\n{\"v\":2,\"id\":\"b\"}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := split(src, d); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"a", "b"} {
		eps, err := trace.ReadFile(episodeFile(d, i))
		if err != nil || len(eps) != 1 || eps[0].ID != want {
			t.Fatalf("episode %d: %+v %v", i, eps, err)
		}
	}
}

// A finished Job frees its slot once, however many updates follow, and a
// task whose two pods both succeeded counts as duplicate work.
func TestTrackerAndSummary(t *testing.T) {
	tr := &tracker{tasks: []task{{Index: 0, Submitted: 1}}, pods: map[int]map[string]*verdict{}, slots: make(chan struct{}, 1)}
	tr.left.Add(1)
	tr.slots <- struct{}{}
	meta := metav1.ObjectMeta{Annotations: map[string]string{annotationTask: "0"}}
	for _, name := range []string{"p1", "p2"} {
		p := &corev1.Pod{ObjectMeta: *meta.DeepCopy(), Status: corev1.PodStatus{Phase: corev1.PodSucceeded,
			ContainerStatuses: []corev1.ContainerStatus{{State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				Message: `{"episode":"a","start":2,"end":3}`}}}}}}
		p.Name = name
		tr.pod(p)
	}
	j := &batchv1.Job{ObjectMeta: meta, Status: batchv1.JobStatus{Failed: 1,
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}}}
	tr.job(j)
	tr.job(j)
	tr.left.Wait()
	tr.tasks[0].Verdicts = len(tr.pods[0])
	tr.tasks[0].Verdict = tr.pods[0]["p1"]
	s := summarize("r", tr.tasks)
	if s.ByState["SUCCEEDED"] != 1 || s.DuplicateResults != 1 || s.RetriedTasks != 1 || s.Pass {
		t.Fatalf("%+v", s)
	}
}
