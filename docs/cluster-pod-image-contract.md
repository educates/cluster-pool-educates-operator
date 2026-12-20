# The cluster pod image contract

A cluster pod runs one kind cluster for one session. The operator creates
the pod from its cluster pool's template, and the pool's cluster pod image
turns what the pod is given into a kind cluster of its kind of cluster.
This document is what the operator and an image agree on: what the
operator gives, what the image must do in return, the install hook and the
ready marker, and how to build an image for a new kind of cluster on one
of the base images in this repository.

## What the operator gives

The operator creates each cluster pod as a bare pod in the cluster pods'
namespace, with one container, and gives it the following.

- **A privileged container that runs the image's entrypoint.** The
  operator never sets the container's `command`. The pool's arguments are
  the container's `args`, which follow the image's entrypoint.
- **`restartPolicy: Never`.** A cluster pod that fails is deleted and
  replaced, never restarted.
- **Environment variables**, the four below and the pool's own, passed
  through as the pool gives them.

  | Variable | What it is |
  | --- | --- |
  | `CLUSTER_POD_SERVICE_DNS_NAME` | The DNS name of the pod's Service, such as `<pod>.<namespace>.svc.cluster.local`, through which the claimant reaches Docker and the kind cluster's API server |
  | `CLUSTER_POD_CLUSTER_NAME` | The kind cluster's name, `session`, which labs name when they load images into it |
  | `CLUSTER_POD_DOCKER_PORT` | The port Docker listens on with TLS, 2376 |
  | `CLUSTER_POD_API_SERVER_PORT` | The port the kind cluster's API server listens on, 6443 |

- **A Secret mounted read-only at `/etc/cluster-pod/certs`**, holding
  material the operator minted for this pod alone.

  | Key | What it is |
  | --- | --- |
  | `docker-ca.pem` | The Docker CA's certificate |
  | `docker-server-cert.pem` | Docker's server certificate, signed by the Docker CA, naming the Service's DNS name, its shorter forms, `localhost` and `127.0.0.1` |
  | `docker-server-key.pem` | Docker's server key |
  | `kind-ca.crt` | The kind cluster CA's certificate |
  | `kind-ca.key` | The kind cluster CA's key |

- **Docker's data root**: an `emptyDir` mounted at `/var/lib/docker`,
  whose size limit is the pool's Docker storage.
- **The pool's CPU and memory requests and limits.** The kind cluster
  counts against them, which is why the image must keep it in the pod's
  cgroup.
- **Two container ports**, `docker` on the Docker port and
  `kube-apiserver` on the API server port, and a Service of the pod's
  name that serves both, whose DNS name is `CLUSTER_POD_SERVICE_DNS_NAME`.
- **A readiness probe** that runs `test -f /run/cluster-pod/ready` in the
  container.

Once the pod is ready and bound to a cluster claim, the operator signs two
client certificates for the claimant with the same CAs: a Docker client
certificate with the Docker CA, and an admin certificate for the kind
cluster, in the group `kubeadm:cluster-admins`, with the kind cluster's CA.
They go into the claim's Secret alone. The image never sees them, so it
must trust what those CAs sign, and nothing else.

## What the image must do

1. **Run Docker listening on `CLUSTER_POD_DOCKER_PORT`**, on every
   interface, with TLS: serving the given server certificate and key, and
   requiring a client certificate that the given Docker CA signed. A
   client without one, or with one another CA signed, is refused.
2. **Keep Docker's containers in the pod's cgroup.** containerd gives a
   privileged container no cgroup namespace of its own, so a Docker
   started there as it is would put the kind cluster's node at the node's
   own cgroup root, where the kubelet neither counts nor limits it. The
   image must start Docker in a cgroup namespace rooted at the container's
   cgroup, so that the pod's memory and CPU use is the kind cluster's, and
   the pod's limits hold.
