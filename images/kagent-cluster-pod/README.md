# The kagent cluster pod image

The cluster pod image of the kagent kind of cluster, the first kind of
cluster the operator serves, and the first image built on the
[base cluster pod image](../base-cluster-pod/README.md). A cluster pod of
it runs, in its Docker, a kind cluster created as the six kagent labs
create theirs, A01, A02, A03, B01, B02 and C01, with kagent 1.0.2 and Agent
Substrate 1.0.0 installed and running, from charts and images in the
image: it pulls nothing from outside the pod. A session of any of the six
labs finds its cluster ready, and the lab's own setup, which skips the
cluster and the kagent install when it finds them, runs from the session
as it does today.

## What it adds to the base image

It keeps the [cluster pod image contract](../../docs/cluster-pod-image-contract.md)
through the base image's entrypoint, and adds the three things an image for
a kind of cluster may add, and nothing of the contract.

- **A kind configuration**, `/usr/local/lib/cluster-pod/kind-config.yaml`,
  the labs' `workshop/cluster/kind-config.yaml`: containerd reading
  registry hosts from `/etc/containerd/certs.d`; the feature gates
  `ClusterTrustBundle`, `ClusterTrustBundleProjection` and
  `PodCertificateRequest`; and `certificates.k8s.io/v1beta1` served, with
  no alpha API. It leaves out the labs' patch that adds `docker` to the API
  server's certificate, which targets kubeadm's `v1beta2` configuration.
  kind v0.33.0 never renders that version, so the patch never applied; the
  entrypoint names the pod's Service in the certificate instead.
- **Preloaded images**, at the versions the labs use.
  - In Docker, beside the base image's kind node: `python:3.12-slim` and
    `ghcr.io/astral-sh/uv:latest`, kmcp's Python template, which B01 and
    B02 build their MCP servers from with `kmcp build`, and `registry:2`,
    the `kind-registry` container A03's session runs and pushes skills
    to. They are in `preload/docker-images.txt`.
  - For the kind node, the 17 images of `preload/node-images.txt`:
    kagent's, Agent Substrate's, the PostgreSQL kagent installs, and
    kmcp's controller and the transport adapter its MCP servers run, which
    B01 and B02 install. An image a chart pins by digest is pinned by the
    same digest.
- **Install hooks**, in `/usr/local/lib/cluster-pod/install.d/`.
  - `10-node-images` imports the node's images into its containerd,
    keeping only their unpacked layers, names each image pinned by digest
    by its digest too, as the kubelet looks it up, and fails the pod
    unless the node finds every image of the list.
  - `20-kagent` runs `kagent install`, as the labs' `prepare-cluster.sh`
    does, with a CLI configuration that names `/opt/cluster-pod/charts`
    as the repository of every chart. The kagent CLI installs a chart as
    `<repository>/<chart name>`, which Helm takes as a local chart, so the
    six charts, `kagent-crds` and `kagent` 1.0.2, `substrate-crds`,
    `substrate`, `substrate-atelet` and `substrate-podcert` 1.0.0, come
    from the image. It then logs the images the kubelet pulled, if any.

The image also holds what the hooks run: Helm v4.3.3, which the kagent
CLI runs, and the kagent CLI v1.0.2, each checked against its release's
checksum, and the six charts, pulled by version at build time.

What it doesn't preload, and why:

- `ghcr.io/kagent-dev/kagent/golang-adk`, every Agent's harness, which
  Substrate's node agent pulls into a cache of its own, not containerd's,
  when the first Agent starts, in about 6 to 7 s.
- What A02's and A03's sessions fetch as they start or as their
  instructions run: A02's Gateway API manifests, kgateway's charts and its
  two images from `cr.kgateway.dev`, and httpbin's and curl's images; and
  A03's httpbin, nginx and curl images from Docker Hub.

## Build it

Build and push the base image first, with
[`images/base-cluster-pod/build.sh`](../base-cluster-pod/README.md), then:

```sh
./build.sh
```

`build.sh` pulls the images of each list in `preload/` for the Docker
server's platform and saves each list into `preload/<os>-<arch>/<list>.tar`,
which Git ignores, again only when the list is newer than its archive. It
builds the image on the base image for that platform only, and pushes it to
`localhost:5001/cluster-pool/kagent-cluster-pod:latest`, the Educates local
cluster's registry. The image's build pulls Helm, the kagent CLI and the
charts.

| Variable | Default | What it changes |
| --- | --- | --- |
| `IMAGE` | `localhost:5001/cluster-pool/kagent-cluster-pod:latest` | The image's name |
| `BASE_IMAGE` | `localhost:5001/cluster-pool/base-cluster-pod:latest` | The base cluster pod image it builds on |
| `TARGET_PLATFORMS` | The Docker server's platform | The platforms to build for, separated by commas, such as `linux/amd64,linux/arm64`; each platform but the host's builds under emulation, and the base image must have them all |
| `BUILDER` | The current Docker context's | The buildx builder |
| `PUSH` | `1` | `0` builds without pushing |

Like the base image's, it needs Docker with the containerd image store,
whose `docker save` keeps an image's index, and with it the digest a chart
pins, while holding only the platform pulled.

## Its settings

A kagent pool passes these as its own environment variables, beside the
base image's settings, which keep their defaults.

