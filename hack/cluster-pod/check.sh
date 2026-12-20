#!/usr/bin/env bash

# Checks that a cluster pod image keeps the cluster pod image contract
# (docs/cluster-pod-image-contract.md). Each case runs the image as a pod
# with cluster-pod.sh, one pod at a time, checks it, and deletes it; KEEP=1
# leaves the last pod for a look. Prints PASS or FAIL for each check, and
# exits with an error when any failed.
#
#   check.sh [<case>...]   runs the cases named, or all of them
#
# The cases:
#
#   ready   the pod becomes ready; from another pod, given a client Secret
#           shaped as a claim's, docker version over TLS and kubectl get
#           nodes work, and Docker refuses clients the given CA didn't
#           sign; the kubelet counts the kind node's memory in the pod's;
#           and at the pod's memory limit the kernel kills the process at
#           fault, not the pod
#   hooks   the install hooks run in order before the ready marker, with
#           the pod's arguments, environment and the kind cluster's
#           kubeconfig
#   hook-fails
#           a failing install hook ends the container with an error, the
#           pod never ready, and the termination message names the hook
#   cluster-fails
#           a failure creating the kind cluster, from a kind CA key that
#           isn't its certificate's, does the same

set -euo pipefail
. "$(dirname "$0")/lib.sh"

ALL_CASES=(ready hooks hook-fails cluster-fails)

failures=0
current_pod=

pass() {
    log "PASS $*"
}

fail() {
    log "FAIL $*"
    failures=$((failures + 1))
}

runner() {
    "$TOOLS_DIR/cluster-pod.sh" "$@"
}

in_client() {
    kc exec "$current_pod-client" -- "$@"
}

# Starts a case on a fresh pod: deletes what an earlier run of it left, its
# certificates included.
begin() {
    current_pod=$1
    log "Case ${current_pod#check-}."
    kc delete pod "$current_pod" --ignore-not-found --wait=true > /dev/null 2>&1 || :
    while [ -n "$(kc get --ignore-not-found --output name \
            "secret/$current_pod-certs" "secret/$current_pod-client" "secret/$current_pod-env" \
            "configmap/$current_pod-hooks" "service/$current_pod" 2> /dev/null)" ]; do
        sleep 1
    done
    rm -rf "${CERTS_ROOT:?}/$current_pod"
}

end() {
    if [ "${KEEP:-}" != 1 ] && [ -n "$current_pod" ]; then
        runner delete "$current_pod" > /dev/null
    fi
    current_pod=
}
trap end EXIT

case_ready() {
    local out
    begin check-ready
    runner create "$current_pod"
    if ! runner wait "$current_pod"; then
        fail "the pod becomes ready"
        end
        return
    fi
    pass "the pod becomes ready"
    runner client "$current_pod"

    if out=$(in_client docker version --format '{{.Server.Version}}' 2>&1); then
        pass "docker version over TLS from another pod: server $out"
    else
        fail "docker version over TLS from another pod: $out"
    fi

    if out=$(in_client kubectl get nodes --no-headers 2>&1) \
            && grep -Eq "^$CLUSTER_NAME-control-plane +Ready " <<< "$out"; then
        pass "kubectl get nodes from another pod: $out"
    else
        fail "kubectl get nodes from another pod: $out"
    fi

    check_refuses_strangers
    check_counts_kind_node
    check_survives_out_of_memory
    end
}

