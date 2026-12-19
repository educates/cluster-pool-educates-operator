# What the by-hand cluster pod scripts share. Sourced, never run.

if [ "${BASH_VERSINFO[0]}" -lt 5 ]; then
    echo "These scripts need bash 5 or later, as Homebrew's on macOS." >&2
    exit 1
fi

TOOLS_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

# The cluster the pods run on, by its kube context, which every kubectl
# command names. There is no default, so that a script never acts on
# whichever context happens to be current.
CONTEXT=${CONTEXT:?must name the kube context of the cluster to run cluster pods on}

# The namespace of the cluster pods, labelled privileged for Pod Security,
# and the image they run, by default the local build of the base cluster pod
# image of the newest Kubernetes version its versions file lists.
NAMESPACE=${NAMESPACE:-cluster-pod-check}
if [ -z "${IMAGE:-}" ]; then
    newest_version=$("$TOOLS_DIR/../../images/base-cluster-pod/kubernetes-versions.sh" | tail -n 1)
    IMAGE=localhost:5001/cluster-pool/base-cluster-pod-kubernetes-${newest_version//./-}:latest
fi

# What the operator gives every cluster pod: the kind cluster's name and the
# Docker and API server ports.
CLUSTER_NAME=${CLUSTER_NAME:-session}
DOCKER_PORT=${DOCKER_PORT:-2376}
API_SERVER_PORT=${API_SERVER_PORT:-6443}

# Where the certificates and keys of each cluster pod are minted, and where
# timelines are written. Git ignores both.
CERTS_ROOT=$TOOLS_DIR/.certs
RESULTS_ROOT=$TOOLS_DIR/.results

# The label that selects a cluster pod, and its Service, by its name.
POD_LABEL=clusterpool.operators.educates.dev/cluster-pod

kc() {
    kubectl --context "$CONTEXT" --namespace "$NAMESPACE" "$@"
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
