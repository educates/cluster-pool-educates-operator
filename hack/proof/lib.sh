# What the proof's scripts share. Sourced, never run.

if [ "${BASH_VERSINFO[0]}" -lt 5 ]; then
    echo "The proof's scripts need bash 5 or later, as Homebrew's on macOS." >&2
    exit 1
fi

PROOF_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

# The Educates local cluster, by its kube context, whichever is current.
CONTEXT=${CONTEXT:-kind-educates}

# The namespace of the hand-made cluster pods, and the image they run.
NAMESPACE=${NAMESPACE:-cluster-pool-proof}
IMAGE=${IMAGE:-localhost:5001/cluster-pool/kagent-cluster-pod:draft}

# Where the certificates and keys of each cluster pod are minted, and where
# measurements are written. Git ignores both.
CERTS_ROOT=$PROOF_DIR/.certs
RESULTS_ROOT=$PROOF_DIR/.results

# The kind cluster's name, and the cluster pod's ports.
CLUSTER_NAME=session
DOCKER_PORT=2376
API_SERVER_PORT=6443

# The label that selects a cluster pod, and its Service, by its name.
POD_LABEL=clusterpool.operators.educates.dev/cluster-pod

kc() {
    kubectl --context "$CONTEXT" "$@"
}

now() {
    printf '%s\n' "$EPOCHREALTIME"
}

log() {
    printf '%s %s\n' "$(date +%H:%M:%S)" "$*"
}

die() {
    printf '%s\n' "$*" >&2
    exit 1
}

# The DNS name of a cluster pod's Service.
service_dns_name() {
    printf '%s.%s.svc.cluster.local\n' "$1" "$NAMESPACE"
}
