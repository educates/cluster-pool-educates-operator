# Cluster claims and their Secrets

A session gets a cluster by making a ClusterClaim. The operator binds the
claim to a cluster pod of the pool it names and, once that cluster pod is
ready, writes the claim's Secret beside the claim, holding everything the
session needs to use the cluster: a kubeconfig for the kind cluster, the
Docker client's certificates and `DOCKER_HOST`.

This page describes a claim, how it is bound, what its status and events
say, and the keys of its Secret. How a Platform administrator writes the
pool a claim takes from is in [Writing a cluster pool](writing-a-cluster-pool.md).

## A claim

```yaml
apiVersion: clusterpool.operators.educates.dev/v1alpha1
kind: ClusterClaim
metadata:
  name: $(session_name)
  namespace: $(workshop_namespace)
spec:
  pool: kagent
```

A Workshop declares its claim among its `session.objects`, and Educates
creates it with each session, named after the session in the session's
workshop namespace. Educates' session manager creates session objects as
itself, and the chart lets it create, read and delete ClusterClaims, so a
Workshop needs no RBAC of its own for its claim.

| Field | Required | What it sets |
| --- | --- | --- |
| `spec.pool` | Yes | The ClusterPool the claim takes a cluster pod from, and so its kind of cluster. It cannot be changed once set: the API server refuses the change |

A claim's name is at most 63 characters, which the API server checks. A
claim is named after its session, whose name Educates puts in the
`training.educates.dev/session.name` label of the session's workshop pod,
and a label value is at most 63 characters. The operator matches the
claim's name against that label, and records it in a label of its cluster
pod.

## How a claim is bound

The operator binds a claim that names an existing pool to the pool's
unclaimed cluster pod nearest to ready:

1. a warm pod, ready and unclaimed, when the pool has one;
2. else the oldest unclaimed pod still starting, which is the furthest
   through its start;
3. else a new cluster pod, when the pool's cluster pods, claimed and
   unclaimed together, are fewer than its maximum.

Otherwise the claim waits, `Pending`, and binds as soon as it can:

- **`PoolFull`**: the pool has no unclaimed pod and is at its maximum. The
  claim binds once a cluster pod frees, when another claim's goes, or once
  the pool's maximum is raised.
- **`PoolNotFound`**: no ClusterPool has the claim's pool's name, or it is
  being deleted. The claim binds once the pool exists.

The binding is recorded on the cluster pod, as three labels naming the
claim's namespace, name and UID:

```sh
kubectl get pods --namespace cluster-pool-pods \
  --selector clusterpool.operators.educates.dev/claim-name=lab-kagent-w01-x7k2
```

The cluster pod is the binding's source of truth, and the claim's status
mirrors it. The operator writes the labels only if the pod has not changed
since it read it, so two claims never bind one pod, and after a restart it
rebuilds every claim's status from the pods' labels.

Once bound, the cluster pod's NetworkPolicy admits the claimant's workshop
pod alone: pods in the claim's namespace whose
`training.educates.dev/session.name` label is the claim's name, on the
Docker port, 2376, and the API server port, 6443. The pool then starts a
pod to keep its warm count, within its maximum.

## When its cluster pod fails

A cluster pod fails when it ends, when the kubelet evicts it, or when it
is not ready within its pool's startup timeout, and its pool then
deletes it. What becomes of its claim depends on whether the claim was
ready:

- **Before the claim is `Ready`**, the claimant's session is still
  waiting for its Secret, so the claim binds another cluster pod, as it
  bound the first. It records a `ClusterPodFailed` warning naming the
  pod that failed, then `Bound` naming the new one.
- **After the claim is `Ready`**, the claim becomes `Failed`, with the
  reason `ClusterPodFailed` and a warning event, and binds no other
  cluster pod. The session's workshop pod has mounted the claim's
  Secret, whose credentials are for the pod that failed alone, so only a
  new session gets a working cluster.

Deleting a claim's pool deletes its cluster pod too, and the claim
becomes `Failed` with the reason `PoolDeleted`, whether it was ready or
not. A pool made again under the same name gives it nothing.

A `Failed` claim stays so for good. Its status still names the cluster
pod it lost and, when it was ready, its Secret, which goes with the
claim. A restarted operator keeps it `Failed`: the claim's Secret, which
outlives the pod it was written for, tells it so.

## The claim's Secret

Once the bound cluster pod is ready, and never before, the operator writes
the Secret `<claim name>-cluster` in the claim's namespace, owned by the
claim. A session's workshop pod that mounts the Secret therefore waits
until its cluster is ready, and then starts with everything in place.

For the Secret, the operator signs two client certificates with the
cluster pod's own CAs: a Docker client certificate, and a certificate for
the kind cluster in the group `kubeadm:cluster-admins`, which kubeadm
binds to `cluster-admin`. Both are minted once, when the Secret is
written, and stored nowhere else.

