# The base cluster pod images

The cluster pod images every kind of cluster builds on, one for each
Kubernetes version `kubernetes-versions.txt` lists, all built from this
directory's one Dockerfile and entrypoint. Given what the operator gives
a cluster pod, each runs Docker, listening with TLS, and in that Docker a
kind cluster of its Kubernetes version whose API server presents a
certificate signed by the CA the pod is given. It installs nothing. The
[cluster pod image contract](../../docs/cluster-pod-image-contract.md)
says what the pod is given, what an image must do, and how to build an
image for a kind of cluster on one of these.

## Its Kubernetes versions

Each image preloads its own version's kind node image alone, creates its
kind cluster from it without pulling, and carries kubectl of its version,
the one install hooks run. `kubernetes-versions.txt` lists the versions,
one a line, with comments and blank lines allowed: the version, as
`1.37`; its kind node image, by its tag and its digest; and its kubectl
version. It lists 1.35, 1.36 and 1.37, with the node images kind
v0.33.0's release notes give for them, `kindest/node:v1.35.8`, `v1.36.4`
and `v1.37.0`.

```text
1.37 docker.io/kindest/node:v1.37.0@sha256:a1ed56cf... v1.37.4
```

`kubernetes-versions.sh` reads the file for `build.sh`, the Makefile, the
by-hand harness, and the release and end-to-end workflows. Run alone, it
lists the versions, newest last. Given a version, or `newest` for the
newest, it prints that version's settings, one `<name>=<value>` a line:
`version`, as `1.37`; `full_version`, as `v1.37.0`; `image_name`, its
image's name, as `base-cluster-pod-kubernetes-1-37`; `kind_node_image`;
and `kubectl_version`. Given a setting's name after the version, it
prints that setting's value alone. It fails, naming the line, when a
line isn't a version, a node image of that version by its tag and
digest, and a kubectl of that version.

```sh
./kubernetes-versions.sh newest image_name   # base-cluster-pod-kubernetes-1-37
```

To add a version, add its line: the node image that kind's release notes
list for it, for the kind release the Dockerfile installs, by the digest
they give, since they say a node image must be pulled by its digest to
get the one built for that release; and a kubectl release of the same
version. To drop a version, remove its line. A new kind release, in the
Dockerfile's `KIND_VERSION`, comes with node images of its own, so each
line's node image moves to the one its release notes give. The newest
version is the default of `build.sh`, of `make e2e` and of the by-hand
harness, so adding a newer one moves their default to it.

## Build it

```sh
./build.sh                            # the newest version
KUBERNETES_VERSION=1.35 ./build.sh
```

`build.sh` builds the image of the version `KUBERNETES_VERSION` names,
or of the newest version the file lists when it is unset, and fails at
once, naming the versions the file lists, for one it doesn't. It pulls
that version's kind node image, by its digest, for the Docker server's
platform, saves it into `preload/<version>/<os>-<arch>/kind-node-image.tar`,
which Git ignores, builds the image for that platform only, and pushes it
to the Educates local cluster's registry as
`localhost:5001/cluster-pool/base-cluster-pod-kubernetes-<major>-<minor>:latest`:
`localhost:5001/cluster-pool/base-cluster-pod-kubernetes-1-37:latest` for
1.37. Each version's archive is its own, and is saved again only when the
versions file is newer.

| Variable | Default | What it changes |
| --- | --- | --- |
| `KUBERNETES_VERSION` | The newest version the file lists | The Kubernetes version to build, as `1.37`, one the file lists |
| `IMAGE` | `localhost:5001/cluster-pool/base-cluster-pod-kubernetes-<major>-<minor>:latest`, of the version built | The image's name; with `PUSH=digest`, its repository alone, with no tag |
| `TARGET_PLATFORMS` | The Docker server's platform | The platforms to build for, separated by commas, such as `linux/amd64,linux/arm64`; each platform but the host's builds under emulation |
| `BUILDER` | The current Docker context's | The buildx builder; `PUSH=digest` needs one of the docker-container driver, as `docker buildx create` makes |
| `PUSH` | `1` | `0` builds without pushing; `digest` pushes the image to the repository by its digest alone, with no tag, and writes the digest to `DIGEST_FILE` |
| `DIGEST_FILE` | None | With `PUSH=digest`, the file the pushed image's digest is written to |

It needs Docker with the containerd image store, whose `docker save
--platform` saves one platform of an image, and whose image store takes
an image of several platforms. The archive holds that platform's manifest
in place of the index the versions file's digest names, so the image a
cluster pod loads answers to the node image's tag, which the image names
in its settings.

## Its labels

Each image names its Kubernetes version and its kind node image in two
labels, which an image built on it inherits:

| Label | What it is | For 1.37 |
| --- | --- | --- |
| `dev.educates.cluster-pod.kubernetes-version` | The full Kubernetes version of its kind cluster | `v1.37.0` |
| `dev.educates.cluster-pod.kind-node-image` | The kind node image it preloads, by its tag and its digest | `docker.io/kindest/node:v1.37.0@sha256:a1ed56cf...` |

```sh
docker image inspect --format '{{json .Config.Labels}}' \
    localhost:5001/cluster-pool/base-cluster-pod-kubernetes-1-37:latest
```

