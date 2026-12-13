#!/usr/bin/env bash

# Binds a session to a ready cluster pod by hand, as the operator will once
# the session's claim is bound and its cluster pod is ready. It writes the
# Secret <session>-cluster into the session's workshop namespace, holding a
# kubeconfig for the kind cluster with the cluster-admin certificate, the
# Docker client's ca.pem, cert.pem and key.pem, and DOCKER_HOST, owned by
# the WorkshopSession so that it goes with the session. And it changes the
# cluster pod's NetworkPolicy to admit the session's workshop pod, and
# nothing else, on Docker's port and the API server's.
#
#   bind-session.sh <cluster pod> <session>
#   bind-session.sh <cluster pod> --next <workshop environment>
#
# With --next, it waits for the environment's next new session and binds
# it at once, as a claim made with the session would be bound, and records
# when it saw the session and when the Secret was written.

set -euo pipefail
. "$(dirname "$0")/lib.sh"

usage() {
    die "Usage: bind-session.sh <cluster pod> <session> | bind-session.sh <cluster pod> --next <workshop environment>"
}

b64() {
    base64 < "$1" | tr -d '\n'
}

bind() {
    local pod=$1 session=$2 dir=$CERTS_ROOT/$1 dns session_json workshop_namespace uid kubeconfig
    dns=$(service_dns_name "$pod")
    [ "$(kc get pod "$pod" --namespace "$NAMESPACE" \
        --output jsonpath='{.status.conditions[?(@.type=="Ready")].status}')" = True ] \
        || die "The cluster pod $pod isn't ready."
    session_json=$(kc get workshopsession "$session" --output json)
    workshop_namespace=$(jq -r .spec.environment.name <<< "$session_json")
    uid=$(jq -r .metadata.uid <<< "$session_json")

    kubeconfig=$(umask 077 && mktemp "$dir/kubeconfig.XXXXXX")
    cat > "$kubeconfig" <<EOF
apiVersion: v1
kind: Config
clusters:
- name: kind-$CLUSTER_NAME
  cluster:
    server: https://$dns:$API_SERVER_PORT
    certificate-authority-data: $(b64 "$dir/kind-ca-cert.pem")
users:
- name: kind-$CLUSTER_NAME-admin
  user:
    client-certificate-data: $(b64 "$dir/admin-cert.pem")
    client-key-data: $(b64 "$dir/admin-key.pem")
contexts:
- name: kind-$CLUSTER_NAME
  context:
    cluster: kind-$CLUSTER_NAME
    user: kind-$CLUSTER_NAME-admin
current-context: kind-$CLUSTER_NAME
EOF
    kc create secret generic "$session-cluster" --namespace "$workshop_namespace" \
        --from-file=kubeconfig="$kubeconfig" \
        --from-file=ca.pem="$dir/docker-ca-cert.pem" \
        --from-file=cert.pem="$dir/docker-client-cert.pem" \
        --from-file=key.pem="$dir/docker-client-key.pem" \
        --from-literal=DOCKER_HOST="tcp://$dns:$DOCKER_PORT" \
        --dry-run=client --output json \
        | jq --arg session "$session" --arg uid "$uid" --arg pod "$pod" --arg label "$POD_LABEL" '
            .metadata.labels = {($label): $pod}
            | .metadata.ownerReferences = [{apiVersion: "training.educates.dev/v1beta1",
                kind: "WorkshopSession", name: $session, uid: $uid}]' \
        | kc create --filename - > /dev/null
    rm -f "$kubeconfig"

    kc apply --filename - > /dev/null <<EOF
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: $pod
  namespace: $NAMESPACE
  labels:
    $POD_LABEL: $pod
spec:
  podSelector:
    matchLabels:
      $POD_LABEL: $pod
  policyTypes:
  - Ingress
  ingress:
  - from:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: $workshop_namespace
      podSelector:
        matchLabels:
          training.educates.dev/session.name: $session
    ports:
    - port: $DOCKER_PORT
      protocol: TCP
    - port: $API_SERVER_PORT
      protocol: TCP
EOF
    kc label pod "$pod" --namespace "$NAMESPACE" --overwrite \
        "clusterpool.operators.educates.dev/claim-namespace=$workshop_namespace" \
        "clusterpool.operators.educates.dev/claim-name=$session" > /dev/null
    log "Bound the session $session to $pod: the Secret $session-cluster in $workshop_namespace."
}

next() {
    local pod=$1 environment=$2 selector known session out
    selector=training.educates.dev/environment.name=$environment
    known=" $(kc get workshopsessions --selector "$selector" --output jsonpath='{.items[*].metadata.name}') "
    log "Waiting for the next session of $environment."
    while :; do
        for session in $(kc get workshopsessions --selector "$selector" --output jsonpath='{.items[*].metadata.name}'); do
            case "$known" in *" $session "*) continue ;; esac
            out=$RESULTS_ROOT/$session
            mkdir -p "$out"
            now > "$out/session-seen"
            bind "$pod" "$session"
            now > "$out/secret-written"
            echo "$pod" > "$out/cluster-pod"
            return
        done
        sleep 0.25
    done
}

case "$#:${2:-}" in
    2:--next) usage ;;
    2:*) bind "$1" "$2" ;;
    3:--next) next "$1" "$3" ;;
    *) usage ;;
esac
