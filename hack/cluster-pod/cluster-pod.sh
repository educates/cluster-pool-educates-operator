#!/usr/bin/env bash

# Runs a cluster pod image by hand, as the operator runs one for a pool, with
# certificates minted here, so that an image can be checked without the
# operator.
#
#   cluster-pod.sh create <cluster pod> [<arg>...]
#                                         creates the pod, its Service and the
#                                         Secret it mounts, and a client
#                                         Secret shaped as a claim's; the
#                                         arguments go to the image, as a
#                                         pool's do
#   cluster-pod.sh wait <cluster pod>     waits until it is ready, and prints
#                                         its time to ready
#   cluster-pod.sh client <cluster pod>   creates <cluster pod>-client, a pod
#                                         that mounts the client Secret as a
#                                         session does, to run docker and
#                                         kubectl against the cluster pod
#   cluster-pod.sh delete <cluster pod>   deletes it, which takes what it
#                                         owns with it
#
# create also makes the namespace, labelled privileged for Pod Security,
# where it is missing. The pod's sizing comes from CPU_REQUEST, CPU_LIMIT,
# MEMORY_REQUEST, MEMORY_LIMIT and STORAGE_LIMIT, the size limit of Docker's
# emptyDir. ENV_FILE names a file of NAME=value lines that the pod gets as
# environment variables, as a pool's, through a Secret, so that a key can
# pass without showing. HOOKS_DIR names a directory whose files the pod
# runs as its install hooks, in place of the image's own, to try a hook
# without building an image. CLIENT_IMAGE is the client pod's image, by
# default the cluster pod's, which has docker and kubectl. TIMEOUT is how
# many seconds wait allows, 600 by default.

set -euo pipefail
. "$(dirname "$0")/lib.sh"

CPU_REQUEST=${CPU_REQUEST:-500m}
CPU_LIMIT=${CPU_LIMIT:-2}
MEMORY_REQUEST=${MEMORY_REQUEST:-1Gi}
MEMORY_LIMIT=${MEMORY_LIMIT:-3Gi}
STORAGE_LIMIT=${STORAGE_LIMIT:-8Gi}
ENV_FILE=${ENV_FILE:-}
HOOKS_DIR=${HOOKS_DIR:-}
CLIENT_IMAGE=${CLIENT_IMAGE:-$IMAGE}
TIMEOUT=${TIMEOUT:-600}

# Where an image's install hooks are.
INSTALL_HOOKS_DIR=/usr/local/lib/cluster-pod/install.d

usage() {
    die "Usage: cluster-pod.sh create <cluster pod> [<arg>...] | wait|client|delete <cluster pod>"
}

ensure_namespace() {
    kubectl --context "$CONTEXT" apply --filename - > /dev/null <<EOF
apiVersion: v1
kind: Namespace
metadata:
  name: $NAMESPACE
  labels:
    pod-security.kubernetes.io/enforce: privileged
EOF
}

# Makes objects of a cluster pod owned by the pod, so that deleting the pod
# deletes them.
own() {
    local pod=$1 uid object
    shift
    uid=$(kc get pod "$pod" --output jsonpath='{.metadata.uid}')
    for object in "$@"; do
        kc patch "$object" --type merge --patch \
            "{\"metadata\":{\"ownerReferences\":[{\"apiVersion\":\"v1\",\"kind\":\"Pod\",\"name\":\"$pod\",\"uid\":\"$uid\"}]}}" \
            > /dev/null
    done
}

# The client Secret, shaped as a claim's: a kubeconfig whose server is the
# Service's DNS name on the API server port, with the kind cluster's CA and
# the admin client certificate; Docker's client ca.pem, cert.pem and key.pem;
# and DOCKER_HOST.
create_client_secret() {
    local pod=$1 dns=$2 dir=$3 kubeconfig
    kubeconfig=$(mktemp)
    KUBECONFIG=$kubeconfig kubectl config set-cluster "$CLUSTER_NAME" \
        --server="https://$dns:$API_SERVER_PORT" \
        --certificate-authority="$dir/kind-ca-cert.pem" --embed-certs > /dev/null
    KUBECONFIG=$kubeconfig kubectl config set-credentials cluster-pool-admin \
        --client-certificate="$dir/admin-cert.pem" --client-key="$dir/admin-key.pem" \
        --embed-certs > /dev/null
    KUBECONFIG=$kubeconfig kubectl config set-context "$CLUSTER_NAME" \
        --cluster="$CLUSTER_NAME" --user=cluster-pool-admin > /dev/null
    KUBECONFIG=$kubeconfig kubectl config use-context "$CLUSTER_NAME" > /dev/null
    kc create secret generic "$pod-client" \
        --from-file=kubeconfig="$kubeconfig" \
        --from-file=ca.pem="$dir/docker-ca-cert.pem" \
        --from-file=cert.pem="$dir/docker-client-cert.pem" \
        --from-file=key.pem="$dir/docker-client-key.pem" \
        --from-literal=DOCKER_HOST="tcp://$dns:$DOCKER_PORT" > /dev/null
    rm -f "$kubeconfig"
}