## The published images

GitHub Actions publish an image for each version the versions file
lists, under `ghcr.io/educates/cluster-pool-educates-operator/`, each a
manifest list of `linux/amd64` and `linux/arm64`:

| Image | Kubernetes version |
| --- | --- |
| `ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-35` | `v1.35.8` |
| `ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-36` | `v1.36.4` |
| `ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-37` | `v1.37.0` |

Each is tagged `:main` from each push to `main`, and from a `v*` tag as
that version, which the operator's release shares, and as `:latest`.
Each platform's image carries the two labels above, its Kubernetes
version and its kind node image:

```sh
docker buildx imagetools inspect --format '{{json .Image}}' \
    ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-37:latest \
  | jq '.["linux/amd64"].config.Labels'
```

Each version is built on each platform natively, on a runner of its
architecture, by `build.sh` with `KUBERNETES_VERSION` and `PUSH=digest`,
so that its preloaded image is its own, with no emulation. A job for each
version then merges its two digests into one manifest list, and fails the
release unless the list holds both platforms and each platform's image
carries the `dev.educates.cluster-pod.kubernetes-version` label the
versions file gives for it.

`ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod`, the
base image of v0.1.0, of Kubernetes 1.35, is no longer published from
v0.2.0: the three images replace it. Its tags, `v0.1.0`, `:latest` and
`:main`, stay as they are, and nothing updates them.

## What it does

`/usr/local/bin/cluster-pod`, the entrypoint, run by `docker-init`, in
order:

1. Fails unless the node runs cgroup v2, and unless the four variables
   the contract names and `CLUSTER_POD_KIND_NODE_IMAGE`, which the image
   sets, are set.
2. Enters a cgroup namespace rooted at the container's own cgroup and
   mounts cgroup2 again, so that Docker's containers go under the pod's
   cgroup, where the kubelet counts and limits them.
3. Clears `memory.oom.group` on the container's cgroup and gives its own
   processes, Docker's among them, an `oom_score_adj` of -999, so that at
   the pod's memory limit the kernel kills one process rather than the
   whole pod.
4. Starts Docker through the image's `dind`, on its local socket and on
   the Docker port with TLS and client certificates verified, its data
   root on `/var/lib/docker`, its networks in `10.219.0.0/24` and
   `10.220.0.0/16`, away from Docker Desktop's `172.17`, the Educates
   local cluster's `172.18`, and the `10.96` and `10.244` ranges of both
   the outer and the kind cluster.
5. Loads every archive of `/opt/cluster-pod/preload/docker/` into Docker.
6. Creates the kind cluster from `/usr/local/lib/cluster-pod/kind-config.yaml`
   and the kind node image `CLUSTER_POD_KIND_NODE_IMAGE` names, with the
   contract's name, API server address and port, certificate names and
   CA mounts set over it, and checks that the API server presents a
   certificate for the Service's DNS name signed by the given CA.
7. Runs each file of `/usr/local/lib/cluster-pod/install.d/`, the install
   hook, empty in this image.
8. Writes `/run/cluster-pod/ready`, the readiness probe's marker.

It records when each phase starts in `/run/cluster-pod/phases`, as
`<phase> <seconds since the epoch>` lines, and lives as long as Docker
does, ending with an error if Docker stops on its own. When a step fails
it ends with an error, naming the phase in its log and in the pod's
termination message. Docker's log is `/var/log/dockerd.log` in the pod.

A cluster pod is ready about half a minute after its creation on the
Educates local cluster, the image already on the node, and the three
images take the same time, within the spread of one image's own pods.
Docker answers in under a second, and the rest goes to loading the kind
node image and creating the cluster. Over pods created one at a time,
the median and range of the time to ready, and the median of each of
the two long phases, are:

| Image | Pods | Ready after its creation | Loading the kind node image | Creating the cluster |
| --- | --- | --- | --- | --- |
| 1.35, `kindest/node:v1.35.8` | 8 | 31 s, from 29 to 37 s | 3.7 s | 26.0 s |
| 1.36, `kindest/node:v1.36.4` | 8 | 31 s, from 29 to 33 s | 3.4 s | 26.0 s |
| 1.37, `kindest/node:v1.37.0` | 20 | 31 s, from 29 to 37 s | 3.7 s | 26.4 s |

## Its settings

Beside the contract's variables, which the operator sets, a pool may set
these, which keep their defaults otherwise.

| Variable | Default | What it is |
| --- | --- | --- |
| `CLUSTER_POD_KIND_NODE_IMAGE` | The kind node image the image preloads, by its tag, as `docker.io/kindest/node:v1.37.0` for 1.37 | The kind node image the cluster is created from, which must be preloaded |
| `CLUSTER_POD_DOCKER_BRIDGE_IP` | `10.219.0.1/24` | Docker's default bridge |
| `CLUSTER_POD_DOCKER_ADDRESS_POOL` | `base=10.220.0.0/16,size=24` | Where Docker's other networks, kind's among them, come from |
| `CLUSTER_POD_DOCKER_MTU` | `1400` | The MTU of Docker's networks, the one Educates gives a session's Docker |

## Check it

[`hack/cluster-pod/`](../../hack/cluster-pod/README.md) runs the image as
a cluster pod without the operator, and checks it against the contract.
