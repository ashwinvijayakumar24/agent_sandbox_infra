// Command asi-k8s-jobs is the baseline of docs/PLAN.md section 3.3, arm 7: one
// Kubernetes Job per task, with no warm pool and no scheduler of our own.
// The agent loop runs inside the Job's pod, retries are the Job's
// backoffLimit, and the verdict comes back as the container's termination
// message. It is what most people build first, and what the Kubernetes
// backend has to beat.
//
//	asi-k8s-jobs --episodes 2000 --tasks 3000 --max-active 96 --runtime-class gvisor
//
// The same binary is the agent in the pod (asi-k8s-jobs agent ...), and
// splits a trace file into the one-episode files the image carries
// (asi-k8s-jobs split TRACES DIR).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend/kube"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/benchrec"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/stats"
)

const (
	labelRun       = "asi.dev/jobs-run"
	annotationTask = "asi.dev/task"
)

type cfg struct {
	Name         string  `json:"name"`
	Tasks        int     `json:"tasks"`
	Episodes     int     `json:"episodes"`
	MaxActive    int     `json:"max_active"`
	RuntimeClass string  `json:"runtime_class"`
	Image        string  `json:"image"`
	LatencyScale float64 `json:"latency_scale"`
	Recheck      int     `json:"recheck"`
	BackoffLimit int     `json:"backoff_limit"`
	KubeQPS      float64 `json:"kube_qps"`
	KubeBurst    int     `json:"kube_burst"`
	Creators     int     `json:"creators"`
	Namespace    string  `json:"namespace"`
	Context      string  `json:"kube_context"`
	Note         string  `json:"note"`
}

// task is one line of raw/tasks.jsonl. Submitted and Done are this
// process's clock; the verdict's times are the node's.
type task struct {
	Index     int      `json:"index"`
	Submitted float64  `json:"submitted"` // the Job create call began
	Done      float64  `json:"done"`      // the Job's terminal condition was seen
	State     string   `json:"state"`
	Failures  int32    `json:"pod_failures"`
	Verdicts  int      `json:"verdicts"` // successful pods; more than 1 is duplicate work
	Verdict   *verdict `json:"verdict,omitempty"`
}

type summary struct {
	RunID            string         `json:"run_id"`
	Tasks            int            `json:"tasks"`
	ByState          map[string]int `json:"by_state"`
	WallS            float64        `json:"wall_s"`
	TrajPerHour      float64        `json:"trajectories_per_hour"`
	ColdStartP50S    float64        `json:"job_create_to_agent_start_p50_s"`
	ColdStartP99S    float64        `json:"job_create_to_agent_start_p99_s"`
	RunTimeP50S      float64        `json:"run_time_p50_s"`
	RunTimeP99S      float64        `json:"run_time_p99_s"`
	SandboxMeanS     float64        `json:"sandbox_mean_s"`
	FinishP50S       float64        `json:"agent_end_to_job_done_p50_s"`
	JobLatencyP50S   float64        `json:"job_latency_p50_s"`
	JobLatencyP99S   float64        `json:"job_latency_p99_s"`
	RetriedTasks     int            `json:"retried_tasks"`
	DuplicateResults int            `json:"duplicate_results"`
	Mismatches       int            `json:"observation_mismatches"`
	Nondeterministic int            `json:"nondeterministic_steps"`
	Pass             bool           `json:"integrity_pass"`
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agent":
			agentMain(os.Args[2:])
			return
		case "split":
			if err := split(os.Args[2], os.Args[3]); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	var c cfg
	flag.StringVar(&c.Name, "name", "k8s_jobs", "run name")
	flag.IntVar(&c.Tasks, "tasks", 1000, "Jobs to run (episodes are cycled, as in asi-bench)")
	flag.IntVar(&c.Episodes, "episodes", 2000, "episodes in the image")
	flag.IntVar(&c.MaxActive, "max-active", 96, "unfinished Jobs at once; set it to the asi arm's slot count to compare at equal concurrency")
	flag.StringVar(&c.RuntimeClass, "runtime-class", "", "RuntimeClass of the pods ('' = the cluster's default, runc)")
	flag.StringVar(&c.Image, "image", "asi-job:dev", "image with the episodes and this binary")
	flag.Float64Var(&c.LatencyScale, "latency-scale", 0.2, "model latency multiplier")
	flag.IntVar(&c.Recheck, "recheck", 8, "reruns of a mismatching step")
	flag.IntVar(&c.BackoffLimit, "backoff-limit", 5, "Job backoffLimit")
	flag.Float64Var(&c.KubeQPS, "kube-qps", 0, "client-side API request limit (0 = none)")
	flag.IntVar(&c.KubeBurst, "kube-burst", 0, "burst for --kube-qps")
	flag.IntVar(&c.Creators, "creators", 16, "concurrent Job create calls")
	flag.StringVar(&c.Namespace, "namespace", "asi", "namespace")
	flag.StringVar(&c.Context, "context", "", "kubeconfig context")
	flag.StringVar(&c.Note, "note", "", "free-text note stored in config.json")
	runs := flag.String("runs", "benchmarks/runs", "where run folders go")
	timeout := flag.Duration("timeout", 30*time.Minute, "give up after this long")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if err := run(ctx, c, *runs); err != nil {
		log.Fatal(err)
	}
}