create() {
    local pod=$1 dns dir args owned env_from= hooks_mount= hooks_volume=
    shift
    dns=$(service_dns_name "$pod")
    dir=$CERTS_ROOT/$pod
    args=$(if [ $# -gt 0 ]; then printf '%s\n' "$@" | jq -R . | jq -s -c .; else echo '[]'; fi)

    ensure_namespace
    "$TOOLS_DIR/mint-certs.sh" "$pod"

    kc create secret generic "$pod-certs" \
        --from-file=docker-ca.pem="$dir/docker-ca-cert.pem" \
        --from-file=docker-server-cert.pem="$dir/docker-server-cert.pem" \
        --from-file=docker-server-key.pem="$dir/docker-server-key.pem" \
        --from-file=kind-ca.crt="$dir/kind-ca-cert.pem" \
        --from-file=kind-ca.key="$dir/kind-ca-key.pem" > /dev/null
    create_client_secret "$pod" "$dns" "$dir"
    kc label secret "$pod-certs" "$pod-client" "$POD_LABEL=$pod" > /dev/null
    owned=("secret/$pod-certs" "secret/$pod-client" "service/$pod")

    if [ -n "$ENV_FILE" ]; then
        kc create secret generic "$pod-env" --from-env-file="$ENV_FILE" > /dev/null
        owned+=("secret/$pod-env")
        env_from="envFrom:
    - secretRef:
        name: $pod-env"
    fi
    if [ -n "$HOOKS_DIR" ]; then
        kc create configmap "$pod-hooks" --from-file="$HOOKS_DIR" > /dev/null
        owned+=("configmap/$pod-hooks")
        hooks_mount="- name: hooks
      mountPath: $INSTALL_HOOKS_DIR
      readOnly: true"
        hooks_volume="- name: hooks
    configMap:
      name: $pod-hooks
      defaultMode: 0755"
    fi

    kc apply --filename - > /dev/null <<EOF
apiVersion: v1
kind: Pod
metadata:
  name: $pod
  labels:
    $POD_LABEL: $pod
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  enableServiceLinks: false
  containers:
  - name: cluster
    image: $IMAGE
    imagePullPolicy: Always
    securityContext:
      privileged: true
    args: $args
    $env_from
    env:
    - name: CLUSTER_POD_SERVICE_DNS_NAME
      value: $dns
    - name: CLUSTER_POD_CLUSTER_NAME
      value: $CLUSTER_NAME
    - name: CLUSTER_POD_DOCKER_PORT
      value: "$DOCKER_PORT"
    - name: CLUSTER_POD_API_SERVER_PORT
      value: "$API_SERVER_PORT"
    ports:
    - name: docker
      containerPort: $DOCKER_PORT
    - name: kube-apiserver
      containerPort: $API_SERVER_PORT
    resources:
      requests:
        cpu: "$CPU_REQUEST"
        memory: $MEMORY_REQUEST
      limits:
        cpu: "$CPU_LIMIT"
        memory: $MEMORY_LIMIT
    readinessProbe:
      exec:
        command: [test, -f, /run/cluster-pod/ready]
      periodSeconds: 2
    volumeMounts:
    - name: docker-data
      mountPath: /var/lib/docker
    - name: certs
      mountPath: /etc/cluster-pod/certs
      readOnly: true
    $hooks_mount
  volumes:
  - name: docker-data
    emptyDir:
      sizeLimit: $STORAGE_LIMIT
  - name: certs
    secret:
      secretName: $pod-certs
      defaultMode: 0400
  $hooks_volume
---
apiVersion: v1
kind: Service
metadata:
  name: $pod
  labels:
    $POD_LABEL: $pod
spec:
  selector:
    $POD_LABEL: $pod
  ports:
  - name: docker
    port: $DOCKER_PORT
    targetPort: docker
  - name: kube-apiserver
    port: $API_SERVER_PORT
    targetPort: kube-apiserver
EOF
    own "$pod" "${owned[@]}"
    log "Created the cluster pod $pod, its Service $dns, in $NAMESPACE."
}

# Waits until the pod is ready, and fails at once when it stops, or its image
# or configuration can't be used. Then prints its time to ready, as the API
# server saw it, and each phase of the image's start the image recorded.
wait_ready() {
    local pod=$1 out=$RESULTS_ROOT/$1 deadline status phase waiting
    deadline=$((SECONDS + TIMEOUT))
    mkdir -p "$out"
    log "Waiting for $pod to be ready."
    while :; do
        status=$(kc get pod "$pod" --output json)
        phase=$(jq -r .status.phase <<< "$status")
        case "$phase" in
            Failed|Succeeded)
                die "The cluster pod $pod stopped: $(jq -c '.status.containerStatuses[0].state' <<< "$status")"
                ;;
        esac
        waiting=$(jq -r '.status.containerStatuses[0].state.waiting.reason // ""' <<< "$status")
        case "$waiting" in
            ErrImagePull|ImagePullBackOff|InvalidImageName|CreateContainerConfigError|CreateContainerError)
                die "The cluster pod $pod can't start: $waiting: $(jq -r '.status.containerStatuses[0].state.waiting.message' <<< "$status")"
                ;;
        esac
        if [ "$(jq -r '.status.conditions[]? | select(.type == "Ready") | .status' <<< "$status")" = True ]; then
            break
        fi
        [ "$SECONDS" -lt "$deadline" ] || die "The cluster pod $pod isn't ready after $TIMEOUT s."
        sleep 2
    done
    kc get pod "$pod" --output json > "$out/pod.json"
    kc exec "$pod" -- cat /run/cluster-pod/phases > "$out/phases" 2> /dev/null || : > "$out/phases"
    timeline "$pod" | tee "$out/timeline.txt"
}

