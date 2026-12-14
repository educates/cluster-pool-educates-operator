package v1alpha1

const (
	// LabelPool names the pool a cluster pod, and each object made for it,
	// belongs to.
	LabelPool = "clusterpool.operators.educates.dev/pool"

	// LabelClusterPod names the cluster pod an object belongs to, and on
	// the cluster pod itself selects it alone.
	LabelClusterPod = "clusterpool.operators.educates.dev/cluster-pod"
)