# At the pod's memory limit the kernel kills the process at fault, not the
# whole container. A container of the pod's Docker reads /dev/zero into
# memory, with no limit of its own and the highest out-of-memory score, as a
# BestEffort pod of the kind cluster has. It runs from the kind node image
# the pod names in CLUSTER_POD_KIND_NODE_IMAGE, the one its Docker holds
# whatever the image. It must end OOMKilled while the pod stays ready, never
# restarted, and the kind cluster keeps answering. The kernel may also kill
# kubectl exec's own processes, which run with the pod's score, so each step
# inside the pod is retried. While the pod is short of memory, the kind
# node's containerd can be too slow to answer its kubelet, which then
# reports the node NotReady, its container runtime down, until its next
# status update, so a kind node that isn't Ready is read again for up to
# 20 s, and the check says how long it took to be Ready.
check_survives_out_of_memory() {
    local node_container=$CLUSTER_NAME-control-plane container_id node_image scope hog= events status out i
    local node_read_start node_ready=false node_reread=false
    container_id=$(kc get pod "$current_pod" --output jsonpath='{.status.containerStatuses[0].containerID}')
    container_id=${container_id#*://}
    node_image=$(kc exec "$current_pod" -- printenv CLUSTER_POD_KIND_NODE_IMAGE) || node_image=
    kc exec "$current_pod" -- docker run --detach --name memory-hog --oom-score-adj 1000 \
        --entrypoint tail "$node_image" /dev/zero > /dev/null 2>&1 || :
    for i in $(seq 60); do
        hog=$(kc exec "$current_pod" -- \
            docker inspect --format '{{.State.Status}} OOMKilled={{.State.OOMKilled}}' memory-hog 2> /dev/null) || hog=
        [ "$hog" != "exited OOMKilled=true" ] || break
        sleep 2
    done
    status=$(kc get pod "$current_pod" --output json | jq -r '[
        .status.phase,
        "ready=" + ([.status.conditions[]? | select(.type == "Ready") | .status][0] // "none"),
        "restarts=" + (.status.containerStatuses[0].restartCount | tostring),
        (.status.containerStatuses[0].state | keys[0]
            + (if .terminated then " " + .terminated.reason else "" end))
    ] | join(" ")')
    events=
    for i in 1 2 3; do
        events=$(kc exec "$current_pod" -- sh -c "
            scope=\$(find /sys/fs/cgroup -maxdepth 6 -type d -name 'cri-containerd-$container_id.scope' | head -n 1)
            printf 'oom_group=%s ' \"\$(cat \$scope/memory.oom.group)\"
            grep -E '^oom_(group_)?kill ' \$scope/memory.events | paste -sd ' ' -
            printf 'kind node %s' \"\$(docker inspect --format '{{.State.Status}}' $node_container)\"
        " 2> /dev/null | paste -sd ' ' -) && break
        sleep 2
    done
    node_read_start=$SECONDS
    while :; do
        out=$(in_client kubectl get nodes --no-headers 2>&1) || :
        if grep -Eq "^$node_container +Ready " <<< "$out"; then
            node_ready=true
            break
        fi
        [ $((SECONDS - node_read_start)) -lt 20 ] || break
        sleep 2
        node_reread=true
    done
    if [ "$node_reread" = true ]; then
        out="$out, after $((SECONDS - node_read_start)) s"
    fi
    if [ "$hog" = "exited OOMKilled=true" ] && [ "$status" = "Running ready=True restarts=0 running" ] \
            && grep -Eq 'oom_kill [1-9][0-9]* oom_group_kill 0 kind node running' <<< "$events" \
            && [ "$node_ready" = true ]; then
        pass "at its memory limit the pod loses the process at fault alone: hog $hog, from $node_image; pod $status; $events; $out"
    else
        fail "at its memory limit the pod loses the process at fault alone: hog ${hog:-gone}, from ${node_image:-no CLUSTER_POD_KIND_NODE_IMAGE}; pod $status; ${events:-no cgroup events}; $out"
    fi
}

# Bytes from a size as docker stats prints it, such as 612.4MiB.
to_bytes() {
    awk '{
        value = $1; unit = $1
        sub(/[A-Za-z]+$/, "", value); sub(/^[0-9.]+/, "", unit)
        m["B"] = 1; m["KiB"] = 1024; m["MiB"] = 1024 ^ 2; m["GiB"] = 1024 ^ 3; m["TiB"] = 1024 ^ 4
        m["kB"] = 1000; m["MB"] = 1000 ^ 2; m["GB"] = 1000 ^ 3
        printf "%d\n", value * m[unit]
    }' <<< "$1"
}

# The kind node's memory counts in the cluster pod's: its processes are in a
# cgroup under the pod container's own, which the kubelet names after the
# container's ID, and the kubelet's working set for the pod is at least what
# Docker in the pod reports for the kind node. The kubelet refreshes its
# stats every few seconds, so the second is sampled until it holds, for up
# to a minute.
check_counts_kind_node() {
    local node_container=$CLUSTER_NAME-control-plane container_id cgroup node usage pod_set i
    container_id=$(kc get pod "$current_pod" --output jsonpath='{.status.containerStatuses[0].containerID}')
    container_id=${container_id#*://}
    cgroup=$(kc exec "$current_pod" -- sh -c \
        "cut -d: -f3- /proc/\$(docker inspect --format '{{.State.Pid}}' $node_container)/cgroup")
    if [[ "$cgroup" == *"$container_id"*/docker/* ]]; then
        pass "the kind node's processes are in the pod container's cgroup: $cgroup"
    else
        fail "the kind node's processes are in the pod container's cgroup $container_id: $cgroup"
    fi

    node=$(kc get pod "$current_pod" --output jsonpath='{.spec.nodeName}')
    for i in 1 2 3 4 5 6; do
        usage=$(kc exec "$current_pod" -- \
            docker stats --no-stream --format '{{.MemUsage}}' "$node_container" | cut -d/ -f1)
        pod_set=$(kubectl --context "$CONTEXT" get --raw "/api/v1/nodes/$node/proxy/stats/summary" \
            | jq --arg pod "$current_pod" --arg namespace "$NAMESPACE" \
                '.pods[] | select(.podRef.name == $pod and .podRef.namespace == $namespace)
                 | .memory.workingSetBytes')
        if [ "${pod_set:-0}" -ge "$(to_bytes "$usage")" ]; then
            break
        fi
        [ "$i" = 6 ] || sleep 10
    done
    if [ "${pod_set:-0}" -ge "$(to_bytes "$usage")" ]; then
        pass "the kubelet counts the kind node in the pod: working set $((pod_set / 1024 / 1024))MiB, the kind node $usage in docker stats"
    else
        fail "the kubelet counts the kind node in the pod: working set $((${pod_set:-0} / 1024 / 1024))MiB, the kind node $usage in docker stats"
    fi
}

# Docker refuses, in the TLS handshake, a client that presents a certificate
# a CA of its own signed, and one with no certificate, both trusting Docker's
# server certificate. The docker CLI presents a client certificate only when
# its issuer is among the CAs Docker asks for, so curl presents the
# stranger's. The same curl with the client Secret's certificate must get
# Docker's version, so that only a refusal of the certificate counts.
check_refuses_strangers() {
    local out
    out=$(in_client sh -c '
        set -e
        url=https://${DOCKER_HOST#tcp://}/version
        mkdir -p /tmp/stranger /tmp/no-cert
        cd /tmp/stranger
        openssl req -x509 -newkey rsa:2048 -nodes -keyout ca-key.pem -out ca.pem \
            -subj "/CN=stranger CA" -days 1 2> /dev/null
        echo extendedKeyUsage=clientAuth > client.ext
        openssl req -newkey rsa:2048 -nodes -keyout key.pem -subj "/CN=stranger" 2> /dev/null \
            | openssl x509 -req -CA ca.pem -CAkey ca-key.pem -days 1 -out cert.pem \
                -extfile client.ext 2> /dev/null
        echo "given: $(curl -sS --cacert "$DOCKER_CERT_PATH/ca.pem" --cert "$DOCKER_CERT_PATH/cert.pem" \
            --key "$DOCKER_CERT_PATH/key.pem" "$url" 2>&1 | jq -r .Version 2>&1)"
        echo "stranger: $(curl -sS --cacert "$DOCKER_CERT_PATH/ca.pem" --cert cert.pem --key key.pem \
            "$url" 2>&1 || echo "curl exit $?")"
        cp "$DOCKER_CERT_PATH/ca.pem" /tmp/no-cert/ca.pem
        echo "none: $(DOCKER_CERT_PATH=/tmp/no-cert docker version --format "{{.Server.Version}}" 2>&1 | grep -v "^$" || :)"
    ' 2>&1) || :
    if grep -Eq '^given: [0-9]+\.' <<< "$out" \
            && grep -Eq '^stranger: .*alert (unknown ca|bad certificate|certificate unknown)' <<< "$out" \
            && grep -q 'remote error: tls: certificate required' <<< "$out"; then
        pass "Docker refuses clients the given CA didn't sign: $(paste -sd '|' - <<< "$out")"
    else
        fail "Docker refuses clients the given CA didn't sign: $(paste -sd '|' - <<< "$out")"
    fi
}

# The image's install hooks run in name order once the kind cluster exists
# and before the ready marker, each given the pod's arguments and
# environment, a pool's included, and the kind cluster's kubeconfig. Two
# hooks of the check's own stand in for the image's.
case_hooks() {
    local work out expected
    begin check-hooks
    work=$(mktemp -d)
    mkdir "$work/hooks"
    cat > "$work/hooks/10-record" <<'EOF'
#!/bin/sh
set -eu
{
    printf 'args:'
    for arg in "$@"; do printf ' [%s]' "$arg"; done
    echo
    echo "env: $CHECK_GREETING"
    echo "nodes: $(kubectl get nodes --no-headers --output custom-columns=NAME:.metadata.name)"
    if [ -e /run/cluster-pod/ready ]; then echo "ready marker: present"; else echo "ready marker: absent"; fi
} >> /run/check-hook-record
EOF
    cat > "$work/hooks/20-record" <<'EOF'
#!/bin/sh
echo "then 20-record" >> /run/check-hook-record
EOF
    echo 'CHECK_GREETING=hello from the pool' > "$work/pool.env"
    HOOKS_DIR=$work/hooks ENV_FILE=$work/pool.env runner create "$current_pod" "first argument" second
    rm -rf "$work"
    if ! runner wait "$current_pod"; then
        fail "the pod with install hooks becomes ready"
        end
        return
    fi
    expected="args: [first argument] [second]
env: hello from the pool
nodes: $CLUSTER_NAME-control-plane
ready marker: absent
then 20-record"
    out=$(kc exec "$current_pod" -- cat /run/check-hook-record 2>&1) || :
    if [ "$out" = "$expected" ]; then
        pass "the install hooks ran in order with the pod's arguments, environment and kubeconfig, before the ready marker: $(paste -sd '|' - <<< "$out")"
    else
        fail "the install hooks ran in order with the pod's arguments, environment and kubeconfig, before the ready marker: $(paste -sd '|' - <<< "$out")"
    fi
    end
}

# Follows the current pod until it ends, and checks that it failed as a
# cluster pod must: the container ended with an error, the pod was never
# ready, the image's log has no ready phase, and the pod's termination
# message names the phase that failed, matching $1.
check_fails() {
    local what=$1 message_pattern=$2 deadline status phase ever_ready=no exit_code message
    deadline=$((SECONDS + ${TIMEOUT:-600}))
    while :; do
        status=$(kc get pod "$current_pod" --output json)
        phase=$(jq -r .status.phase <<< "$status")
        if [ "$(jq -r '.status.conditions[]? | select(.type == "Ready") | .status' <<< "$status")" = True ]; then
            ever_ready=yes
        fi
        case "$phase" in Failed|Succeeded) break ;; esac
        if [ "$SECONDS" -ge "$deadline" ]; then
            fail "$what: the pod is still $phase after ${TIMEOUT:-600} s"
            return
        fi
        sleep 1
    done
    exit_code=$(jq -r '.status.containerStatuses[0].state.terminated.exitCode' <<< "$status")
    message=$(jq -r '.status.containerStatuses[0].state.terminated.message // ""' <<< "$status")
    if [ "$phase" = Failed ] && [ "$exit_code" != 0 ] && [ "$ever_ready" = no ] \
            && ! kc logs "$current_pod" | grep -q 'phase ready' \
            && grep -Eq "$message_pattern" <<< "$message"; then
        pass "$what: the pod $phase, exit code $exit_code, never ready, no ready phase in its log; its termination message: $message"
    else
        fail "$what: the pod $phase, exit code $exit_code, ever ready: $ever_ready; its termination message: ${message:-none}; the end of its log: $(kc logs "$current_pod" --tail 5 2>&1 | paste -sd '|' -)"
    fi
}

# A failing install hook fails the pod, and no ready marker is written.
case_hook_fails() {
    local work
    begin check-hook-fails
    work=$(mktemp -d)
    mkdir "$work/hooks"
    cat > "$work/hooks/10-fail" <<'EOF'
#!/bin/sh
echo "This hook fails, as the check asks." >&2
exit 3
EOF
    HOOKS_DIR=$work/hooks runner create "$current_pod"
    rm -rf "$work"
    check_fails "a failing install hook fails the pod" 'install-10-fail.*exit code 3'
    end
}

# A failure creating the kind cluster fails the pod, and no ready marker is
# written. The pod is given a kind CA key that isn't its certificate's.
case_cluster_fails() {
    begin check-cluster-fails
    "$TOOLS_DIR/mint-certs.sh" "$current_pod" > /dev/null
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 \
        -out "$CERTS_ROOT/$current_pod/kind-ca-key.pem" 2> /dev/null
    runner create "$current_pod"
    check_fails "a failure creating the kind cluster fails the pod" 'create-cluster'
    end
}

cases=("$@")
[ ${#cases[@]} -gt 0 ] || cases=("${ALL_CASES[@]}")
for c in "${cases[@]}"; do
    declare -F "case_${c//-/_}" > /dev/null || die "No case $c; the cases are ${ALL_CASES[*]}."
    "case_${c//-/_}"
done

if [ "$failures" -gt 0 ]; then
    die "$failures checks failed."
fi
log "Every check passed."
