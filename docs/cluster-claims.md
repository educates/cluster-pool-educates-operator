# Cluster claims and their Secrets

A session gets a cluster by making a ClusterClaim. The operator checks
that the claim is a live session's and that the pool it names admits it,
binds it to a cluster pod of that pool and, once that cluster pod is
ready, writes the claim's Secret beside the claim, holding everything the
session needs to use the cluster: a kubeconfig for the kind cluster, the
Docker client's certificates and `DOCKER_HOST`.

This page describes a claim, how it is admitted and bound, the keys of
its Secret, what happens when it goes, and what its status and events
say. How a Platform administrator writes the pool a claim takes from is
in [Writing a cluster pool](writing-a-cluster-pool.md).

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
| `spec.claimAuthorization.sharedSecret` | When the pool asks for one | The shared secret the claim presents to its pool, which must equal the pool's own |

A claim on a pool that asks for a shared secret presents it:

```yaml
spec:
  pool: kagent
  claimAuthorization:
    sharedSecret: kagent-course-2026
```

A claim's name is at most 63 characters, which the API server checks. A
claim is named after its session, whose name Educates puts in the
`training.educates.dev/session.name` label of the session's workshop pod,
and a label value is at most 63 characters. The operator matches the
claim's name against that label, and records it in a label of its cluster
pod.

## How a claim is admitted

A claim binds a cluster pod only when it is a live session's and its pool
admits it. The operator checks, in this order, that:

1. the claim's namespace is a workshop namespace: a WorkshopEnvironment of
   the same name exists and is not being deleted, since Educates names a
   workshop namespace after its workshop environment;
2. the claim is named after a WorkshopSession of that WorkshopEnvironment,
   one whose `spec.environment.name` is the namespace's name, which is not
   being deleted;
3. the claim's pool exists and is not being deleted;
4. the claim's namespace's labels match the pool's namespace selector,
   when the pool has one;
5. the claim presents the pool's shared secret, when the pool sets one.

