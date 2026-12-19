# Writing a cluster pool

A Platform administrator writes one ClusterPool for each kind of cluster.
The pool names the cluster pod image that makes its kind of cluster, the
resources each cluster pod may use, and how many cluster pods it keeps.
The operator then keeps that many warm, each ready for a cluster claim,
and never runs more than the pool's maximum.

This page shows a pool, says what each field does, and how to follow a
pool with `kubectl`. What an image must do to make a kind of cluster is in
[the cluster pod image contract](cluster-pod-image-contract.md).

## A pool

```yaml
apiVersion: clusterpool.operators.educates.dev/v1alpha1
kind: ClusterPool
metadata:
  name: base
spec:
  warm: 1
  maximum: 2
  template:
    image: localhost:5001/cluster-pool/base-cluster-pod-kubernetes-1-37:latest
    imagePullPolicy: IfNotPresent
    resources:
      requests:
        cpu: "1"
        memory: 2Gi
      limits:
        cpu: "4"
        memory: 4Gi
    dockerStorage:
      sizeLimit: 8Gi
```

A ClusterPool is cluster-scoped, so it has no namespace. Its cluster pods
run in the cluster pods' namespace, which the chart creates,
`cluster-pool-pods` unless `clusterPods.namespace` names another.

Applied, this pool starts one cluster pod of the base image of
Kubernetes 1.37, which becomes warm once its kind cluster is up. A second
one starts only when a claim takes the first, so that one stays warm
while the claimed one runs, and no third one ever starts while two exist.

## The fields

### The pool's name

The pool's name, with a suffix of six characters, names each of its
cluster pods, and a cluster pod's Service takes the pod's name. So the
name must be a DNS label, of lowercase letters, digits and hyphens,
starting with a letter, of at most 57 characters. The API server refuses
any other.

### `warm` and `maximum`

`warm` is how many unclaimed cluster pods the pool keeps, whether ready
or still starting. When a claim takes one, the pool starts another, so a
session that comes next finds one ready rather than waiting for a cluster
to be created.

`maximum` is the hard cap on the pool's cluster pods, claimed and
unclaimed together. A cluster pod being deleted still runs until its
containers stop, so it counts toward the maximum until it is gone: a pod
that replaces it starts only then. The maximum is never below `warm`: the
API server refuses a pool whose maximum is below its warm count, and a
change that would make it so. When claimed pods, and pods being deleted,
fill so much of the maximum that the pool cannot keep its warm count, it
keeps what fits and starts no more.

A claim that finds no unclaimed pod gets a new one while the pool is
below its maximum, and otherwise waits with `PoolFull` until a pod frees.
How a claim is bound is in
[Cluster claims and their Secrets](cluster-claims.md).

Raising `warm` or `maximum` starts the cluster pods the pool lacks at
once. Lowering `warm` deletes the unclaimed pods past it, the least ready
first: starting pods before warm ones, and of the starting pods the
newest first. A claimed pod is never deleted for it.

### `startupTimeout`

`startupTimeout` is how long a cluster pod has to become ready, counted
from its creation, as a duration such as `5m`. A pod not ready by then,
whether it is still pulling its image, waiting for a node or installing
its kind of cluster, is deleted and replaced, with a `ClusterPodFailed`
event on the pool. A pool that sets none gets 10 minutes, and the API
server refuses a timeout that is not positive.

A pod that was ready once is never timed out afterwards. A busy cluster
pod can fail its readiness probe for a while, and its claimant's cluster
is still whole. The operator records when it first saw a pod ready in
the pod's annotation `clusterpool.operators.educates.dev/first-ready`.

Set the timeout from how long the pool's cluster pods take to become
ready, with room to spare. A kagent cluster pod was ready in 122 to 152
seconds, so the kagent pool runs with a startup timeout of 5 minutes:

```yaml
spec:
  startupTimeout: 5m
```

### `template`

The template shapes every cluster pod of the pool.

