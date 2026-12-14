package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Labels the controller and the Kubernetes backend put on sandbox pods.
const (
	// LabelPool names the SandboxPool a pod belongs to.
	LabelPool = "sandbox.asi.dev/pool"
	// LabelSandbox is set when a pod is claimed; its value is the sandbox id
	// the control plane uses in Postgres. Pods without it are warm.
	LabelSandbox = "sandbox.asi.dev/sandbox-id"
	// LabelAgent names the node agent (pool manager) that claimed the pod,
	// so each agent lists only its own sandboxes.
	LabelAgent = "sandbox.asi.dev/agent"
	// LabelRole marks every sandbox pod, so one NetworkPolicy and one
	// selector cover all pools.
	LabelRole = "sandbox.asi.dev/role"
	// LabelSpecHash is a hash of the pool spec (without replicas) a pod was
	// built from. Warm pods with an outdated hash are replaced.
	LabelSpecHash = "sandbox.asi.dev/spec-hash"
	// AnnotationAgentPod names the pod (in the same namespace) of the node
	// agent that claimed a sandbox pod. When that pod no longer exists the
	// agent cannot clean up, so the controller deletes the sandbox pod.
	AnnotationAgentPod = "sandbox.asi.dev/agent-pod"
	// RoleSandbox is the value of LabelRole on sandbox pods.
	RoleSandbox = "sandbox"
)

// SandboxPoolSpec describes the warm pods a pool keeps.
type SandboxPoolSpec struct {
	// Replicas is the number of warm (unclaimed) pods to keep. Claimed pods
	// do not count: claiming a pod makes the controller start a new one.
	// +kubebuilder:validation:Minimum=0
	Replicas int32 `json:"replicas"`

	// Image is the sandbox image; it must run sandboxd on Port.
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`

	// Port is sandboxd's TCP port inside the pod.
	// +kubebuilder:default=7000
	// +optional
	Port int32 `json:"port,omitempty"`

	// RuntimeClassName selects the container runtime, for example "gvisor".
	// Empty means the cluster default (runc).
	// +optional
	RuntimeClassName *string `json:"runtimeClassName,omitempty"`

	// Resources are the sandbox container's requests and limits, including
	// ephemeral-storage.
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// WorkSizeLimit caps each of the writable emptyDir volumes (/work and
	// /tmp). Defaults to 1Gi.
	// +optional
	WorkSizeLimit *string `json:"workSizeLimit,omitempty"`

	// ImagePullPolicy for the sandbox container.
	// +optional
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`

	// AllowIngressFrom is the pod label selector (in the pool's namespace)
	// allowed to reach sandboxd. Defaults to app=asi-worker plus
	// app=asi-poolmgr. All egress is always denied.
	// +optional
	AllowIngressFrom []metav1.LabelSelector `json:"allowIngressFrom,omitempty"`
}

// SandboxPoolStatus is what the controller last observed.
type SandboxPoolStatus struct {
	// ObservedGeneration is the spec generation the status describes.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Warm counts unclaimed pods that are not terminating or dead.
	Warm int32 `json:"warm"`
	// Ready counts warm pods whose sandboxd passes its readiness probe.
	Ready int32 `json:"ready"`
	// Claimed counts pods handed to a node agent and not yet deleted.
	Claimed int32 `json:"claimed"`
	// Replaced counts dead pods the controller has deleted since it started
	// (not persisted across controller restarts in any meaningful way; it
	// is a debugging aid).
	// +optional
	Replaced int64 `json:"replaced,omitempty"`
}

// SandboxPool keeps a number of warm sandbox pods. A node agent claims a
// warm pod by labelling it with a sandbox id; the controller then starts a
// replacement.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:subresource:scale:specpath=.spec.replicas,statuspath=.status.warm
// +kubebuilder:resource:shortName=sbp
// +kubebuilder:printcolumn:name="Replicas",type=integer,JSONPath=`.spec.replicas`
// +kubebuilder:printcolumn:name="Warm",type=integer,JSONPath=`.status.warm`
// +kubebuilder:printcolumn:name="Ready",type=integer,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="Claimed",type=integer,JSONPath=`.status.claimed`
type SandboxPool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   SandboxPoolSpec   `json:"spec,omitempty"`
	Status SandboxPoolStatus `json:"status,omitempty"`
}

// SandboxPoolList is a list of SandboxPools.
//
// +kubebuilder:object:root=true
type SandboxPoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []SandboxPool `json:"items"`
}
