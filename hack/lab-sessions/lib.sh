# What the session scripts share. Sourced, never run.

if [ "${BASH_VERSINFO[0]}" -lt 5 ]; then
    echo "The session scripts need bash 5 or later, as Homebrew's on macOS." >&2
    exit 1
fi

SESSIONS_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

# The kube context of the Educates cluster the sessions run on. Every
# kubectl command names it, and none changes the current context.
if [ -z "${CONTEXT:-}" ]; then
    echo "CONTEXT must name the kube context of the Educates cluster, as kind-educates-cluster-pool." >&2
    exit 1
fi

# The namespace of the cluster pods, the chart's unless it names another.
NAMESPACE=${NAMESPACE:-cluster-pool-pods}

# Where each session's timelines and measurements are written. Git ignores
# it.
RESULTS_ROOT=$SESSIONS_DIR/.results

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

# Where a session's cluster claim is, as one line: its phase, the reason
# of its Bound condition and its cluster pod, each - while it has none, and
# its UID. Prints nothing when the session has no claim.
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
