package poolctl

import (
	"encoding/json"
	"fmt"
	"hash/fnv"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
)

// SandboxUID is the user and group sandboxd and the code it runs use inside
// the pod. It matches the "sandbox" user in images/sandbox/Dockerfile.
const SandboxUID = 1000

// Default limits applied when the pool spec leaves them unset.
var defaultLimits = corev1.ResourceList{
	corev1.ResourceCPU:              resource.MustParse("1"),
	corev1.ResourceMemory:           resource.MustParse("1Gi"),
	corev1.ResourceEphemeralStorage: resource.MustParse("2Gi"),
}

var defaultRequests = corev1.ResourceList{
	corev1.ResourceCPU:              resource.MustParse("50m"),
	corev1.ResourceMemory:           resource.MustParse("64Mi"),
	corev1.ResourceEphemeralStorage: resource.MustParse("64Mi"),
}

// Capabilities sandboxd is told to report because the pod spec and the
// pool's NetworkPolicy enforce them, not sandboxd itself. The conformance
// suite checks each one against a real pod.
const externalCaps = "no_network,fs_write_isolation"

func port(p *v1.SandboxPool) int32 {
	if p.Spec.Port > 0 {
		return p.Spec.Port
	}
	return 7000
}

// SpecHash identifies the pod-shaping part of a pool's spec: everything
// except the replica count.
func SpecHash(p *v1.SandboxPool) string {
	spec := p.Spec.DeepCopy()
	spec.Replicas = 0
	b, _ := json.Marshal(spec)
	h := fnv.New64a()
	_, _ = h.Write(b)
	_, _ = h.Write([]byte(podSpecVersion))
	return fmt.Sprintf("%016x", h.Sum64())
}

// podSpecVersion changes whenever BuildPod changes what it produces, so an
// upgraded controller replaces warm pods built by an older one.
const podSpecVersion = "3"

// nodeLossSeconds is how long a sandbox pod stays on a node that Kubernetes
// has marked unreachable or not ready. The default is 300, and until the pod
// is evicted its sandbox looks alive, so a task in it can hang that long.
const nodeLossSeconds = 5

