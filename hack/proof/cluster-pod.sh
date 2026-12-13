#!/usr/bin/env bash

# Makes a kagent cluster pod by hand on the Educates local cluster, as the
# operator will make one for a pool, and follows it until it is ready.
#
#   cluster-pod.sh create <cluster pod>   creates the pod, its Service, its
#                                         NetworkPolicy and its two Secrets
#   cluster-pod.sh wait <cluster pod>     waits until it is ready, and writes
#                                         its timeline into .results/
#   cluster-pod.sh delete <cluster pod>   deletes it, which takes what it
#                                         owns with it
#
# create also makes, where they are missing, the cluster pods' namespace,
# labelled privileged for Pod Security, and a copy there of the LLM gateway's
# workshop key, which kagent's install reads. Its sizing comes from the
# environment: CPU_REQUEST, CPU_LIMIT, MEMORY_REQUEST, MEMORY_LIMIT and
# STORAGE_LIMIT, the size limit of Docker's emptyDir. STOP_AFTER, a phase of
# the image's start such as load-images, makes a pod that stops there and
# reports ready, for tests of Docker alone.

set -euo pipefail
. "$(dirname "$0")/lib.sh"

CPU_REQUEST=${CPU_REQUEST:-1}
CPU_LIMIT=${CPU_LIMIT:-4}
MEMORY_REQUEST=${MEMORY_REQUEST:-4Gi}
MEMORY_LIMIT=${MEMORY_LIMIT:-6Gi}
STORAGE_LIMIT=${STORAGE_LIMIT:-16Gi}
STOP_AFTER=${STOP_AFTER:-}

# The Site's shared LLM gateway: its workshop key's Secret, and its Ingress,
# whose host the gateway's URL names.
LLM_NAMESPACE=solo-io-llm
LLM_KEY_SECRET=llm-workshop-key
LLM_INGRESS=llm-gateway

usage() {
    die "Usage: cluster-pod.sh create|wait|delete <cluster pod>"
}

ensure_namespace() {
    kc apply --filename - > /dev/null <<EOF
apiVersion: v1
kind: Namespace
metadata:
  name: $NAMESPACE
  labels:
    pod-security.kubernetes.io/enforce: privileged
EOF
}

# Copies the workshop key's Secret into the cluster pods' namespace, its
# value passing through a pipe and never shown.
copy_llm_key() {
    kc get secret "$LLM_KEY_SECRET" --namespace "$LLM_NAMESPACE" --output json \
        | jq --arg namespace "$NAMESPACE" \
            '{apiVersion, kind, type, data, metadata: {name: .metadata.name, namespace: $namespace}}' \
        | kc apply --filename - > /dev/null
}

# Makes the objects of a cluster pod, except the pod, owned by the pod.
own() {
    local pod=$1 uid
    uid=$(kc get pod "$pod" --namespace "$NAMESPACE" --output jsonpath='{.metadata.uid}')
    for object in "secret/$pod-certs" "secret/$pod-ca" "service/$pod" "networkpolicy/$pod"; do
        kc patch "$object" --namespace "$NAMESPACE" --type merge --patch \
            "{\"metadata\":{\"ownerReferences\":[{\"apiVersion\":\"v1\",\"kind\":\"Pod\",\"name\":\"$pod\",\"uid\":\"$uid\"}]}}" \
            > /dev/null
    done
}

