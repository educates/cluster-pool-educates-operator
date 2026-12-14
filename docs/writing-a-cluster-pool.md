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
    image: localhost:5001/cluster-pool/base-cluster-pod:latest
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

Applied, this pool starts one cluster pod of the base image, which
becomes warm once its kind cluster is up. A second one starts only when a
claim takes the first, so that one stays warm while the claimed one runs,
and no third one ever starts while two exist.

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
unclaimed together. It is never below `warm`: the API server refuses a
pool whose maximum is below its warm count, and a change that would make
it so. When claimed pods fill so much of the maximum that the pool cannot
keep its warm count, it keeps what fits and starts no more.

A claim that finds no unclaimed pod gets a new one while the pool is
below its maximum, and otherwise waits with `PoolFull` until a pod frees.
How a claim is bound is in
[Cluster claims and their Secrets](cluster-claims.md).

Raising `warm` or `maximum` starts the cluster pods the pool lacks at
once.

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
or `AtMaximum` when claimed pods fill so much of the maximum that the pool
cannot keep its warm count. A pool often at `AtMaximum` is too small for
its demand.

The pool's events follow its cluster pods, one for each pod created,
ready or deleted, `ClusterPodCreated`, `ClusterPodReady` and
`ClusterPodDeleted`, each naming the pod. A cluster pod the sweep deletes,
because its claim went without its release, also has `ClusterPodSwept`, a
warning naming the claim; [Cluster claims](cluster-claims.md#when-a-claim-goes)
describes the sweep. `kubectl describe` lists them under the pool's
status:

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
