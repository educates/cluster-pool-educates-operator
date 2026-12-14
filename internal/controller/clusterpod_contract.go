package controller

// The cluster pod image contract, as the operator meets it: what it gives
// every cluster pod. docs/cluster-pod-image-contract.md documents it for
// authors of cluster pod images, and every name here is the one it gives.
const (
	// dockerDataRoot is where the cluster pod's emptyDir is mounted, the
	// data root Docker keeps its images and containers in.
	dockerDataRoot = "/var/lib/docker"
)