// BuildPod returns a new warm pod for pool p: non-root, read-only root
// filesystem with writable emptyDirs for /work and /tmp, no service-account
// token, no capabilities, seccomp RuntimeDefault, and resource limits
// including ephemeral storage. The per-pod PID limit is a kubelet setting
// (podPidsLimit), set in scripts/kind/cluster.yaml.
func BuildPod(p *v1.SandboxPool) *corev1.Pod {
	res := *p.Spec.Resources.DeepCopy()
	if res.Limits == nil {
		res.Limits = corev1.ResourceList{}
	}
	if res.Requests == nil {
		res.Requests = corev1.ResourceList{}
	}
	for k, v := range defaultLimits {
		if _, ok := res.Limits[k]; !ok {
			res.Limits[k] = v
		}
	}
	for k, v := range defaultRequests {
		if _, ok := res.Requests[k]; !ok {
			res.Requests[k] = v
		}
	}
	size := resource.MustParse("1Gi")
	if p.Spec.WorkSizeLimit != nil {
		if q, err := resource.ParseQuantity(*p.Spec.WorkSizeLimit); err == nil {
			size = q
		}
	}
	pt := port(p)
	emptyDir := func(name string) corev1.Volume {
		s := size.DeepCopy()
		return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &s}}}
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: p.Name + "-",
			Namespace:    p.Namespace,
			Labels:       map[string]string{v1.LabelPool: p.Name, v1.LabelRole: v1.RoleSandbox, v1.LabelSpecHash: SpecHash(p)},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: v1.GroupVersion.String(), Kind: "SandboxPool", Name: p.Name, UID: p.UID,
				Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
			}},
		},
		Spec: corev1.PodSpec{
			RestartPolicy:                 corev1.RestartPolicyNever,
			AutomountServiceAccountToken:  ptr.To(false),
			EnableServiceLinks:            ptr.To(false),
			RuntimeClassName:              p.Spec.RuntimeClassName,
			TerminationGracePeriodSeconds: ptr.To[int64](1),
			Tolerations: []corev1.Toleration{
				{Key: corev1.TaintNodeUnreachable, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: ptr.To[int64](nodeLossSeconds)},
				{Key: corev1.TaintNodeNotReady, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: ptr.To[int64](nodeLossSeconds)},
			},
			// sandboxd would otherwise be PID 1 and inherit every orphaned
			// process, and it does not reap them, so their zombies would hold
			// PIDs until the pod's PID limit is exhausted. With a shared
			// process namespace the pause container is PID 1 and reaps them.
			ShareProcessNamespace: ptr.To(true),
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:   ptr.To(true),
				RunAsUser:      ptr.To[int64](SandboxUID),
				RunAsGroup:     ptr.To[int64](SandboxUID),
				FSGroup:        ptr.To[int64](SandboxUID),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name:            "sandboxd",
				Image:           p.Spec.Image,
				ImagePullPolicy: p.Spec.ImagePullPolicy,
				Command:         []string{"/usr/local/bin/sandboxd"},
				Args: []string{
					"--listen", fmt.Sprintf("tcp://0.0.0.0:%d", pt),
					"--session-dir", "/work", "--run-base", "/tmp/asi-runs",
					"--user", "", "--cgroup-root", "off",
					"--external-capabilities", externalCaps,
					// shareProcessNamespace (above) makes the pause process PID 1,
					// so Reset needs this to kill stray processes.
					"--pod-pid-namespace",
				},
				Ports:     []corev1.ContainerPort{{Name: "sandboxd", ContainerPort: pt}},
				Resources: res,
				ReadinessProbe: &corev1.Probe{
					ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(pt)}},
					PeriodSeconds: 1, FailureThreshold: 3,
				},
				SecurityContext: &corev1.SecurityContext{
					RunAsNonRoot:             ptr.To(true),
					AllowPrivilegeEscalation: ptr.To(false),
					ReadOnlyRootFilesystem:   ptr.To(true),
					Privileged:               ptr.To(false),
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
				VolumeMounts: []corev1.VolumeMount{{Name: "work", MountPath: "/work"}, {Name: "tmp", MountPath: "/tmp"}},
			}},
			Volumes: []corev1.Volume{emptyDir("work"), emptyDir("tmp")},
		},
	}
}

// NetworkPolicyName is the name of a pool's NetworkPolicy.
func NetworkPolicyName(p *v1.SandboxPool) string { return p.Name + "-sandbox" }

// BuildNetworkPolicy returns the pool's policy: no egress at all, and
// ingress only to sandboxd's port from the allowed pods (workers and pool
// managers by default).
func BuildNetworkPolicy(p *v1.SandboxPool) *networkingv1.NetworkPolicy {
	from := p.Spec.AllowIngressFrom
	if len(from) == 0 {
		from = []metav1.LabelSelector{{MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key: "app", Operator: metav1.LabelSelectorOpIn, Values: []string{"asi-worker", "asi-poolmgr"},
		}}}}
	}
	var peers []networkingv1.NetworkPolicyPeer
	for i := range from {
		peers = append(peers, networkingv1.NetworkPolicyPeer{PodSelector: from[i].DeepCopy()})
	}
	pt := intstr.FromInt32(port(p))
	tcp := corev1.ProtocolTCP
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: NetworkPolicyName(p), Namespace: p.Namespace,
			Labels: map[string]string{v1.LabelPool: p.Name},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: v1.GroupVersion.String(), Kind: "SandboxPool", Name: p.Name, UID: p.UID,
				Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
			}},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{v1.LabelPool: p.Name}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: peers, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &pt}}}},
			Egress:      []networkingv1.NetworkPolicyEgressRule{},
		},
	}
}
