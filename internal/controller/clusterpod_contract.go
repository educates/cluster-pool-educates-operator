package controller

// The cluster pod image contract, as the operator meets it: what it gives
// every cluster pod. docs/cluster-pod-image-contract.md documents it for
// authors of cluster pod images, and every name here is the one it gives.
const (
	// The environment variables the operator sets in every cluster pod,
	// after the pool's own, so a pool cannot change them.
	envServiceDNSName = "CLUSTER_POD_SERVICE_DNS_NAME"
	envClusterName    = "CLUSTER_POD_CLUSTER_NAME"
	envDockerPort     = "CLUSTER_POD_DOCKER_PORT"
	envAPIServerPort  = "CLUSTER_POD_API_SERVER_PORT"

	// kindClusterName is the kind cluster's name, which the labs load
	// images into with `kind load` and `kmcp build --kind-load-cluster`.
	kindClusterName = "session"

	// dockerPort is the port Docker listens on with TLS verified.
	dockerPort = 2376
	// apiServerPort is the port the kind cluster's API server listens on.
	apiServerPort = 6443

	// certsMountPath is where the cluster pod's own Secret is mounted,
	// read-only, holding the keys below.
	certsMountPath = "/etc/cluster-pod/certs"

	// The keys of the Secret a cluster pod mounts: the Docker CA's
	// certificate, Docker's server certificate and key, and the kind
	// cluster's CA certificate and key, all PEM.
	secretKeyDockerCACert     = "docker-ca.pem"
	secretKeyDockerServerCert = "docker-server-cert.pem"
	secretKeyDockerServerKey  = "docker-server-key.pem"
	secretKeyKindCACert       = "kind-ca.crt"
	secretKeyKindCAKey        = "kind-ca.key"

	// dockerDataRoot is where the cluster pod's emptyDir is mounted, the
	// data root Docker keeps its images and containers in.
	dockerDataRoot = "/var/lib/docker"

	// readyMarker is the file the image writes once its kind cluster is
	// created and installed, which the readiness probe checks.
	readyMarker = "/run/cluster-pod/ready"
)