| Key | What it holds |
| --- | --- |
| `kubeconfig` | A kubeconfig for the kind cluster, whose context and cluster are `kind-session`. Its server is the cluster pod's Service on the API server port, as `https://<cluster pod>.cluster-pool-pods.svc.cluster.local:6443`; it trusts the kind cluster's CA alone, and signs in with the admin certificate |
| `ca.pem` | The certificate of the CA that signed Docker's server certificate |
| `cert.pem` | The Docker client certificate |
| `key.pem` | The Docker client certificate's key |
| `DOCKER_HOST` | Where Docker listens: the cluster pod's Service on the Docker port, as `tcp://<cluster pod>.cluster-pool-pods.svc.cluster.local:2376` |

`ca.pem`, `cert.pem` and `key.pem` are the names the Docker client looks
for in the directory `DOCKER_CERT_PATH` names. A session uses the Secret by
mounting its kubeconfig at `/opt/kubeconfig/config`, which Educates' base
image installs as `~/.kube/config` before the session's programs start,
mounting its Docker files where `DOCKER_CERT_PATH` points, and taking
`DOCKER_HOST` from it:

```yaml
spec:
  session:
    env:
      - name: DOCKER_HOST
        valueFrom:
          secretKeyRef:
            name: $(session_name)-cluster
            key: DOCKER_HOST
      - name: DOCKER_TLS_VERIFY
        value: "1"
      - name: DOCKER_CERT_PATH
        value: /opt/cluster-pod/docker
    volumes:
      - name: cluster-pod-kubeconfig
        secret:
          secretName: $(session_name)-cluster
          items:
            - key: kubeconfig
              path: config
      - name: cluster-pod-docker
        secret:
          secretName: $(session_name)-cluster
          items:
            - key: ca.pem
              path: ca.pem
            - key: cert.pem
              path: cert.pem
            - key: key.pem
              path: key.pem
    volumeMounts:
      - name: cluster-pod-kubeconfig
        mountPath: /opt/kubeconfig
        readOnly: true
      - name: cluster-pod-docker
        mountPath: /opt/cluster-pod/docker
        readOnly: true
```

The Secret is the claim's: it goes when the claim goes. A claim whose
Secret exists keeps it, so a restarted operator mints nothing again.

## Following a claim

`kubectl get` shows each claim's pool, phase and cluster pod:

```console
$ kubectl get clusterclaims --namespace lab-kagent-w01
NAME                 POOL     PHASE   CLUSTER POD    AGE
lab-kagent-w01-x7k2  kagent   Ready   kagent-q4n8v   12m
lab-kagent-w01-m3d9  kagent   Bound   kagent-z2k7c   40s
```

| Phase | What it means |
| --- | --- |
| `Pending` | The claim is bound to no cluster pod yet. Its `Bound` condition says why |
| `Bound` | The claim is bound to a cluster pod that is still starting. It has no Secret yet |
| `Ready` | The claim's cluster pod is ready, and its Secret is written |
| `Failed` | The claim's cluster pod failed after the claim was ready, or went with its pool. The claim binds no other |

The claim's conditions say why it is where it is:

| Condition | Status | Reason | What it means |
| --- | --- | --- | --- |
| `Bound` | `True` | `Bound` | The claim is bound to the cluster pod its message names |
| `Bound` | `False` | `PoolFull` | The pool has no unclaimed pod and is at its maximum |
| `Bound` | `False` | `PoolNotFound` | The claim's pool does not exist, or is being deleted |
| `Ready` | `True` | `SecretWritten` | The cluster pod is ready, and the claim's Secret is written |
| `Ready` | `False` | `Starting` | The claim's cluster pod is still starting |
| `Ready` | `False` | `NotBound` | The claim is bound to no cluster pod yet |
| `Bound` and `Ready` | `False` | `ClusterPodFailed` | The claim is `Failed`: its cluster pod failed after the claim was ready |
| `Bound` and `Ready` | `False` | `PoolDeleted` | The claim is `Failed`: its pool was deleted, and its cluster pod with it |

The claim's events follow the same steps, each once as it happens:
`PoolNotFound` and `PoolFull`, warnings, while it waits; `Bound`, naming
each cluster pod it binds; `Ready`, once its Secret is written; and the
warnings `ClusterPodFailed` or `PoolDeleted` when it loses its cluster
pod, naming the pod.

```sh
kubectl describe clusterclaim lab-kagent-w01-m3d9 --namespace lab-kagent-w01
kubectl events --namespace lab-kagent-w01 --for clusterclaim/lab-kagent-w01-m3d9
```

A claim that stays `PoolFull` means its pool is too small for its demand,
which the pool's `AtMaximum` reason also shows. A claim that stays `Bound`
waits for its cluster pod, whose log shows what it is doing:

```sh
kubectl logs --namespace cluster-pool-pods kagent-z2k7c
```

A claim that is `Failed` gets no other cluster pod, so its Learner gets
a working cluster only from a new session, which makes a claim of its
own.
