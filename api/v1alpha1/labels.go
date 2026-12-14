package v1alpha1

const (
	// LabelPool names the pool a cluster pod, and each object made for it,
	// belongs to.
	LabelPool = "clusterpool.operators.educates.dev/pool"

	// LabelClusterPod names the cluster pod an object belongs to, and on
	// the cluster pod itself selects it alone.
	LabelClusterPod = "clusterpool.operators.educates.dev/cluster-pod"

	// LabelTemplateHash records on a cluster pod a hash of the cluster pod
	// template that made it, so the pool tells the pods of its current
	// template from those of an older one.
	LabelTemplateHash = "clusterpool.operators.educates.dev/template-hash"

	// SchedulingGateClusterPodObjects holds a cluster pod from scheduling
	// until the operator has made its own objects: its NetworkPolicy, which
	// admits nothing while the pod is unclaimed, its Service and its
	// Secrets. The operator creates every cluster pod with it, and removes
	// it once they exist, so a cluster pod never runs without them.
	SchedulingGateClusterPodObjects = "clusterpool.operators.educates.dev/cluster-pod-objects"

	// AnnotationFirstReady records on a cluster pod when the operator first
	// saw it ready, as an RFC 3339 time. A cluster pod with it has passed
	// its start, so its pool's startup timeout no longer applies to it.
	AnnotationFirstReady = "clusterpool.operators.educates.dev/first-ready"

	// LabelClaimNamespace, LabelClaimName and LabelClaimUID record a
	// cluster pod's binding: the namespace, name and UID of the cluster
	// claim it is bound to. A cluster pod with them is claimed. The labels
	// are the binding's source of truth.
	LabelClaimNamespace = "clusterpool.operators.educates.dev/claim-namespace"
	LabelClaimName      = "clusterpool.operators.educates.dev/claim-name"
	LabelClaimUID       = "clusterpool.operators.educates.dev/claim-uid"
)
