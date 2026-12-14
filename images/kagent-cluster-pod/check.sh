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
#   - kagent's and Substrate's releases are of the charts' pinned versions,
#     installed by Helm v4.3.3 and the kagent CLI v1.0.2
#   - the pod's Docker holds the images the labs run or build from in it,
#     and the kind node every image the labs' cluster runs, kmcp's included
#   - the kind cluster is created as the labs' kind-config.yaml asks
#   - Substrate's node agent pulls A03's skills from kind-registry:5000
#   - kagent took the model, its gateway and its key from the pool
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

# What the kagent labs need of their cluster, from what they set and pull
# today. Docker's images: the kind node, kmcp's Python template, which B01
# and B02 build with, and A03's registry. The kind node's: kagent's,
# Substrate's and kmcp's, by digest where a chart pins one, as the kubelet
# looks them up.
LAB_DOCKER_IMAGES=(
    docker.io/kindest/node:v1.35.0
    docker.io/library/python:3.12-slim
    ghcr.io/astral-sh/uv:latest
    docker.io/library/registry:2
)
LAB_NODE_IMAGES=(
    ghcr.io/kagent-dev/kagent/controller:1.0.2
    ghcr.io/kagent-dev/kagent/ui:1.0.2
    ghcr.io/kagent-dev/kagent/tools:0.3.0
    docker.io/library/postgres@sha256:9a8afca54e7861fd90fab5fdf4c42477a6b1cb7d293595148e674e0a3181de15
    ghcr.io/kagent-dev/substrate/ateapi:v1.0.0
    ghcr.io/kagent-dev/substrate/atecontroller:v1.0.0
    ghcr.io/kagent-dev/substrate/ate-idp-server:v1.0.0
    ghcr.io/kagent-dev/substrate/kubernetes-secrets:v1.0.0
    ghcr.io/kagent-dev/substrate/objectstore-plugin:v1.0.0
    ghcr.io/kagent-dev/substrate/atelet:v1.0.0
    ghcr.io/kagent-dev/substrate/podcertcontroller:v1.0.0
    ghcr.io/kagent-dev/substrate/ateworker-gvisor:v1.0.0
    cr.agentgateway.dev/agentgateway@sha256:60216aafb03d37f94e952ff3d51d2f630a65b10ecaebdc0a864882f92610c45b
    docker.io/rustfs/rustfs@sha256:9ca9559533b537d10482fe923288b676ad08f92a7069d9a17327fbae3cab688b
    docker.io/amazon/aws-cli@sha256:c8156a0e74e13929a42d7e60f0d4e14e7d28d980cd21822505d4bff80e5460c1
    ghcr.io/kagent-dev/kmcp/controller:0.4.0
    ghcr.io/agentgateway/agentgateway:0.9.0-musl
)
# The Helm releases kagent install makes, each with its chart at the version
# the kagent CLI v1.0.2 names, sorted as the check lists them.
EXPECTED_RELEASES="kagent-crds=kagent-crds-1.0.2 kagent=kagent-1.0.2 substrate-atelet=substrate-atelet-1.0.0 substrate-crds=substrate-crds-1.0.0 substrate-podcert=substrate-podcert-1.0.0 substrate=substrate-1.0.0"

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

outside_from_pod=$(in_pod sh -c "curl -sS -m 5 -o /dev/null -w '%{http_code}' $OUTSIDE_URL 2>&1 || :" | paste -sd ' ' -)
outside_from_client=$(in_client sh -c "curl -sS -m 10 -o /dev/null -w '%{http_code}' $OUTSIDE_URL 2>&1 || :" | paste -sd ' ' -)
if ! [[ "$outside_from_pod" =~ ^[1-5][0-9][0-9]$ ]] && [[ "$outside_from_client" =~ ^[1-5][0-9][0-9]$ ]]; then
    pass "the pod reached nothing outside it: $OUTSIDE_URL from the pod: $outside_from_pod; from another pod: HTTP $outside_from_client"
else
    fail "the pod reached nothing outside it: $OUTSIDE_URL from the pod: $outside_from_pod; from another pod: $outside_from_client"
fi

releases=$(in_pod helm list --all-namespaces --output json | jq -r 'map("\(.name)=\(.chart)") | sort | join(" ")' 2>&1) || :
tools=$(in_pod sh -c 'echo "helm $(helm version --template "{{.Version}}"), kagent $(kagent version | jq -r .kagent_version)"' 2>&1) || :
if [ "$releases" = "$EXPECTED_RELEASES" ] && [ "$tools" = "helm v4.3.3, kagent 1.0.2" ]; then
    pass "kagent's and Substrate's releases are of the pinned charts: $releases; installed with $tools"