// tracker collects what the informers report.
type tracker struct {
	mu    sync.Mutex
	tasks []task
	pods  map[int]map[string]*verdict // task -> successful pod -> verdict
	slots chan struct{}
	left  sync.WaitGroup
}

func taskIndex(o metav1.Object) (int, bool) {
	var i int
	_, err := fmt.Sscanf(o.GetAnnotations()[annotationTask], "%d", &i)
	return i, err == nil
}

func (t *tracker) pod(p *corev1.Pod) {
	i, ok := taskIndex(p)
	if !ok || p.Status.Phase != corev1.PodSucceeded || len(p.Status.ContainerStatuses) == 0 {
		return
	}
	term := p.Status.ContainerStatuses[0].State.Terminated
	if term == nil {
		return
	}
	v := &verdict{}
	if json.Unmarshal([]byte(term.Message), v) != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pods[i] == nil {
		t.pods[i] = map[string]*verdict{}
	}
	t.pods[i][p.Name] = v
}

func (t *tracker) job(j *batchv1.Job) {
	i, ok := taskIndex(j)
	if !ok {
		return
	}
	state := ""
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			state = "COMPLETE"
		case batchv1.JobFailed:
			state = "ERRORED"
		}
	}
	if state == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tasks[i].State != "" {
		return
	}
	t.tasks[i].State, t.tasks[i].Done, t.tasks[i].Failures = state, unix(time.Now()), j.Status.Failed
	<-t.slots
	t.left.Done()
}

