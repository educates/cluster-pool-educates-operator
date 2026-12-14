package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ClusterClaimSpec names the cluster pool a claim takes its cluster pod
// from, and what it presents to that pool's claim authorization.
type ClusterClaimSpec struct {
	// Pool names the ClusterPool the claim takes a cluster pod from, and so
	// the kind of cluster its claimant gets. It cannot be changed once set.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="pool cannot be changed"
	Pool string `json:"pool"`

	// ClaimAuthorization is what the claim presents to its pool's claim
	// authorization.
	// +optional
	ClaimAuthorization *ClusterClaimAuthorization `json:"claimAuthorization,omitempty"`
}

// ClusterClaimAuthorization is what a claim presents to its pool's claim
// authorization.
type ClusterClaimAuthorization struct {
	// SharedSecret must equal the pool's claimAuthorization.sharedSecret
	// when the pool sets one.
	// +optional
	SharedSecret string `json:"sharedSecret,omitempty"`
}

// ClusterClaimPhase is where a claim is in its life.
// +kubebuilder:validation:Enum=Pending;Bound;Ready;Failed
type ClusterClaimPhase string

const (
	// ClusterClaimPending: the claim is bound to no cluster pod yet.
	ClusterClaimPending ClusterClaimPhase = "Pending"
	// ClusterClaimBound: the claim is bound to a cluster pod that is not
	// ready yet.
	ClusterClaimBound ClusterClaimPhase = "Bound"
	// ClusterClaimReady: the claim's cluster pod is ready, and the claim's
	// Secret holds what its claimant needs to use it.
	ClusterClaimReady ClusterClaimPhase = "Ready"
	// ClusterClaimFailed: the claim's cluster pod went after the claim was
	// ready, or with its pool. The claim binds no other: its claimant holds
	// credentials for the pod that went, so only a new session repairs it.
	ClusterClaimFailed ClusterClaimPhase = "Failed"
)

// ClusterClaimStatus mirrors the claim's binding, which the cluster pod's
// labels record.
type ClusterClaimStatus struct {
	// Phase is where the claim is in its life.
	// +optional
	Phase ClusterClaimPhase `json:"phase,omitempty"`

	// ClusterPod names the cluster pod the claim is bound to, in the cluster
	// pods' namespace.
	// +optional
	ClusterPod string `json:"clusterPod,omitempty"`

	// SecretName names the claim's Secret, in the claim's namespace, once it
	// is written.
	// +optional
	SecretName string `json:"secretName,omitempty"`

	// Conditions hold the claim's Authorized, Bound and Ready conditions.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// ObservedGeneration is the generation this status was computed from.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// ClusterClaimConditionAuthorized is a claim's condition that it may bind
// a cluster pod: it is a live session's, and its pool admits it. A claim is
// checked until it binds, and a bound claim stays authorized.
const ClusterClaimConditionAuthorized = "Authorized"

// The reasons of a claim's Authorized condition.
const (
	// ClusterClaimReasonAuthorized: the claim is a live session's, and its
	// pool admits it.
	ClusterClaimReasonAuthorized = "Authorized"
	// ClusterClaimReasonNotASession: the claim is not a live session's. Its
	// namespace is no workshop namespace, or it is named after no
	// WorkshopSession of that namespace's WorkshopEnvironment, or either is
	// being deleted.
	ClusterClaimReasonNotASession = "NotASession"
	// ClusterClaimReasonPoolNotFound: the claim's pool does not exist, or is
	// being deleted.
	ClusterClaimReasonPoolNotFound = "PoolNotFound"
	// ClusterClaimReasonAwaitingAuthorization: the claim's pool does not
	// admit it: its namespace's labels do not match the pool's namespace
	// selector, or it does not present the pool's shared secret.
	ClusterClaimReasonAwaitingAuthorization = "AwaitingAuthorization"
)

// ClusterClaimConditionBound is a claim's condition that it is bound to a
// cluster pod.
const ClusterClaimConditionBound = "Bound"

// ClusterClaimConditionReady is a claim's condition that its cluster pod is
// ready and its Secret written.
const ClusterClaimConditionReady = "Ready"

// The reasons of a claim's Bound and Ready conditions.
const (
	// ClusterClaimReasonBound: the claim is bound to a cluster pod.
	ClusterClaimReasonBound = "Bound"
	// ClusterClaimReasonNotAuthorized: the claim binds no cluster pod until
	// it is authorized.
	ClusterClaimReasonNotAuthorized = "NotAuthorized"
	// ClusterClaimReasonPoolFull: the claim's pool has no unclaimed cluster
	// pod to bind, and its maximum leaves no room for another.
	ClusterClaimReasonPoolFull = "PoolFull"
	// ClusterClaimReasonNotBound: the claim is bound to no cluster pod yet,
	// so it cannot be ready.
	ClusterClaimReasonNotBound = "NotBound"
	// ClusterClaimReasonStarting: the claim's cluster pod is still starting.
	ClusterClaimReasonStarting = "Starting"
	// ClusterClaimReasonSecretWritten: the claim's cluster pod is ready and
	// the claim's Secret is written.
	ClusterClaimReasonSecretWritten = "SecretWritten"
	// ClusterClaimReasonClusterPodFailed: the claim's cluster pod failed
	// after the claim was ready, so the claim is Failed. It is also the
	// reason of the event on a claim whose cluster pod failed before it was
	// ready, which binds another.
	ClusterClaimReasonClusterPodFailed = "ClusterPodFailed"
	// ClusterClaimReasonPoolDeleted: the claim's pool was deleted, and the
	// claim's cluster pod with it, so the claim is Failed.
	ClusterClaimReasonPoolDeleted = "PoolDeleted"
)

// ClusterClaim is a session's request for a cluster pod from one cluster
// pool. A session makes it as a session object named after the session, in
// its workshop namespace. Its name is matched as a label value, on its
// cluster pod and against its claimant's workshop pod, so it is at most 63
// characters, as a session's name is.
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 63",message="the name must be at most 63 characters: a claim is named after a session, whose name labels its workshop pod"
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Pool",type=string,JSONPath=`.spec.pool`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Cluster Pod",type=string,JSONPath=`.status.clusterPod`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type ClusterClaim struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ClusterClaimSpec   `json:"spec"`
	Status ClusterClaimStatus `json:"status,omitempty"`
}

// ClusterClaimList is a list of ClusterClaims.
// +kubebuilder:object:root=true
type ClusterClaimList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterClaim `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &ClusterClaim{}, &ClusterClaimList{})
		return nil
	})
}