else
    fail "kagent's and Substrate's releases are of the pinned charts: $releases; installed with $tools"
fi

missing=
for image in "${LAB_DOCKER_IMAGES[@]}"; do
    in_client docker image inspect "$image" > /dev/null 2>&1 || missing+=" $image"
done
if [ -z "$missing" ]; then
    pass "the pod's Docker holds the labs' images: ${LAB_DOCKER_IMAGES[*]}"
else
    fail "the pod's Docker holds the labs' images, missing:$missing"
fi

missing=$(in_pod sh -c '
    node=$1; shift
    for image in "$@"; do
        docker exec "$node" crictl inspecti "$image" > /dev/null 2>&1 || printf " %s" "$image"
    done
' sh "$CLUSTER_NAME-control-plane" "${LAB_NODE_IMAGES[@]}" 2>&1) || :
if [ -z "$missing" ]; then
    pass "the kind node finds the ${#LAB_NODE_IMAGES[@]} images the labs' cluster runs"
else
    fail "the kind node finds the ${#LAB_NODE_IMAGES[@]} images the labs' cluster runs, missing:$missing"
fi

# The labs' kind-config.yaml: containerd reads registry hosts from
# /etc/containerd/certs.d, the API server runs three feature gates and serves
# certificates.k8s.io/v1beta1 but no alpha API, and the node is Kubernetes
# 1.35, from kindest/node:v1.35.0.
cluster=$(
    in_pod docker exec "$CLUSTER_NAME-control-plane" \
        grep -c 'config_path = "/etc/containerd/certs.d"' /etc/containerd/config.toml 2> /dev/null \
        | sed 's/^/config_path lines: /' || :
    in_client kubectl get pods --namespace kube-system --selector component=kube-apiserver --output json \
        | jq -r '.items[0].spec.containers[0].command[] | select(startswith("--feature-gates=") or startswith("--runtime-config="))' || :
    in_client kubectl get nodes --output jsonpath='{.items[0].status.nodeInfo.kubeletVersion}{"\n"}' || :
)
gates=$(sed -n 's/^--feature-gates=//p' <<< "$cluster" | tr ',' '\n' | sort | paste -sd ',' -)
runtime=$(sed -n 's/^--runtime-config=//p' <<< "$cluster" | tr ',' '\n' | sort | paste -sd ',' -)
if grep -qx 'config_path lines: 1' <<< "$cluster" \
        && [ "$gates" = "ClusterTrustBundle=true,ClusterTrustBundleProjection=true,PodCertificateRequest=true" ] \
        && [ "$runtime" = "api/alpha=false,certificates.k8s.io/v1beta1=true" ] \
        && grep -qx 'v1.35.0' <<< "$cluster"; then
    pass "the kind cluster is created as the labs' kind-config.yaml asks: $(paste -sd '|' - <<< "$cluster")"
else
    fail "the kind cluster is created as the labs' kind-config.yaml asks: $(paste -sd '|' - <<< "$cluster")"
fi

atelet_args=$(in_client kubectl get daemonset atelet --namespace ate-system --output json \
    | jq -r '[.spec.template.spec.containers[].args[]?] | map(select(startswith("--localhost-registry-replacement"))) | join(" ")' 2>&1) || :
if [ "$atelet_args" = "--localhost-registry-replacement=kind-registry:5000" ]; then
    pass "Substrate's node agent pulls A03's skills from kind-registry:5000: $atelet_args"
else
    fail "Substrate's node agent pulls A03's skills from kind-registry:5000: ${atelet_args:-no such argument}"
fi

model=$(in_client kubectl get modelconfig default-model-config --namespace kagent --output json \
    | jq -r '"\(.spec.model) \(.spec.openAI.baseUrl)"' 2>&1) || :
key=$(in_client kubectl get secret kagent-openai --namespace kagent --output json \
    | jq -r '.data.OPENAI_API_KEY | @base64d' 2>&1) || :
if [ "$model" = "$MODEL_NAME $MODEL_URL" ] && [ "$key" = "$MODEL_KEY" ]; then
    pass "kagent took the model, its gateway and its key from the pool: $model, the key in kagent-openai"
else
    fail "kagent took the model, its gateway and its key from the pool: $model; the key in kagent-openai matches: $([ "$key" = "$MODEL_KEY" ] && echo yes || echo no)"
fi

if [ "$failures" -gt 0 ]; then
    die "$failures checks failed."
fi
log "Every check passed."