3. **Have the kernel kill the process at fault, not the whole container,
   when the pod reaches its memory limit.** The kubelet sets
   `memory.oom.group` on the container's cgroup, which makes the kernel
   kill every process in it, and with them the Learner's whole cluster for
   one workload too many. The image clears it, so that the kernel kills
   the one process it picks, which the kind cluster's own kubelet
   restarts.
4. **Create a kind cluster named `CLUSTER_POD_CLUSTER_NAME`** whose API
   server listens on `CLUSTER_POD_API_SERVER_PORT` on the pod's
   interfaces, with a certificate that the given kind CA signed and that
   names `CLUSTER_POD_SERVICE_DNS_NAME`. The cluster takes the given CA as
   its own, rather than generating one, so it trusts the client
   certificates the operator signs with it.
5. **Install what its kind of cluster needs**, from images in the image
   wherever it can, since every pull from outside lengthens the pod's
   start and can fail with the network.
6. **Write the ready marker, `/run/cluster-pod/ready`, once everything
   above has succeeded, and never before.**
7. **Fail loudly.** When any step fails, the image ends the container with
   a non-zero exit code and without the ready marker. Once ready, it lives
   as long as Docker does, and ends the container with an error if Docker
   stops on its own.

## The ready marker

The operator writes the claim's Secret, and the claim becomes `Ready`,
only once the cluster pod is ready, and the pod is ready only once its
readiness probe finds `/run/cluster-pod/ready`. A session's workshop pod
mounts that Secret and starts on it, so the marker is the image's promise
that the cluster is whole: created, installed and answering. An image that
writes it early hands a Learner a cluster still being installed.

A cluster pod that isn't ready within its pool's startup timeout is
deleted and replaced, so the time an image takes to ready is what a pool's
startup timeout must allow, with room to spare.

## When a cluster pod fails

The container's exit code is all the operator needs: with `restartPolicy:
Never`, the pod ends when its container does, and the operator deletes it
and makes another. A claim that was waiting for the pod binds
another; one that was ready is `Failed`, since its session already holds
credentials for the pod that ended. Beside the exit code, a base image
writes one line to the container's termination message,
`/dev/termination-log`, naming the phase that failed, which the pod's
status shows as `status.containerStatuses[0].state.terminated.message`,
and the pool's `ClusterPodFailed` event repeats it with the exit code.
Its log has the detail.

## The base images

The base images, in [`images/base-cluster-pod/`](../images/base-cluster-pod/README.md),
one for each Kubernetes version its `kubernetes-versions.txt` lists, keep
this contract and install nothing: given what the operator gives, each
starts Docker, also on its local socket for the image's own steps,
creates a kind cluster of its Kubernetes version from that version's kind
node image, preloaded in it, runs its install hook, which is empty, and
writes the ready marker. Each carries kubectl of its version, and names
its version in the label `dev.educates.cluster-pod.kubernetes-version`,
as `v1.37.0`, which an image built on it inherits. They are published as
`ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-<major>-<minor>`,
`base-cluster-pod-kubernetes-1-37` for 1.37, as
[their README](../images/base-cluster-pod/README.md#the-published-images)
lists. The end-to-end suite runs pools of each, and an image for a kind
of cluster builds on the one of the Kubernetes version its kind of
cluster runs, adding what its kind of cluster installs and nothing of the
contract.

### Building an image on a base image

The images of the kinds of cluster live in the repository
[`educates/educates-cluster-pod-images`](https://github.com/educates/educates-cluster-pod-images),
which publishes each at `ghcr.io/educates/educates-cluster-pod-images/<kind>`.
The kagent image, the first there, is published at
`ghcr.io/educates/educates-cluster-pod-images/kagent`, `:main`
until its first release. Each names, in a build argument, the released
base image it builds on, of the Kubernetes version it runs, and a local
build can name instead a base image pushed to the local cluster's
registry on `localhost:5001`, as
[`images/base-cluster-pod/build.sh`](../images/base-cluster-pod/README.md)
pushes it.

An image for a kind of cluster starts from a base image and adds three
things at most: install hooks, preloaded images and, where its kind of
cluster needs the cluster created differently, a kind configuration.

```dockerfile
# The base image of the Kubernetes version it runs: a released one, or a
# local build such as
# localhost:5001/cluster-pool/base-cluster-pod-kubernetes-1-37:latest.
ARG BASE_IMAGE=ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-37:main

