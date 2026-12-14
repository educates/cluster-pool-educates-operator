package v1alpha1

const (
	// LabelPool names the pool a cluster pod, and each object made for it,
	// belongs to.
	LabelPool = "clusterpool.operators.educates.dev/pool"

	// LabelClusterPod names the cluster pod an object belongs to, and on
	// the cluster pod itself selects it alone.
	LabelClusterPod = "clusterpool.operators.educates.dev/cluster-pod"

	// LabelClaimNamespace, LabelClaimName and LabelClaimUID record a
	// cluster pod's binding: the namespace, name and UID of the cluster
	// claim it is bound to. A cluster pod with them is claimed. The labels
	// are the binding's source of truth.
	LabelClaimNamespace = "clusterpool.operators.educates.dev/claim-namespace"
	LabelClaimName      = "clusterpool.operators.educates.dev/claim-name"
	LabelClaimUID       = "clusterpool.operators.educates.dev/claim-uid"
)