func run(ctx context.Context, c cfg, runs string) error {
	rc, err := config.GetConfigWithContext(c.Context)
	if err != nil {
		return err
	}
	kube.SetRateLimit(rc, c.KubeQPS, c.KubeBurst)
	kc, err := client.New(rc, client.Options{Scheme: clientgoscheme.Scheme})
	if err != nil {
		return err
	}
	runID := fmt.Sprintf("jobs-%d", time.Now().Unix())
	if err := ensurePolicy(ctx, kc, c.Namespace); err != nil {
		return err
	}
	t := &tracker{tasks: make([]task, c.Tasks), pods: map[int]map[string]*verdict{}, slots: make(chan struct{}, c.MaxActive)}
	t.left.Add(c.Tasks)
	sel := cache.ByObject{Label: labels.SelectorFromSet(labels.Set{labelRun: runID})}
	ca, err := cache.New(rc, cache.Options{Scheme: clientgoscheme.Scheme, DefaultNamespaces: map[string]cache.Config{c.Namespace: {}},
		ByObject: map[client.Object]cache.ByObject{&batchv1.Job{}: sel, &corev1.Pod{}: sel}})
	if err != nil {
		return err
	}
	handle := func(o any) {
		switch x := o.(type) {
		case *batchv1.Job:
			t.job(x)
		case *corev1.Pod:
			t.pod(x)
		}
	}
	for _, o := range []client.Object{&batchv1.Job{}, &corev1.Pod{}} {
		inf, err := ca.GetInformer(ctx, o)
		if err != nil {
			return err
		}
		if _, err := inf.AddEventHandler(toolscache.ResourceEventHandlerFuncs{AddFunc: handle, UpdateFunc: func(_, n any) { handle(n) }}); err != nil {
			return err
		}
	}
	go func() { _ = ca.Start(ctx) }()
	if !ca.WaitForCacheSync(ctx) {
		return fmt.Errorf("informers did not sync")
	}

	start := time.Now()
	create := make(chan int)
	errs := make(chan error, c.Creators)
	for range c.Creators {
		go func() {
			for i := range create {
				t.mu.Lock()
				t.tasks[i] = task{Index: i, Submitted: unix(time.Now())}
				t.mu.Unlock()
				if err := kc.Create(ctx, buildJob(c, runID, i)); err != nil {
					errs <- fmt.Errorf("create job %d: %w", i, err)
					return
				}
			}
		}()
	}
	go func() {
		defer close(create)
		for i := range c.Tasks {
			select {
			case t.slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case create <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	done := make(chan struct{})
	go func() { t.left.Wait(); close(done) }()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
wait:
	for {
		select {
		case <-done:
			break wait
		case err := <-errs:
			return err
		case <-ctx.Done():
			log.Print("timed out; unfinished Jobs are reported as INCOMPLETE")
			break wait
		case <-tick.C:
			t.mu.Lock()
			n := 0
			for i := range t.tasks {
				if t.tasks[i].State != "" {
					n++
				}
			}
			t.mu.Unlock()
			log.Printf("%d/%d jobs done after %.0f s", n, c.Tasks, time.Since(start).Seconds())
		}
	}
	time.Sleep(time.Second) // let the last pod updates arrive
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.tasks {
		t.tasks[i].Verdicts = len(t.pods[i])
		for _, v := range t.pods[i] {
			t.tasks[i].Verdict = v
		}
	}
	sum := summarize(runID, t.tasks)
	b, _ := json.MarshalIndent(sum, "", "  ")
	fmt.Println(string(b))
	if runs != "" {
		r, _, err := benchrec.New(runs, c.Name, c)
		if err != nil {
			return err
		}
		if err := r.WriteJSON("summary.json", sum); err != nil {
			return err
		}
		f, err := os.Create(r.Dir + "/raw/tasks.jsonl")
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		for _, x := range t.tasks {
			_ = enc.Encode(x)
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Println("run folder:", r.Dir)
	}
	if !sum.Pass {
		return fmt.Errorf("integrity check failed")
	}
	return nil
}

func summarize(runID string, ts []task) summary {
	s := summary{RunID: runID, Tasks: len(ts), ByState: map[string]int{}}
	var cold, rt, fin, lat, sb []float64
	first, last := 0.0, 0.0
	for _, t := range ts {
		st := t.State
		if st == "COMPLETE" {
			switch {
			case t.Verdict == nil:
				st = "NO_VERDICT"
			case t.Verdict.Mismatches > 0:
				st = "FAILED" // the same rule as the asi worker's replay agent
			default:
				st = "SUCCEEDED"
			}
		}
		if st == "" {
			st = "INCOMPLETE"
		}
		s.ByState[st]++
		if t.Failures > 0 {
			s.RetriedTasks++
		}
		s.DuplicateResults += max(0, t.Verdicts-1)
		if first == 0 || t.Submitted > 0 && t.Submitted < first {
			first = t.Submitted
		}
		last = max(last, t.Done)
		if t.Verdict == nil || t.Done == 0 {
			continue
		}
		v := t.Verdict
		cold, rt = append(cold, v.Start-t.Submitted), append(rt, v.End-v.Start)
		fin, lat, sb = append(fin, t.Done-v.End), append(lat, t.Done-t.Submitted), append(sb, v.SandboxS)
		s.Mismatches += v.Mismatches
		s.Nondeterministic += v.Nondeterministic
	}
	if len(lat) == 0 {
		return s
	}
	s.WallS = last - first
	s.TrajPerHour = float64(len(lat)) / s.WallS * 3600
	s.ColdStartP50S, s.ColdStartP99S = stats.Percentile(cold, 50), stats.Percentile(cold, 99)
	s.RunTimeP50S, s.RunTimeP99S = stats.Percentile(rt, 50), stats.Percentile(rt, 99)
	s.FinishP50S = stats.Percentile(fin, 50)
	s.JobLatencyP50S, s.JobLatencyP99S = stats.Percentile(lat, 50), stats.Percentile(lat, 99)
	for _, x := range sb {
		s.SandboxMeanS += x / float64(len(sb))
	}
	s.Pass = s.ByState["SUCCEEDED"]+s.ByState["FAILED"] == len(ts) && s.DuplicateResults == 0
	return s
}

// buildJob gives the pod the same limits and hardening as a SandboxPool pod
// (internal/k8s/poolctl), so the arms differ in how work reaches a sandbox
// and not in what the sandbox is.
func buildJob(c cfg, runID string, i int) *batchv1.Job {
	meta := metav1.ObjectMeta{Labels: map[string]string{labelRun: runID, "app": "asi-job"},
		Annotations: map[string]string{annotationTask: fmt.Sprint(i)}}
	q := resource.MustParse
	size := q("256Mi")
	vol := func(n string) corev1.Volume {
		return corev1.Volume{Name: n, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &size}}}
	}
	var rc *string
	if c.RuntimeClass != "" {
		rc = &c.RuntimeClass
	}
	j := &batchv1.Job{ObjectMeta: *meta.DeepCopy(), Spec: batchv1.JobSpec{
		BackoffLimit: ptr.To(int32(c.BackoffLimit)), TTLSecondsAfterFinished: ptr.To[int32](30),
		Template: corev1.PodTemplateSpec{ObjectMeta: *meta.DeepCopy(), Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever, RuntimeClassName: rc,
			AutomountServiceAccountToken: ptr.To(false), EnableServiceLinks: ptr.To(false),
			TerminationGracePeriodSeconds: ptr.To[int64](1),
			SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To[int64](1000),
				RunAsGroup: ptr.To[int64](1000), FSGroup: ptr.To[int64](1000),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
			Containers: []corev1.Container{{
				Name: "agent", Image: c.Image, ImagePullPolicy: corev1.PullNever,
				Command: []string{"/usr/local/bin/asi-k8s-jobs", "agent", "--index", fmt.Sprint(i % c.Episodes),
					"--latency-scale", fmt.Sprint(c.LatencyScale), "--recheck", fmt.Sprint(c.Recheck)},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: q("50m"), corev1.ResourceMemory: q("64Mi"), corev1.ResourceEphemeralStorage: q("64Mi")},
					Limits:   corev1.ResourceList{corev1.ResourceCPU: q("1"), corev1.ResourceMemory: q("512Mi"), corev1.ResourceEphemeralStorage: q("1Gi")},
				},
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: ptr.To(false), ReadOnlyRootFilesystem: ptr.To(true),
					Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
				VolumeMounts: []corev1.VolumeMount{{Name: "work", MountPath: "/work"}, {Name: "tmp", MountPath: "/tmp"}},
			}},
			Volumes: []corev1.Volume{vol("work"), vol("tmp")},
		}}}}
	j.Namespace, j.Name = c.Namespace, fmt.Sprintf("%s-%06d", runID, i)
	return j
}

// ensurePolicy blocks all traffic of the Job pods: they run model-written
// code, and need no network.
func ensurePolicy(ctx context.Context, kc client.Client, ns string) error {
	err := kc.Create(ctx, &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "asi-jobs", Namespace: ns},
		Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "asi-job"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}}})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}
