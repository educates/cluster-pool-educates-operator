package v1alpha1

import (
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ClusterPoolSpec declares one kind of cluster: the cluster pods that make
// it, and how many the pool keeps.
// +kubebuilder:validation:XValidation:rule="self.maximum >= self.warm",message="maximum must not be below warm"
type ClusterPoolSpec struct {
	// Template shapes every cluster pod of the pool.
	Template ClusterPodTemplate `json:"template"`

	// Warm is how many unclaimed cluster pods the pool keeps, ready or
	// starting, so that a claim finds one without waiting for a new one.
	// +kubebuilder:validation:Minimum=0
	Warm int32 `json:"warm"`

	// Maximum is the hard cap on the pool's cluster pods, claimed and
	// unclaimed together, those being deleted included until they are gone.
	// It is never below Warm.
	// +kubebuilder:validation:Minimum=0
	Maximum int32 `json:"maximum"`

	// StartupTimeout is how long a cluster pod has to become ready. One
	// not ready by then is deleted and replaced. It is 10 minutes unless
	// the pool sets it.
	// +kubebuilder:default="10m"
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="startupTimeout must be positive"
	// +optional
	StartupTimeout *metav1.Duration `json:"startupTimeout,omitempty"`

	// ClaimAuthorization says which claims the pool admits, beyond being a
	// live session's, which every claim must be. With none, the pool
	// admits a live session's claim from any workshop namespace.
	// +optional
	ClaimAuthorization *ClusterPoolClaimAuthorization `json:"claimAuthorization,omitempty"`
}

// DefaultStartupTimeout is the startup timeout of a pool that sets none.
const DefaultStartupTimeout = 10 * time.Minute

// ClusterPoolClaimAuthorization says which claims a pool admits: those from
// the workshop namespaces it selects that present its shared secret.
type ClusterPoolClaimAuthorization struct {
	// NamespaceSelector selects, by label, the workshop namespaces whose
	// claims the pool admits. Educates labels a workshop namespace with the
	// names of its workshop, training portal and workshop environment, as
	// training.educates.dev/workshop.name. Absent, the pool admits every
	// workshop namespace.
	// +optional
	NamespaceSelector *metav1.LabelSelector `json:"namespaceSelector,omitempty"`

	// SharedSecret, when set, is what a claim must present as its own
	// claimAuthorization.sharedSecret for the pool to admit it, so a
	// Workshop must be written to use the pool.
	// +optional
	SharedSecret string `json:"sharedSecret,omitempty"`
}

// ClusterPodTemplate is what a pool's cluster pods run. What a kind of
// cluster installs is the image's business: the pool names no installation
// steps.
type ClusterPodTemplate struct {
	// Image is the cluster pod image, which meets the cluster pod image
	// contract.
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`

	// ImagePullPolicy is the image's pull policy. Empty leaves it to
	// Kubernetes: Always for the tag latest, IfNotPresent for any other.
	// +kubebuilder:validation:Enum=Always;IfNotPresent;Never
	// +optional
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`

	// Env holds environment variables passed to the image, beside those the
	// contract gives. A variable taken from a Secret or ConfigMap takes it
	// from the cluster pods' namespace.
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// Args holds arguments passed to the image's entrypoint.
	// +optional
	Args []string `json:"args,omitempty"`

	// Resources holds the CPU and memory requests and limits of each cluster
	// pod. Docker's containers stay in the pod's cgroup, so the limits hold
	// the whole kind cluster.
	// +optional
	Resources ClusterPodResources `json:"resources,omitempty"`

	// DockerStorage is the storage of Docker's data root.
	DockerStorage DockerStorage `json:"dockerStorage"`
}

// ClusterPodResources holds a cluster pod's CPU and memory requests and
// limits.
type ClusterPodResources struct {
	// Requests is what the scheduler reserves for each cluster pod.
	// +optional
	Requests ResourceAmounts `json:"requests,omitempty"`

	// Limits is what the kubelet lets each cluster pod use.
	// +optional
	Limits ResourceAmounts `json:"limits,omitempty"`
}

// ResourceAmounts holds an amount of CPU and of memory.
type ResourceAmounts struct {
	// CPU, in cores, as 1 or 500m.
	// +optional
	CPU *resource.Quantity `json:"cpu,omitempty"`

	// Memory, in bytes, as 6Gi.
	// +optional
	Memory *resource.Quantity `json:"memory,omitempty"`
}

// DockerStorage is the storage of a cluster pod's Docker data root, an
// emptyDir on the node.
type DockerStorage struct {
	// SizeLimit is the size the kubelet lets Docker's data root grow to
	// before it evicts the cluster pod, so a cluster cannot fill a node's
	// disk.
	SizeLimit resource.Quantity `json:"sizeLimit"`
}

// ClusterPoolStatus counts a pool's cluster pods.
type ClusterPoolStatus struct {
	// WarmPods counts the cluster pods that are ready and unclaimed.
	// +optional
	WarmPods int32 `json:"warmPods"`

	// StartingPods counts the unclaimed cluster pods not ready yet.
	// +optional
	StartingPods int32 `json:"startingPods"`

	// ClaimedPods counts the cluster pods bound to a cluster claim.
	// +optional
	ClaimedPods int32 `json:"claimedPods"`

	// Conditions hold the pool's Ready condition.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// ObservedGeneration is the generation this status was computed from.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// ConditionReady is a pool's condition that it has its warm count of warm
// cluster pods, and a claim's that its cluster pod is ready and its Secret
// written.
const ConditionReady = "Ready"

// The reasons of a pool's Ready condition.
const (
	// ReasonWarm: every pod of the warm count is warm.
	ReasonWarm = "Warm"
	// ReasonStarting: pods of the warm count are still starting. On a
	// claim's Ready condition, its cluster pod is.
	ReasonStarting = "Starting"
	// ReasonAtMaximum: claimed pods, and pods being deleted, fill so much
	// of the maximum that the pool cannot keep its warm count.
	ReasonAtMaximum = "AtMaximum"
)

// ClusterPool keeps the cluster pods of one kind of cluster, between a warm
// count and a hard maximum. Its name, and a suffix of six characters, name
// its cluster pods and their Services, so it is a DNS label of at most 57
// characters.
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 57 && self.metadata.name.matches('^[a-z]([-a-z0-9]*[a-z0-9])?$')",message="the name must be a DNS label, starting with a letter, of at most 57 characters"
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Warm",type=integer,JSONPath=`.status.warmPods`
// +kubebuilder:printcolumn:name="Starting",type=integer,JSONPath=`.status.startingPods`
// +kubebuilder:printcolumn:name="Claimed",type=integer,JSONPath=`.status.claimedPods`
// +kubebuilder:printcolumn:name="Maximum",type=integer,JSONPath=`.spec.maximum`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type ClusterPool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ClusterPoolSpec   `json:"spec"`
	Status ClusterPoolStatus `json:"status,omitempty"`
}

// ClusterPoolList is a list of ClusterPools.
// +kubebuilder:object:root=true
type ClusterPoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterPool `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &ClusterPool{}, &ClusterPoolList{})
		return nil
	})
}