timeline() {
    local out=$RESULTS_ROOT/$1
    jq -r '
        def secs: sub("\\.[0-9]+"; "") | fromdateiso8601;
        "created          \(.metadata.creationTimestamp)",
        "container start  \(.status.containerStatuses[0].state.running.startedAt)",
        "ready            \(.status.conditions[] | select(.type == "Ready") | .lastTransitionTime)",
        "creation to ready, as the API server saw it: \((.status.conditions[] | select(.type == "Ready") | .lastTransitionTime | secs) - (.metadata.creationTimestamp | secs)) s"
    ' "$out/pod.json"
    if [ -s "$out/phases" ]; then
        echo "Phases of the image's start, in seconds:"
        awk 'NR == 1 { first = $2 }
             NR > 1 { printf "  %-28s %7.1f\n", name, $2 - start }
             { name = $1; start = $2 }
             END { printf "  %-28s %7.1f\n", "start to ready", start - first }' "$out/phases"
    fi
}

# A pod that mounts the client Secret as a session mounts a claim's, owned by
# the cluster pod, and waits until it runs.
client() {
    local pod=$1
    kc apply --filename - > /dev/null <<EOF
apiVersion: v1
kind: Pod
metadata:
  name: $pod-client
  labels:
    $POD_LABEL-client: $pod
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  enableServiceLinks: false
  terminationGracePeriodSeconds: 1
  containers:
  - name: client
    image: $CLIENT_IMAGE
    command: [sleep, infinity]
    env:
    - name: DOCKER_HOST
      valueFrom:
        secretKeyRef:
          name: $pod-client
          key: DOCKER_HOST
    - name: DOCKER_TLS_VERIFY
      value: "1"
    - name: DOCKER_CERT_PATH
      value: /etc/cluster-pod-client
    - name: KUBECONFIG
      value: /etc/cluster-pod-client/kubeconfig
    resources:
      requests:
        cpu: 50m
        memory: 64Mi
      limits:
        memory: 256Mi
    volumeMounts:
    - name: client
      mountPath: /etc/cluster-pod-client
      readOnly: true
  volumes:
  - name: client
    secret:
      secretName: $pod-client
EOF
    own "$pod" "pod/$pod-client"
    kc wait --for=condition=Ready "pod/$pod-client" --timeout=120s > /dev/null
    log "The client pod $pod-client runs."
}

delete() {
    kc delete pod "$1" --ignore-not-found --wait=false
}

[ $# -ge 2 ] || usage
[ $# = 2 ] || [ "$1" = create ] || usage
case "$1" in
    create) shift; create "$@" ;;
    wait) wait_ready "$2" ;;
    client) client "$2" ;;
    delete) delete "$2" ;;
    *) usage ;;
esac
