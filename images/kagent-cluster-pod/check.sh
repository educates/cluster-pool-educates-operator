#!/usr/bin/env bash

# Checks the kagent cluster pod image by running it as a cluster pod, with
# hack/cluster-pod/, at the kagent pool's sizes, and with every connection out
# of the pod refused by a NetworkPolicy, so that the pod can install only
# from what is in the image. Prints PASS or FAIL for each check, deletes the
# pod once checked, unless KEEP=1, and exits with an error when any failed.
#
#   CONTEXT=<kube context> ./check.sh
#
# The checks:
#
#   - the pod becomes ready within the kagent pool's startup timeout, and
#     its time to ready, split by the image's phases, is printed
#   - kagent and Agent Substrate run: every Deployment, DaemonSet and
#     StatefulSet of theirs is ready, kagent-controller and atelet among them
#   - the kind cluster's kubelet pulled no image
#   - the pod reached nothing outside it, while another pod could
#
# It takes hack/cluster-pod/'s variables, CONTEXT, NAMESPACE, IMAGE, the
# sizing and TIMEOUT among them, with the kagent pool's defaults below, and
# STARTUP_TIMEOUT, the kagent pool's startup timeout in seconds.

set -euo pipefail

CHECK_DIR=$(cd "$(dirname "$0")" && pwd)
RUNNER_DIR=$(cd "$CHECK_DIR/../../hack/cluster-pod" && pwd)

# The kagent pool's cluster pods, as the checkpoint sized them.
export IMAGE=${IMAGE:-localhost:5001/cluster-pool/kagent-cluster-pod:latest}
export CPU_REQUEST=${CPU_REQUEST:-1}
export CPU_LIMIT=${CPU_LIMIT:-4}
export MEMORY_REQUEST=${MEMORY_REQUEST:-3328Mi}
export MEMORY_LIMIT=${MEMORY_LIMIT:-6Gi}
export STORAGE_LIMIT=${STORAGE_LIMIT:-12Gi}
STARTUP_TIMEOUT=${STARTUP_TIMEOUT:-300}
export TIMEOUT=${TIMEOUT:-$STARTUP_TIMEOUT}

. "$RUNNER_DIR/lib.sh"
export CONTEXT NAMESPACE

POD=kagent-check
NO_EGRESS_POLICY=$POD-no-egress

# A URL outside the cluster that answers any client, here with 401.
OUTSIDE_URL=https://ghcr.io/v2/

# What the pod is given as a kagent pool's own variables: a provider key,
# which kagent install requires and keeps in a Secret, and the model and
# gateway a Site's labs use.
MODEL_KEY=cluster-pool-kagent-check-key
MODEL_NAME=workshop-model
MODEL_URL=http://llm-gateway.cluster-pool-kagent-check.test/v1

failures=0
work=

pass() {
    log "PASS $*"
}

fail() {
    log "FAIL $*"
    failures=$((failures + 1))
}

runner() {
    "$RUNNER_DIR/cluster-pod.sh" "$@"
}

in_client() {
    kc exec "$POD-client" -- "$@"
}

in_pod() {
    kc exec "$POD" -- "$@"
}

cleanup() {
    if [ "${KEEP:-}" != 1 ]; then
        runner delete "$POD" > /dev/null 2>&1 || :
        kc delete networkpolicy "$NO_EGRESS_POLICY" --ignore-not-found > /dev/null 2>&1 || :
    fi
    [ -z "$work" ] || rm -rf "$work"
}
trap cleanup EXIT

# Deletes what an earlier run left, its certificates included.
kc delete pod "$POD" --ignore-not-found --wait=true > /dev/null 2>&1 || :
while [ -n "$(kc get --ignore-not-found --output name \
        "secret/$POD-certs" "secret/$POD-client" "secret/$POD-env" "service/$POD" \
        "networkpolicy/$NO_EGRESS_POLICY" 2> /dev/null)" ]; do
    kc delete networkpolicy "$NO_EGRESS_POLICY" --ignore-not-found > /dev/null 2>&1 || :
    sleep 1
done
rm -rf "${CERTS_ROOT:?}/$POD"

work=$(mktemp -d)
cat > "$work/pool.env" <<EOF
OPENAI_API_KEY=$MODEL_KEY
KAGENT_VALUES={"providers":{"default":"openAI","openAI":{"provider":"OpenAI","model":"$MODEL_NAME","config":{"baseUrl":"$MODEL_URL"}}}}
EOF

# Refuses every connection out of the pod from its start, so that a pull or
# a chart fetch from outside fails the install rather than passing unseen.
kubectl --context "$CONTEXT" apply --filename - > /dev/null <<EOF
apiVersion: v1
kind: Namespace
metadata:
  name: $NAMESPACE
  labels:
    pod-security.kubernetes.io/enforce: privileged
