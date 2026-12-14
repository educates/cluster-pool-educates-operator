# The base cluster pod image

The cluster pod image every kind of cluster builds on. Given what the
operator gives a cluster pod, it runs Docker, listening with TLS, and in
that Docker a kind cluster whose API server presents a certificate signed
by the CA the pod is given. It installs nothing. The
[cluster pod image contract](../../docs/cluster-pod-image-contract.md)
says what the pod is given, what an image must do, and how to build an
image for a kind of cluster on this one.

## Build it

```sh
./build.sh
```

`build.sh` pulls the images of `preload/docker-images.txt`, the kind node
image alone, for the Docker server's platform, saves them into
`preload/<os>-<arch>/docker-images.tar`, which Git ignores, builds the
image for that platform only, and pushes it to
`localhost:5001/cluster-pool/base-cluster-pod:latest`, the Educates local
cluster's registry. It saves the archive again only when the list is
newer.

| Variable | Default | What it changes |
| --- | --- | --- |
| `IMAGE` | `localhost:5001/cluster-pool/base-cluster-pod:latest` | The image's name; with `PUSH=digest`, its repository alone, with no tag |
| `TARGET_PLATFORMS` | The Docker server's platform | The platforms to build for, separated by commas, such as `linux/amd64,linux/arm64`; each platform but the host's builds under emulation |
| `BUILDER` | The current Docker context's | The buildx builder; `PUSH=digest` needs one of the docker-container driver, as `docker buildx create` makes |
| `PUSH` | `1` | `0` builds without pushing; `digest` pushes the image to the repository by its digest alone, with no tag, and writes the digest to `DIGEST_FILE` |
| `DIGEST_FILE` | None | With `PUSH=digest`, the file the pushed image's digest is written to |

It needs Docker with the containerd image store, whose `docker save`
keeps an image's index and saves one platform of it, and whose image store
takes an image of several platforms.

## The published image

GitHub Actions publish the image at
`ghcr.io/jorgemoralespou/cluster-pool-educates-operator/base-cluster-pod`
for amd64 and arm64: `:main` from each push to `main`, and from a `v*`
tag that version, which the operator's release shares, and `:latest`.
Each platform is built natively, on a runner of its architecture, by
`build.sh` with `PUSH=digest`, so that its preloaded images are its own,
and a last job merges the two digests into one manifest list, with no
emulation.

## What it does

`/usr/local/bin/cluster-pod`, the entrypoint, run by `docker-init`, in
order:

1. Fails unless the node runs cgroup v2, and unless the four variables
   the contract names are set.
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
6. Creates the kind cluster from `/usr/local/lib/cluster-pod/kind-config.yaml`,
   with the contract's name, API server address and port, certificate
   names and CA mounts set over it, and checks that the API server
   presents a certificate for the Service's DNS name signed by the given
   CA.
7. Runs each file of `/usr/local/lib/cluster-pod/install.d/`, the install
   hook, empty in this image.
8. Writes `/run/cluster-pod/ready`, the readiness probe's marker.

It records when each phase starts in `/run/cluster-pod/phases`, as
`<phase> <seconds since the epoch>` lines, and lives as long as Docker
does, ending with an error if Docker stops on its own. When a step fails
it ends with an error, naming the phase in its log and in the pod's
termination message. Docker's log is `/var/log/dockerd.log` in the pod.

A cluster pod of this image is ready 29 to 35 s after its creation on
the Educates local cluster, the image already on the node: Docker
answers in under a second, loading the kind node image takes about 3.5 s
and creating the cluster about 26 s.

## Its settings

Beside the contract's variables, which the operator sets, a pool may set
these, which keep their defaults otherwise.

| Variable | Default | What it is |
| --- | --- | --- |
| `CLUSTER_POD_KIND_NODE_IMAGE` | `docker.io/kindest/node:v1.35.0` | The kind node image the cluster is created from, which must be preloaded |
| `CLUSTER_POD_DOCKER_BRIDGE_IP` | `10.219.0.1/24` | Docker's default bridge |
| `CLUSTER_POD_DOCKER_ADDRESS_POOL` | `base=10.220.0.0/16,size=24` | Where Docker's other networks, kind's among them, come from |
| `CLUSTER_POD_DOCKER_MTU` | `1400` | The MTU of Docker's networks, the one Educates gives a session's Docker |

## Check it

[`hack/cluster-pod/`](../../hack/cluster-pod/README.md) runs the image as
a cluster pod without the operator, and checks it against the contract.