FROM ${BASE_IMAGE}

# Docker archives loaded before the cluster is created.
COPY preload/docker-images.tar /opt/cluster-pod/preload/docker/my-kind.tar

# How the kind cluster is created, when the default doesn't do.
COPY kind-config.yaml /usr/local/lib/cluster-pod/kind-config.yaml

# What the kind of cluster installs, in name order.
COPY --chmod=0755 install.d/ /usr/local/lib/cluster-pod/install.d/
```

**The install hook** is the directory
`/usr/local/lib/cluster-pod/install.d/`. Once the kind cluster exists, the
entrypoint runs each file in it, in name order, as an executable:

- with the container's arguments, the pool's, as its own;
- with the pod's environment, the pool's variables included, and
  `KUBECONFIG` naming the kind cluster's admin kubeconfig, whose server is
  `127.0.0.1` on the API server port;
- with Docker on its local socket, `docker`, `kind`, `kubectl`, `jq`,
  `yq`, `curl`, `openssl` and `bash` at hand, and the kind cluster's node
  as the Docker container `<cluster name>-control-plane`.

A hook that exits with an error fails the pod: the hooks after it don't
run, and the ready marker is never written. A file in the directory that
isn't executable fails the pod too, rather than being skipped. The ready
marker follows the last hook. A hook that leaves files for later should
put them under `/var/lib/cluster-pod` or `/run`: `/tmp` is a file system
of the entrypoint's own, which `kubectl exec` doesn't see.

**Preloaded images.** Before it creates the cluster, the entrypoint loads
every archive in `/opt/cluster-pod/preload/docker/` into Docker, the base
image's own kind node image among them. An image that wants its kind
cluster on another Kubernetes version builds on that version's base image
instead, whose kind node image and kubectl are of that version, rather
than preloading another version's node image: the base image's own stays
in every image built on it, which a later layer can't take out, and is
loaded at every start. An image that creates its cluster from another
kind node image of its version, such as one it builds with images of its
own inside, preloads it there and names it in
`CLUSTER_POD_KIND_NODE_IMAGE`, which its base image sets to its own.
Images the kind cluster's pods run belong in the node's containerd rather
than Docker's: a hook imports them, as with `docker exec --interactive
<cluster name>-control-plane ctr --namespace k8s.io images import -`.

**The kind configuration** is `/usr/local/lib/cluster-pod/kind-config.yaml`,
a kind `Cluster` of one control plane node in the base images. An image
may replace it, to configure containerd, feature gates or more nodes; the
feature gates it sets must be those its base image's Kubernetes version
knows. The entrypoint then sets over it what this contract fixes: the
cluster's name, `networking.apiServerAddress` and
`networking.apiServerPort`, a kubeadm `ClusterConfiguration` patch naming
the Service's DNS name, `localhost` and `127.0.0.1` in the API server's
certificate, which kind applies after the image's own patches, and the
mounts of the given CA on the first node, which must be a control plane.

### Checking an image by hand

[`hack/cluster-pod/`](../hack/cluster-pod/README.md) runs an image as a
cluster pod without the operator, with certificates it mints, beside a
client pod given a Secret shaped as a claim's. Its `check.sh` checks an
image against this contract: Docker over TLS and the kind cluster from
another pod, the refusal of a client another CA signed, the kind node's
memory in the pod's, the pod's survival at its memory limit, the install
hooks, and the failures.