So nothing but a session can hold a cluster pod, and since a namespace
holds one claim of a name, a session holds at most one. How a Platform
administrator sets a pool's namespace selector and shared secret is in
[Writing a cluster pool](writing-a-cluster-pool.md#claimauthorization).

A claim a check refuses stays `Pending`, bound to nothing, with its
`Authorized` condition false and a warning event, whose reason names the
check:

- **`NotASession`**: the claim is not a live session's. Its namespace has
  no WorkshopEnvironment of its name, or no WorkshopSession of that
  environment has the claim's name, or either is being deleted.
- **`PoolNotFound`**: no ClusterPool has the claim's pool's name, or it is
  being deleted.
- **`AwaitingAuthorization`**: the claim's pool does not admit it. Its
  namespace's labels do not match the pool's namespace selector, or it
  does not present the pool's shared secret.

The operator checks a refused claim again whenever its WorkshopSession,
its WorkshopEnvironment, its namespace or its pool changes, and each
minute besides. So relabelling the namespace, or changing the pool's
claim authorization, admits a waiting claim with no change to the claim.

The checks apply until a claim binds. A bound claim keeps its cluster pod
when a later check would refuse it, such as when its namespace is
relabelled or its WorkshopSession is being deleted: the session already
uses its cluster, and the claim goes with the session.

## How a claim is bound

The operator binds an admitted claim to its pool's unclaimed cluster pod
nearest to ready:

1. a warm pod, ready and unclaimed, when the pool has one;
2. else the oldest unclaimed pod still starting, which is the furthest
   through its start;
3. else a new cluster pod, when the pool's cluster pods, claimed and
   unclaimed together, those being deleted included, are fewer than its
   maximum.

A claim never binds a cluster pod its pool is about to retire, even
before the pool deletes it: one being deleted, one that ended, one not
ready within its pool's startup timeout, or one of an older template.

Otherwise the claim waits, `Pending`, with the reason `PoolFull`: the
pool has no unclaimed pod to bind and is at its maximum. A cluster pod being
deleted still runs until its containers stop, so it holds its place in
the maximum until it is gone. The claim binds once a cluster pod frees,
when another claim's goes and its release has deleted its cluster pod,
or once the pool's maximum is raised.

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

A claim that is going fails no more: its cluster pod ending then is its
release, as [When a claim goes](#when-a-claim-goes) describes.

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

## When a claim goes

A session's namespace owns the session's session objects, so a session's
claim goes when the session ends and Educates deletes that namespace. The
claim's release then deletes its cluster pod, and with the pod everything
made for it, its Service, NetworkPolicy and Secrets, which the pod owns.
The claim's Secret goes with the claim. A cluster pod serves one session,
so the pool starts a fresh one in its place, within its maximum, once the
deleted one is gone.

The operator puts the finalizer `clusterpool.operators.educates.dev/release`
on a claim before it binds it, so a claim being deleted waits for its
release:

1. The operator deletes the claim's cluster pod and records `Released` on
   the claim, naming the pod.
2. Once the pod is gone, the operator removes the finalizer and the claim
   goes. A claim bound to no cluster pod goes at once.
3. A claim whose cluster pod is still there two minutes after the claim
   was deleted goes anyway, with a `ReleaseTimedOut` warning naming the
   pod, so a session's namespace never waits longer for its claim. The
   chart value `clusterClaims.releaseTimeout` sets that bound.

While the operator runs, it puts its finalizer back on any claim it
reconciles that is not being deleted, so removing the finalizer by hand
from such a claim orphans nothing. A claim goes without its release only
when its finalizer is removed by hand once it is being deleted, as when
the operator is not running and the claim's namespace must go, or when it
is deleted before the operator puts its finalizer back. It then leaves its
cluster pod behind. The operator sweeps the cluster pods' namespace when
it starts and then each minute, or as often as the chart value
`clusterPods.sweepInterval` says. It deletes each claimed cluster pod
whose claim no longer exists, and records `ClusterPodSwept` on the pod's
pool. A cluster pod's binding names its claim's UID, so a claim made again
under the same name, by a later session of the same name, is not taken for
the claim that went, and its cluster pod is swept all the same. A cluster
pod already being deleted is left to go on its own.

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
| `Pending` | The claim is bound to no cluster pod yet. Its `Authorized` condition says why when a check refuses it, and its `Bound` condition otherwise |
| `Bound` | The claim is bound to a cluster pod that is still starting. It has no Secret yet |
| `Ready` | The claim's cluster pod is ready, and its Secret is written |
| `Failed` | The claim's cluster pod failed after the claim was ready, or went with its pool. The claim binds no other |

The claim's conditions say why it is where it is:

| Condition | Status | Reason | What it means |
| --- | --- | --- | --- |
| `Authorized` | `True` | `Authorized` | The claim is a live session's, and its pool admits it |
| `Authorized` | `False` | `NotASession` | The claim is not a live session's |
| `Authorized` | `False` | `PoolNotFound` | The claim's pool does not exist, or is being deleted |
| `Authorized` | `False` | `AwaitingAuthorization` | The claim's pool does not admit it |
| `Bound` | `True` | `Bound` | The claim is bound to the cluster pod its message names |
| `Bound` | `False` | `NotAuthorized` | A check refuses the claim, so it binds nothing |
| `Bound` | `False` | `PoolFull` | The pool has no unclaimed pod to bind and is at its maximum |
| `Ready` | `True` | `SecretWritten` | The cluster pod is ready, and the claim's Secret is written |
| `Ready` | `False` | `Starting` | The claim's cluster pod is still starting |
| `Ready` | `False` | `NotBound` | The claim is bound to no cluster pod yet |
| `Bound` and `Ready` | `False` | `ClusterPodFailed` | The claim is `Failed`: its cluster pod failed after the claim was ready |
| `Bound` and `Ready` | `False` | `PoolDeleted` | The claim is `Failed`: its pool was deleted, and its cluster pod with it |

The claim's events follow the same steps, each once as it happens:
`NotASession`, `PoolNotFound`, `AwaitingAuthorization` and `PoolFull`,
warnings, while it waits; `Bound`, naming each cluster pod it binds;
`Ready`, once its Secret is written; the warnings `ClusterPodFailed` or
`PoolDeleted` when it loses its cluster pod, naming the pod; `Released`,
naming the cluster pod its release deletes; and `ReleaseTimedOut`, a
warning, when the claim goes without waiting longer for its cluster pod.
The message of a condition or event says which check refused the claim,
without the shared secret. Kubernetes keeps a claim's events after the
claim has gone, an hour unless the API server is told otherwise, so a
release can be followed once the claim is gone.

```sh
kubectl describe clusterclaim lab-kagent-w01-m3d9 --namespace lab-kagent-w01
kubectl events --namespace lab-kagent-w01 --for clusterclaim/lab-kagent-w01-m3d9
```

A claim that stays `NotASession` is not made as a session object, or is
named after something other than its session. One that stays
`AwaitingAuthorization` belongs to a Workshop its pool is not kept for,
or whose claim lacks the pool's shared secret. A claim that stays
`PoolFull` means its pool is too small for its demand,
which the pool's `AtMaximum` reason also shows. A claim that stays `Bound`
waits for its cluster pod, whose log shows what it is doing:

```sh
kubectl logs --namespace cluster-pool-pods kagent-z2k7c
```

A claim that is `Failed` gets no other cluster pod, so its Learner gets
a working cluster only from a new session, which makes a claim of its
own.
