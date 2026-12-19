# Running a cluster pod image by hand

Scripts that run a cluster pod image as the operator runs one, with
certificates they mint, so that an image can be tried and checked without
the operator, on any cluster whose nodes run cgroup v2 and pull from the
image's registry, such as an Educates local cluster.

They need bash 5 (Homebrew's on macOS), `kubectl`, `jq` and OpenSSL 3.
`CONTEXT` must name the kube context of the cluster to run on: every
`kubectl` command names it, and none changes the current context.
Certificates and keys go into `.certs/`, timelines into `.results/`; Git
ignores both.

| Script | What it does |
| --- | --- |
| `mint-certs.sh <pod>` | Mints a cluster pod's two CAs, Docker's server certificate naming its Service, and the Docker and cluster-admin client certificates a claim's Secret holds |
| `cluster-pod.sh create <pod> [<arg>...]` | Makes the namespace, privileged for Pod Security, where missing; mints the certificates; creates the Secret the pod mounts, a client Secret shaped as a claim's, the pod, with the arguments as the image's, and its Service, all but the pod owned by the pod |
| `cluster-pod.sh wait <pod>` | Waits until the pod is ready, failing at once if it stops or can't start, and prints its time to ready, split by the image's phases where it records them |
| `cluster-pod.sh client <pod>` | Creates `<pod>-client`, owned by the pod, which mounts the client Secret as a session mounts a claim's, with `DOCKER_HOST`, `DOCKER_TLS_VERIFY`, `DOCKER_CERT_PATH` and `KUBECONFIG` set |
| `cluster-pod.sh delete <pod>` | Deletes the pod, and with it what it owns |
| `check.sh [<case>...]` | Checks an image against the [cluster pod image contract](../../docs/cluster-pod-image-contract.md), each case on a pod of its own, deleted once checked |

| Variable | Default | What it changes |
| --- | --- | --- |
| `CONTEXT` | none, required | The kube context of the cluster to run on |
| `NAMESPACE` | `cluster-pod-check` | The namespace of the cluster pods |
| `IMAGE` | The local build of the base cluster pod image of the newest Kubernetes version, `localhost:5001/cluster-pool/base-cluster-pod-kubernetes-1-37:latest` | The image the pods run |
| `CLIENT_IMAGE` | `IMAGE` | The client pod's image, which needs `docker`, `kubectl`, `curl`, `jq` and `openssl` |
| `CPU_REQUEST`, `CPU_LIMIT` | `500m`, `2` | The pod's CPU |
| `MEMORY_REQUEST`, `MEMORY_LIMIT` | `1Gi`, `3Gi` | The pod's memory |
| `STORAGE_LIMIT` | `8Gi` | The size limit of Docker's `emptyDir` |
| `ENV_FILE` | none | A file of `NAME=value` lines the pod gets as environment variables, as a pool's, through a Secret |
| `HOOKS_DIR` | none | A directory whose files the pod runs as its install hooks, in place of the image's own, to try a hook without building an image |
| `CLUSTER_NAME`, `DOCKER_PORT`, `API_SERVER_PORT` | `session`, `2376`, `6443` | What the pod is given as the kind cluster's name and its ports |
| `TIMEOUT` | `600` | How many seconds `wait`, and `check.sh` for a pod to end, allow |
| `KEEP` | none | `1` makes `check.sh` leave each case's pod for a look |

## Run an image

```sh
cd hack/cluster-pod
export CONTEXT=kind-educates

./cluster-pod.sh create my-pod
./cluster-pod.sh wait my-pod
./cluster-pod.sh client my-pod

kubectl --context "$CONTEXT" --namespace cluster-pod-check exec my-pod-client -- docker version
kubectl --context "$CONTEXT" --namespace cluster-pod-check exec my-pod-client -- kubectl get nodes

./cluster-pod.sh delete my-pod
```

An image for a kind of cluster that needs a key, such as a model
provider's, gets it through `ENV_FILE`, as a pool passes a Secret's value
with `valueFrom`.

## Check an image

```sh
CONTEXT=kind-educates ./check.sh
CONTEXT=kind-educates IMAGE=localhost:5001/cluster-pool/base-cluster-pod-kubernetes-1-35:latest ./check.sh
CONTEXT=kind-educates IMAGE=localhost:5001/cluster-pool/my-kind-cluster-pod:latest ./check.sh ready
```

The base cluster pod image of each Kubernetes version is checked by
naming its local build in `IMAGE`, as
[`images/base-cluster-pod/build.sh`](../../images/base-cluster-pod/README.md#build-it)
pushes it, and an image for a kind of cluster is checked the same way.
Those images, kagent's among them, live in the repository
[`educates/educates-cluster-pod-images`](https://github.com/educates/educates-cluster-pod-images),
which publishes each at `ghcr.io/educates/educates-cluster-pod-images/<kind>`,
the kagent image at `ghcr.io/educates/educates-cluster-pod-images/kagent`,
`:main` until its first release. A local build of one runs from the
cluster's registry on `localhost:5001`, as above.

`check.sh` prints `PASS` or `FAIL` for each check, with what it saw, and
ends with an error when any failed. Its cases:

| Case | What it checks |
| --- | --- |
| `ready` | The pod becomes ready. From the client pod, `docker version` over TLS and `kubectl get nodes` work. Docker refuses a client certificate a stranger CA signed, presented with `curl`, and a client with none, while the same `curl` with the client Secret's certificate gets Docker's version. The kind node's processes are under the pod container's cgroup, and the kubelet's working set for the pod covers the kind node's memory as `docker stats` reports it. A container of the kind node image the pod names in `CLUSTER_POD_KIND_NODE_IMAGE` that reads `/dev/zero` into memory ends `OOMKilled` while the pod stays ready and unrestarted, with no group kill, and the kind cluster still answers, its node Ready, or Ready again within a minute, since its kubelet may report its container runtime down while the pod is short of memory |
| `hooks` | Two install hooks of the check's own run in name order before the ready marker, the first with the pod's arguments, a variable from `ENV_FILE`, and the kind cluster's kubeconfig |
| `hook-fails` | A failing install hook ends the container with its error, the pod never ready, no ready phase in the log, and the hook's phase in the termination message |
| `cluster-fails` | Given a kind CA key that isn't its certificate's, creating the kind cluster fails, with the same outcome and the `create-cluster` phase in the termination message |

The `hooks` and `hook-fails` cases mount their hooks over the image's own,
so for an image built on the base image they check the base image's
entrypoint, not the image's hooks.
