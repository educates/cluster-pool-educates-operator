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

# Where a session's cluster claim is, as one line: its phase, the reason
# of its Bound condition and its cluster pod, each - while it has none, and
# its UID. Prints nothing when the session has no claim, as when
# bind-session.sh binds it by hand.
claim_state() {
    kc get clusterclaim "$2" --namespace "$1" --output json 2> /dev/null \
        | jq -r '[.status.phase // "-",
                  ((.status.conditions // []) | map(select(.type == "Bound"))[0].reason // "-"),
                  .status.clusterPod // "-",
                  .metadata.uid] | join(" ")'
}

# A training portal's address.
portal_url() {
    kc get trainingportal "$1" --output jsonpath='{.status.educates.url}'
}

# An access token for a training portal's robot account, as a Site holds one.
# The credentials go to curl on its standard input, never on a command line.
portal_token() {
    kc get secret training-portal-robot-credentials --namespace "$1-ui" --output json \
        | jq -r '.data | map_values(@base64d)
            | "user = \"\(.["client-id"]):\(.["client-secret"])\"",
              "data = \"grant_type=password\"",
              "data-urlencode = \"username=\(.username)\"",
              "data-urlencode = \"password=\(.password)\""' \
        | curl -sk --fail --config - "$(portal_url "$1")/oauth2/token/" | jq -r .access_token
}

# Sends a GET with a bearer token, the token on curl's standard input.
portal_get() {
    printf 'header = "Authorization: Bearer %s"\n' "$1" | curl -sk --fail --config - "$2"
}
