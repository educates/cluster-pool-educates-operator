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
#   ready   the pod becomes ready, and from another pod, given a client
#           Secret shaped as a claim's, docker version over TLS and kubectl
#           get nodes work

set -euo pipefail
. "$(dirname "$0")/lib.sh"

ALL_CASES=(ready)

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
    while kc get secret "$current_pod-certs" "$current_pod-client" > /dev/null 2>&1; do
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