create() {
    local pod=$1 dns dir gateway_url
    dns=$(service_dns_name "$pod")
    dir=$CERTS_ROOT/$pod

    ensure_namespace
    copy_llm_key
    "$PROOF_DIR/mint-certs.sh" "$pod"
    gateway_url="http://$(kc get ingress "$LLM_INGRESS" --namespace "$LLM_NAMESPACE" \
        --output jsonpath='{.spec.rules[0].host}')/v1"

    # The Secret the pod mounts, and the CA keys only the operator reads.
    kc create secret generic "$pod-certs" --namespace "$NAMESPACE" \
        --from-file=docker-ca.pem="$dir/docker-ca-cert.pem" \
        --from-file=docker-server-cert.pem="$dir/docker-server-cert.pem" \
        --from-file=docker-server-key.pem="$dir/docker-server-key.pem" \
        --from-file=kind-ca.crt="$dir/kind-ca-cert.pem" \
        --from-file=kind-ca.key="$dir/kind-ca-key.pem" > /dev/null
    kc create secret generic "$pod-ca" --namespace "$NAMESPACE" \
        --from-file=docker-ca.pem="$dir/docker-ca-cert.pem" \
        --from-file=docker-ca-key.pem="$dir/docker-ca-key.pem" \
        --from-file=kind-ca.crt="$dir/kind-ca-cert.pem" \
        --from-file=kind-ca.key="$dir/kind-ca-key.pem" > /dev/null
    kc label secret "$pod-certs" "$pod-ca" --namespace "$NAMESPACE" "$POD_LABEL=$pod" > /dev/null

    mkdir -p "$RESULTS_ROOT/$pod"
    now > "$RESULTS_ROOT/$pod/created"

    # Unclaimed, the pod admits nothing; bind-session.sh admits its session.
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
---
apiVersion: v1
kind: Pod
metadata:
  name: $pod
  namespace: $NAMESPACE
  labels:
    $POD_LABEL: $pod
    app.kubernetes.io/name: kagent-cluster-pod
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
    env:
    - name: CLUSTER_POD_SERVICE_DNS_NAME
      value: $dns
    - name: CLUSTER_POD_CLUSTER_NAME
      value: $CLUSTER_NAME
    - name: CLUSTER_POD_DOCKER_PORT
      value: "$DOCKER_PORT"
    - name: CLUSTER_POD_API_SERVER_PORT
      value: "$API_SERVER_PORT"
    - name: CLUSTER_POD_STOP_AFTER
      value: "$STOP_AFTER"
    - name: OPENAI_API_KEY
      valueFrom:
        secretKeyRef:
          name: $LLM_KEY_SECRET
          key: WORKSHOP_LLM_KEY
    - name: KAGENT_VALUES
      value: |
        providers:
          default: openAI
          openAI:
            provider: OpenAI
            model: workshop-model
            config:
              baseUrl: $gateway_url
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
  volumes:
  - name: docker-data
    emptyDir:
      sizeLimit: $STORAGE_LIMIT
  - name: certs
    secret:
      secretName: $pod-certs
      defaultMode: 0400
---
apiVersion: v1
kind: Service
metadata:
  name: $pod
  namespace: $NAMESPACE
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
    own "$pod"
    log "Created the cluster pod $pod, its Service $dns."
}

# Waits until the pod is ready, then writes its timeline: from creation to
# ready as the API server saw it, and each phase of the image's start, from
# the times the image recorded.
wait_ready() {
    local pod=$1 out=$RESULTS_ROOT/$1 phase
    mkdir -p "$out"
    log "Waiting for $pod to be ready."
    while :; do
        phase=$(kc get pod "$pod" --namespace "$NAMESPACE" --output jsonpath='{.status.phase}')
        case "$phase" in
            Failed|Succeeded) die "The cluster pod $pod stopped: kubectl logs --context $CONTEXT -n $NAMESPACE $pod" ;;
        esac
        if [ "$(kc get pod "$pod" --namespace "$NAMESPACE" \
                --output jsonpath='{.status.conditions[?(@.type=="Ready")].status}')" = True ]; then
            break
        fi
        sleep 2
    done
    now > "$out/ready-seen"
    kc exec "$pod" --namespace "$NAMESPACE" -- cat /run/cluster-pod/phases > "$out/phases"
    kc get pod "$pod" --namespace "$NAMESPACE" --output json > "$out/pod.json"
    kc get events --namespace "$NAMESPACE" \
        --field-selector "involvedObject.uid=$(kc get pod "$pod" --namespace "$NAMESPACE" --output jsonpath='{.metadata.uid}')" \
        --output custom-columns=TIME:.lastTimestamp,REASON:.reason,MESSAGE:.message > "$out/events.txt"
    timeline "$pod" | tee "$out/timeline.txt"
}

timeline() {
    local out=$RESULTS_ROOT/$1
    jq -r '
        def secs: sub("\\.[0-9]+"; "") | fromdateiso8601;
        "created          \(.metadata.creationTimestamp)",
        "scheduled        \(.status.conditions[] | select(.type == "PodScheduled") | .lastTransitionTime)",
        "container start  \(.status.containerStatuses[0].state.running.startedAt)",
        "ready            \(.status.conditions[] | select(.type == "Ready") | .lastTransitionTime)",
        "creation to ready, as the API server saw it: \((.status.conditions[] | select(.type == "Ready") | .lastTransitionTime | secs) - (.metadata.creationTimestamp | secs)) s"
    ' "$out/pod.json"
    echo "Phases of the image's start, in seconds:"
    awk 'NR == 1 { first = $2 }
         NR > 1 { printf "  %-28s %7.1f\n", name, $2 - start }
         { name = $1; start = $2 }
         END { printf "  %-28s %7.1f\n", "start to ready", start - first }' "$out/phases"
    grep -E 'Pulled|Pulling' "$out/events.txt" | sed 's/^/  /' || :
}

delete() {
    kc delete pod "$1" --namespace "$NAMESPACE" --ignore-not-found --wait=false
}

[ $# = 2 ] || usage
case "$1" in
    create) create "$2" ;;
    wait) wait_ready "$2" ;;
    delete) delete "$2" ;;
    *) usage ;;
esac