EOF
kc apply --filename - > /dev/null <<EOF
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: $NO_EGRESS_POLICY
spec:
  podSelector:
    matchLabels:
      $POD_LABEL: $POD
  policyTypes:
  - Egress
EOF

log "Checking $IMAGE as $POD in $NAMESPACE, every connection out of it refused."
ENV_FILE=$work/pool.env runner create "$POD"
uid=$(kc get pod "$POD" --output jsonpath='{.metadata.uid}')
kc patch networkpolicy "$NO_EGRESS_POLICY" --type merge --patch \
    "{\"metadata\":{\"ownerReferences\":[{\"apiVersion\":\"v1\",\"kind\":\"Pod\",\"name\":\"$POD\",\"uid\":\"$uid\"}]}}" \
    > /dev/null

if ! runner wait "$POD"; then
    fail "the pod becomes ready within $STARTUP_TIMEOUT s: its termination message: $(kc get pod "$POD" \
        --output jsonpath='{.status.containerStatuses[0].state.terminated.message}' 2> /dev/null); the end of its log:"
    kc logs "$POD" --tail 30 2>&1 | sed 's/^/    /'
    exit 1
fi
ready_seconds=$(jq -r '
    def secs: sub("\\.[0-9]+"; "") | fromdateiso8601;
    (.status.conditions[] | select(.type == "Ready") | .lastTransitionTime | secs) - (.metadata.creationTimestamp | secs)
' "$RESULTS_ROOT/$POD/pod.json")
if [ "$ready_seconds" -le "$STARTUP_TIMEOUT" ]; then
    pass "the pod becomes ready within the startup timeout: $ready_seconds s of $STARTUP_TIMEOUT s from its creation"
else
    fail "the pod becomes ready within the startup timeout: $ready_seconds s of $STARTUP_TIMEOUT s from its creation"
fi
runner client "$POD"

# Every workload of kagent and Agent Substrate is ready, kagent's controller
# and Substrate's node agent among them.
workloads=$(in_client kubectl get deployments,daemonsets,statefulsets --all-namespaces --output json | jq -r '
    [.items[]
     | select(.metadata.namespace | IN("kagent", "ate-system", "podcertificate-controller-system"))
     | {name: "\(.metadata.namespace)/\(.kind | ascii_downcase)/\(.metadata.name)",
        want: (if .kind == "DaemonSet" then .status.desiredNumberScheduled else .spec.replicas end),
        ready: (if .kind == "DaemonSet" then .status.numberReady else (.status.readyReplicas // 0) end)}]
    | (map(select(.want > 0 and .ready == .want)) | length) as $ready
    | "\($ready) \(length) \(map(.name) | join(" ")) | \(map("\(.name) \(.ready)/\(.want)") | join(", "))"
' 2>&1) || :
read -r ready_count total_count names <<< "${workloads%% | *}"
if [ "${total_count:-0}" -gt 0 ] && [ "$ready_count" = "$total_count" ] \
        && [[ " $names " == *" kagent/deployment/kagent-controller "* ]] \
        && [[ " $names " == *" ate-system/daemonset/atelet "* ]]; then
    pass "kagent and Agent Substrate run: ${workloads#* | }"
else
    fail "kagent and Agent Substrate run: ${workloads#* | }"
fi

pulled=$(in_client kubectl get events --all-namespaces --field-selector reason=Pulling --output json \
    | jq -r '.items[] | "\(.involvedObject.namespace)/\(.involvedObject.name): \(.message)"' 2>&1) || :
if [ -z "$pulled" ]; then
    pass "the kind cluster's kubelet pulled no image"
else
    fail "the kind cluster's kubelet pulled no image: $(paste -sd '|' - <<< "$pulled")"
fi

outside_from_pod=$(in_pod curl -sS -m 5 -o /dev/null -w '%{http_code}' "$OUTSIDE_URL" 2>&1) || :
outside_from_client=$(in_client curl -sS -m 10 -o /dev/null -w '%{http_code}' "$OUTSIDE_URL" 2>&1) || :
if ! [[ "$outside_from_pod" =~ ^[1-5][0-9][0-9]$ ]] && [[ "$outside_from_client" =~ ^[1-5][0-9][0-9]$ ]]; then
    pass "the pod reached nothing outside it: $OUTSIDE_URL from the pod: $outside_from_pod; from another pod: HTTP $outside_from_client"
else
    fail "the pod reached nothing outside it: $OUTSIDE_URL from the pod: $outside_from_pod; from another pod: $outside_from_client"
fi

if [ "$failures" -gt 0 ]; then
    die "$failures checks failed."
fi
log "Every check passed."