| Field | Required | What it sets |
| --- | --- | --- |
| `image` | Yes | The cluster pod image, which meets the cluster pod image contract |
| `imagePullPolicy` | No | `Always`, `IfNotPresent` or `Never`. Empty leaves it to Kubernetes: `Always` for the tag `latest`, `IfNotPresent` for any other |
| `env` | No | Environment variables passed to the image, as a container's `env` |
| `args` | No | Arguments passed to the image's entrypoint, as a container's `args` |
| `resources.requests.cpu`, `resources.requests.memory` | No | What the scheduler reserves for each cluster pod |
| `resources.limits.cpu`, `resources.limits.memory` | No | What the kubelet lets each cluster pod use |
| `dockerStorage.sizeLimit` | Yes | The size limit of the `emptyDir` Docker's data root is on |

The pool's `env` and `args` are the image's to read: what a kind of
cluster takes is documented with its image. A variable may take its value
from a Secret or a ConfigMap, as any container's can, and it takes it from
the cluster pods' namespace, so that is where the Secret or ConfigMap must
be:

```yaml
    env:
      - name: API_KEY
        valueFrom:
          secretKeyRef:
            name: my-kind-of-cluster-key
            key: api-key
```

### Its Kubernetes version

A pool's kind clusters run the Kubernetes version of its image, and no
field of the pool names a version. Each base cluster pod image is of one
version, `base-cluster-pod-kubernetes-1-35`, `-1-36` and `-1-37` as
[their README](../images/base-cluster-pod/README.md#the-published-images)
lists, and an image for a kind of cluster is of the version of the base
image it builds on.

To choose a pool's version, choose its image: a base image of that
version, or an image for a kind of cluster built on one, as its own
documentation says. The image's label
`dev.educates.cluster-pod.kubernetes-version` names its version, which
an image built on a base image inherits:

```sh
docker buildx imagetools inspect --format '{{json .Image}}' \
    ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-37:main \
  | jq '.["linux/amd64"].config.Labels'
```

What is otherwise one kind of cluster on two versions is two kinds of
cluster, each with its image and its pool, and a Workshop gets the
version of the pool its cluster claim names. A pool whose image changes
to one of another version gives sessions clusters of that version as
they start, as
[any change of image](#changing-the-template) reaches them.

### Changing the template

Each cluster pod carries the label
`clusterpool.operators.educates.dev/template-hash`, a hash of the
template that made it. When the template changes, the pool deletes its
unclaimed pods of an older template and starts pods of the new one in
their place, and no claim binds a pod of an older template meanwhile. A
claimed pod runs on as it was until its claim releases it, so a new image
reaches sessions as they start, and no session in progress loses its
cluster. Changing `warm`, `maximum` or `startupTimeout` replaces no pod.

The hash covers the template as the pool writes it, not what a variable
reads from a Secret or a ConfigMap. A pool whose Secret changes keeps its
pods: delete its unclaimed pods by hand for the pool to start them again.

```sh
kubectl delete pods --namespace cluster-pool-pods \
  --selector 'clusterpool.operators.educates.dev/pool=base,!clusterpool.operators.educates.dev/claim-uid'
```

The operator also gives every cluster pod the variables the contract
names, `CLUSTER_POD_SERVICE_DNS_NAME`, `CLUSTER_POD_CLUSTER_NAME`,
`CLUSTER_POD_DOCKER_PORT` and `CLUSTER_POD_API_SERVER_PORT`. It sets them
after the pool's, so a pool that sets one of them changes nothing.

### Sizing a pool

The image keeps Docker's containers in the cluster pod's cgroup, so the
kubelet counts the whole kind cluster against the pod's requests and
limits, and a cluster cannot use more memory than the pool's limit. Size
a pool from what its kind of cluster really uses, measured as the kubelet
reports it.

- **Requests** decide how many cluster pods a node takes. Set the memory
  request to what a cluster uses at its busiest, so nodes are not
  overcommitted.
- **Limits** cap a cluster. At its memory limit the kernel kills the one
  process at fault rather than the whole pod, so the Learner's cluster
  stays up, but a limit below what a lab needs breaks the lab.
- **`dockerStorage.sizeLimit`** caps Docker's images and containers. A
  cluster pod that passes it is evicted, so leave room above what a
  cluster stores at its peak.
- **`maximum`** is the capacity the pool may take: its count times the
  requests must fit the nodes, with room for everything else they run.

The kagent pool, measured over the six kagent labs, runs with a CPU
request of 1 and a limit of 4, a memory request of 3.25 GiB, which covers
the busiest lab's peak, and a limit of 6 GiB, and 12 GiB of Docker
storage, about 75% over the most the kubelet counted:

```yaml
    resources:
      requests:
        cpu: "1"
        memory: 3328Mi
      limits:
        cpu: "4"
        memory: 6Gi
    dockerStorage:
      sizeLimit: 12Gi
```

### `claimAuthorization`

Every claim the operator honours is a live session's: it is in a workshop
namespace, named after a WorkshopSession of that namespace's workshop
environment, as
[How a claim is admitted](cluster-claims.md#how-a-claim-is-admitted)
describes. A pool's claim authorization narrows which of those claims the
pool admits, so that a pool kept for one Course is not used by the
Workshops of another.

| Field | Required | What it sets |
| --- | --- | --- |
| `claimAuthorization.namespaceSelector` | No | A label selector, of `matchLabels` and `matchExpressions`, choosing the workshop namespaces whose claims the pool admits. Absent, the pool admits every workshop namespace |
| `claimAuthorization.sharedSecret` | No | A value a claim must present as its own `claimAuthorization.sharedSecret` for the pool to admit it. Absent, the pool asks for none |

A pool with no `claimAuthorization` admits a live session's claim from
any workshop namespace. A pool that sets both admits a claim only when
both hold.

Educates labels each workshop namespace with what it belongs to, and a
namespace selector chooses by those labels:

| Label | What it names |
| --- | --- |
| `training.educates.dev/workshop.name` | The Workshop the workshop environment deploys |
| `training.educates.dev/portal.name` | The training portal the workshop environment belongs to |
| `training.educates.dev/environment.name` | The workshop environment, which is also the namespace's name |

This pool admits claims from the workshop environments of one training
portal alone:

```yaml
spec:
  claimAuthorization:
    namespaceSelector:
      matchLabels:
        training.educates.dev/portal.name: kagent-course
```

This one admits claims from the environments of the Workshops it names,
whichever portal deploys them:

```yaml
spec:
  claimAuthorization:
    namespaceSelector:
      matchExpressions:
        - key: training.educates.dev/workshop.name
          operator: In
          values:
            - lab-kagent-a01
            - lab-kagent-b02
```

A shared secret makes a Workshop opt in to a pool, as an Educates
SecretImporter must present the `copyAuthorization.sharedSecret` of the
SecretExporter or SecretCopier it takes a copy from. A pool that sets
one admits only the claims that present the same value:

```yaml
spec:
  claimAuthorization:
    sharedSecret: kagent-course-2026
```

The Workshop author writes that value into the claim among the
Workshop's session objects:

```yaml
spec:
  session:
    objects:
      - apiVersion: clusterpool.operators.educates.dev/v1alpha1
        kind: ClusterClaim
        metadata:
          name: $(session_name)
          namespace: $(workshop_namespace)
        spec:
          pool: kagent
          claimAuthorization:
            sharedSecret: kagent-course-2026
```

The shared secret is kept in clear, in the pool and in every claim and
Workshop definition that presents it, so anyone who can read those can
learn it. It keeps a Workshop that was not written for the pool from
taking its capacity; it does not guard the clusters themselves.

A claim the pool does not admit stays `Pending` with the reason
`AwaitingAuthorization`, and a warning event says which check refused
it. Relabelling its namespace, or changing the pool's
`claimAuthorization`, checks it again at once and admits it when it then
matches. A claim already bound keeps its cluster pod when the pool's
`claimAuthorization` changes: the checks apply only before a claim
binds.

## What the operator makes

For each cluster pod, in the cluster pods' namespace, the operator makes:

- **the cluster pod**, a bare pod owned by the pool, privileged, never
  restarted, with the pool's image, variables, arguments, resources and
  Docker storage, and a readiness probe on the image's ready marker;
- **a Service of the pod's name**, for its Docker and API server ports,
  through which the claimant reaches it;
- **a NetworkPolicy of the pod's name**, which admits nothing while the
  pod is unclaimed, and once it is claimed admits its claimant's workshop
  pod alone, on the Docker and API server ports;
- **two Secrets**: the one the pod mounts, with Docker's server
  certificate and the kind cluster's CA, and one holding the keys of the
  pod's two CAs, which only the operator reads.

Each cluster pod has CAs of its own. Everything made for a cluster pod is
owned by it, so deleting the pod deletes the rest, and deleting the pool
deletes its cluster pods.

The operator creates each cluster pod held from scheduling, by the
scheduling gate `clusterpool.operators.educates.dev/cluster-pod-objects`,
makes its NetworkPolicy, Secrets and Service, and then removes the gate.
So a cluster pod never runs before its NetworkPolicy polices it, and it
starts with its Secret there to mount. `kubectl get pods` shows a pod
`SchedulingGated` for that moment; one that stays so is waiting for the
operator, whose log says why.

Every one of them carries the label
`clusterpool.operators.educates.dev/pool` naming its pool, and
`clusterpool.operators.educates.dev/cluster-pod` naming its cluster pod:

```sh
kubectl get pods,services,networkpolicies,secrets \
  --namespace cluster-pool-pods \
  --selector clusterpool.operators.educates.dev/pool=base
```

A claimed cluster pod also carries labels naming its claim's namespace,
name and UID, `clusterpool.operators.educates.dev/claim-namespace`,
`claim-name` and `claim-uid`, which record its binding.

## When a cluster pod fails

A cluster pod fails when it ends, whatever its exit code, since it is
never restarted; when the kubelet evicts it, as when Docker's data root
passes its size limit; or when it is not ready within the pool's startup
timeout. The pool deletes a failed pod, claimed or not, with a
`ClusterPodFailed` warning event saying why: the exit code and the
termination message the image wrote, the kubelet's reason, or the
timeout. It then starts another within its maximum. No claim binds a
failed pod, even before the pool deletes it. A pod that ends while it is
being deleted, as when its claim's release deletes it, has not failed.

A claim whose cluster pod failed before the claim was ready binds
another. One whose pod failed after is `Failed`, and binds no other: its
session already holds credentials for the pod that failed.
[Cluster claims and their Secrets](cluster-claims.md) says more.

Deleting a pool deletes its cluster pods, claimed ones included, and
their claims become `Failed`. Delete a pool only when no session uses
it.

## Following a pool

`kubectl get` shows each pool's counts:

```console
$ kubectl get clusterpools
NAME   WARM   STARTING   CLAIMED   MAXIMUM   READY   AGE
base   1      0          1         2         True    3h
```

| Column | What it counts |
| --- | --- |
| `WARM` | Cluster pods that are ready and unclaimed: warm pods |
| `STARTING` | Unclaimed cluster pods not ready yet |
| `CLAIMED` | Cluster pods bound to a cluster claim |
| `MAXIMUM` | The pool's maximum |
| `READY` | The pool's `Ready` condition |

The `Ready` condition is `True` when every pod of the warm count is warm.
Otherwise its reason says why: `Starting` while some are still starting,
or `AtMaximum` when claimed pods, and pods being deleted, fill so much of
the maximum that the pool cannot keep its warm count. A pool often at
`AtMaximum` is too small for its demand.

The pool's events follow its cluster pods, one for each pod created,
ready, failed or deleted, `ClusterPodCreated`, `ClusterPodReady`,
`ClusterPodFailed`, a warning, and `ClusterPodDeleted`, each naming the
pod. A cluster pod the sweep deletes, because its claim went without its
release, also has `ClusterPodSwept`, a warning naming the claim;
[Cluster claims](cluster-claims.md#when-a-claim-goes) describes the
sweep. `kubectl describe` lists them under the pool's status:

```sh
kubectl describe clusterpool base
```

Since a pool has no namespace, Kubernetes keeps its events in the
`default` namespace, so `kubectl events` finds them only across every
namespace, as `kubectl events --all-namespaces --for clusterpool/base`.

A cluster pod still starting shows what it is doing in its log:

```sh
kubectl logs --namespace cluster-pool-pods base-x7k2p
```