| Variable | Default | What it is |
| --- | --- | --- |
| `OPENAI_API_KEY` | None | The model provider's key, which `kagent install` requires and keeps in kagent's Secret `kagent-openai`. A pool passes it from a Secret in the cluster pods' namespace with `valueFrom`, never in the image |
| `KAGENT_PROVIDER` | `OpenAI` | kagent's default model provider, `kagent install --provider` |
| `KAGENT_VALUES` | Empty | Values for kagent's chart, as YAML |
| `KAGENT_ATELET_VALUES` | A03's | Values for Substrate's node agent, as YAML. By default a skill image on `localhost:5001`, which A03's session pushes to its `kind-registry` container, is pulled from `kind-registry:5000`, for every lab |

A pool for a Site's kagent labs passes the workshop key of the Site's LLM
gateway, from a copy of its Secret in the cluster pods' namespace, and
values naming the gateway and the model it serves, as the labs'
`prepare-cluster.sh` does, in its template's `env`:

```yaml
    env:
      - name: OPENAI_API_KEY
        valueFrom:
          secretKeyRef:
            name: llm-workshop-key
            key: WORKSHOP_LLM_KEY
      - name: KAGENT_VALUES
        value: |
          providers:
            default: openAI
            openAI:
              provider: OpenAI
              model: workshop-model
              config:
                baseUrl: http://llm-gateway.<ingress domain>/v1
```

## The kagent pool

The kagent pool's cluster pods are sized from what the six labs used,
each on a cluster pod of the same install. How a pool is written, with
these sizes as its example, is in
[writing a cluster pool](../../docs/writing-a-cluster-pool.md).

| Setting | Value | Why |
| --- | --- | --- |
| Warm and maximum, on the `cluster-pool` test cluster | Warm 1, maximum 2 | One ready cluster pod for the next session and room for a second |
| CPU | Request 1, limit 4 | The install peaks at 1.1 to 1.8 cores, a session at 0.3 to 1.2, idle at a median of 0.13 |
| Memory | Request 3.25 GiB, limit 6 GiB | The working set peaked at 3.17 GiB, in B02, which the request covers; the limit, nearly twice that peak, held in all six labs, with the page cache filling up to it |
| Docker storage | 12 GiB | Docker's data peaked at 6.8 GiB as the kubelet counts it and 8.6 GiB by `du`, in B02 |
| Startup timeout | 5 minutes | About twice the slowest pod measured |

## Time to ready

Run by `check.sh` on an Educates local cluster of one node of 8 CPU, on
Docker Desktop on Apple silicon, two cluster pods of this image were ready
129 s and 124 s after their creation, the first pulling the image, 1.68 GB,
from the local registry in about 4 s. From the image's phase marks, in
seconds:

| Phase | First pod | Second pod |
| --- | --- | --- |
| Docker answers | 0.3 | 0.3 |
| Loading the kind node, Python, uv and registry images into Docker | 4.4 | 4.5 |
| Creating the kind cluster, to its control plane ready | 31.9 | 32.6 |
| `10-node-images`: importing the 17 node images | 17.3 | 18.7 |
| `20-kagent`: `kagent install`, kagent and Agent Substrate | 69.1 | 67.5 |
| **Container start to ready** | **123.1** | **123.6** |
| Pod creation to ready, by the API server | 129 | 124 |

That is well within the kagent pool's 5 minute startup timeout. A pod that
starts while the node is busy, with another cluster pod's install or a
session's build, takes longer: up to 152 s was measured for the same
install on a busy node.

## Check it

`check.sh` runs the image as a cluster pod with
[`hack/cluster-pod/`](../../hack/cluster-pod/README.md), at the kagent
pool's sizes, with a NetworkPolicy that refuses every connection out of the
pod, so that it can install only from what is in the image. It deletes the
pod once checked, unless `KEEP=1`, prints `PASS` or `FAIL` for each check,
and ends with an error when any failed.

```sh
CONTEXT=kind-educates NAMESPACE=cluster-pool-kagent-check ./check.sh
```

It takes `hack/cluster-pod/`'s variables, `CONTEXT` required, with the
kagent pool's sizes as its defaults, and `STARTUP_TIMEOUT`, the pool's
startup timeout in seconds, 300. Its checks:

| Check | What it checks |
| --- | --- |
| Ready | The pod becomes ready within the startup timeout; its time to ready is printed, split by the image's phases |
| kagent and Agent Substrate run | Every Deployment, DaemonSet and StatefulSet in `kagent`, `ate-system` and `podcertificate-controller-system` is ready, `kagent-controller` and `atelet` among them |
| Nothing pulled | The kind cluster has no `Pulling` event |
| Nothing reached | From the pod, `https://ghcr.io/v2/` doesn't answer, while from another pod it does |
| The pinned charts | Helm's releases are `kagent-crds` and `kagent` 1.0.2 and `substrate-crds`, `substrate`, `substrate-atelet` and `substrate-podcert` 1.0.0, installed with Helm v4.3.3 and the kagent CLI v1.0.2 |
| The labs' images | The pod's Docker has the kind node, `python:3.12-slim`, `uv` and `registry:2`, and the kind node finds the 17 images the labs' cluster runs |
| The labs' cluster | containerd's `config_path`, the three feature gates, the runtime configuration and Kubernetes v1.35.0 |
| A03's registry | Substrate's node agent runs with `--localhost-registry-replacement=kind-registry:5000` |
| The pool's model | kagent's `default-model-config` names the model and gateway URL the pod was given, and `kagent-openai` holds its key |

The check's lists of images come from what the labs set and pull, not from
the image's own lists, so a list edited by mistake fails the check.
