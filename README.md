# cluster pool Educates operator

An operator installed beside [Educates](https://educates.dev) 4 that keeps
pools of cluster pods, each a kind cluster in its own Docker, and hands
one to the session that claims it. The session stays small, with no
Docker of its own, and opens onto a cluster that is already running and
already has what its Workshop needs installed.

A Platform administrator keeps one cluster pool for each kind of
cluster. A Workshop author adds a cluster claim to a Workshop's
`session.objects`, and each session of that Workshop gets a cluster pod
of its own, used by that session alone and destroyed when it ends.

The vocabulary is in [`GLOSSARY.md`](GLOSSARY.md), and the decisions
behind the design are in [`docs/adr/`](docs/adr/): why the cluster lives
outside the session
([ADR 0001](docs/adr/0001-clusters-live-outside-sessions-and-serve-one-session.md)),
and why the operator mints every certificate
([ADR 0002](docs/adr/0002-the-operator-mints-every-certificate.md)).
What a cluster pod image must do is in
[the cluster pod image contract](docs/cluster-pod-image-contract.md),
how a Platform administrator writes a cluster pool is in
[Writing a cluster pool](docs/writing-a-cluster-pool.md), how a
cluster claim is bound and what its Secret holds is in
[Cluster claims and their Secrets](docs/cluster-claims.md), and how a
Workshop author writes a Workshop that claims a cluster, and sets the
training portal that hosts it, is in
[Writing a Workshop that claims a cluster](docs/writing-a-workshop-that-claims-a-cluster.md).

## Repository layout

| Path | What it holds |
| --- | --- |
| `api/v1alpha1/` | The API group `clusterpool.operators.educates.dev`, version `v1alpha1` |
| `cmd/` | The operator's manager |
| `internal/controller/` | The reconcilers and their envtest suite |
| `internal/pki/` | The CAs and certificates the operator mints for cluster pods |
| `charts/cluster-pool-educates-operator/` | The Helm chart, the only way to install the operator, with the generated CRDs and RBAC |
| `images/base-cluster-pod/` | The base cluster pod images, one for each Kubernetes version its `kubernetes-versions.txt` lists, which the end-to-end suite runs and each kind of cluster's image builds on. The images of the kinds of cluster, kagent's among them, live in the repository [`educates/educates-cluster-pod-images`](https://github.com/educates/educates-cluster-pod-images) |
| `hack/cluster-pod/` | Scripts that run a cluster pod image as the operator runs one, with certificates they mint, and check an image against the cluster pod image contract |
| `hack/lab-sessions/` | Scripts that drive a lab's session as a Learner would and time it, which validate the kagent labs on the operator |
| `test/e2e/` | The end-to-end suite, run on a kind cluster of its own |
| `.github/workflows/` | The gate, the release and the end-to-end job GitHub Actions run |

## Requirements

Go 1.27, Docker, Helm and `kubectl`, and kind for the end-to-end suite.
Installing the published chart needs a cluster that can pull from GHCR.
Installing a local build needs a cluster that can pull from the registry
the image is pushed to: an Educates local cluster, made with `educates
create-cluster`, pulls from its registry on `localhost:5001`.

## Build

```sh
make build                 # the manager binary, in bin/manager
make docker-build          # the operator image, for the host's platform
make docker-push           # pushes it
```

The image is `localhost:5001/cluster-pool/operator:latest` unless `IMG`
names another, as in `make docker-build docker-push
IMG=localhost:5001/cluster-pool/operator:dev`. Images built locally build
for the host's platform alone. A multiarch image is built and pushed only when
asked for, by naming its platforms:

```sh
make docker-buildx TARGET_PLATFORMS=linux/amd64,linux/arm64
```

The Dockerfile's builder runs on the build host's platform and
cross-compiles, so no architecture runs under QEMU.

## Generate

```sh
make generate              # DeepCopy implementations of the API types
make manifests             # CRDs and RBAC, into the chart
```

`make manifests` writes the CRDs into the chart's `crds/` and the
ClusterRole the reconcilers' `+kubebuilder:rbac` markers ask for into
its `templates/rbac/role.yaml`, which the chart binds to the operator's
ServiceAccount. The markers that name the cluster pods' namespace,
`cluster-pool-pods`, go into a Role in the same file, whose namespace the
chart takes from `clusterPods.namespace`. There is no kustomize tree.
Commit what they generate.

## Test

```sh
make test                  # the envtest suite
make lint                  # golangci-lint
```

`make test` regenerates, formats and vets the code, downloads the API
server and etcd binaries for envtest into `bin/` the first time, and
runs the suite with Ginkgo. envtest runs a real API server, with the
chart's CRDs installed, but no kubelet and no garbage collector. It also
serves Educates' WorkshopEnvironment and WorkshopSession CRDs, which the
operator reads to admit a claim, vendored in
`internal/controller/testdata/crds/educates/` from the Educates commit
the Makefile's `EDUCATES_REF` names; `make vendor-educates-crds`
refreshes them.

`make run` runs the operator against the current kubeconfig's context,
without leader election, with its cluster pods in `cluster-pool-pods`,
which must exist.

### The end-to-end suite

```sh
make e2e                   # the end-to-end suite, on a kind cluster of its own
make e2e E2E_KUBERNETES_VERSION=1.35
```

The end-to-end suite checks on a real cluster what envtest cannot: that a
session's pod given a claim's Secret runs `kubectl get nodes` and `docker
version` over TLS against its cluster pod; that a pod in the workshop
namespace without the session's label reaches neither the Docker port nor
the API server port; that deleting the namespace that owns a claim removes
the claim, its Secret and its cluster pod within two minutes, and the pool
returns to its warm count; and that the sweep deletes the cluster pod of a
claim deleted with its finalizer stripped. It runs a pool of the base
cluster pod image of one Kubernetes version, and checks that the claimed
kind cluster's node reports that version, from the session's pod, whose
kubectl is the image's own. It makes the WorkshopEnvironment,
WorkshopSession and session namespace Educates would, as the envtest
suite does. `make test` leaves it out.

`make e2e` creates the kind cluster `cluster-pool-e2e`, builds the
operator image and the base cluster pod image of `E2E_KUBERNETES_VERSION`
for the host's platform, by default of the newest version
[`kubernetes-versions.txt`](images/base-cluster-pod/README.md#its-kubernetes-versions)
lists, loads them into it with kind, installs Educates' two CRDs and the
chart, and runs the suite. The e2e kind cluster, where the operator runs,
is created from kind's default node image, whichever version its cluster
pods run. With the images' layers in Docker's build cache it takes about
three minutes, two of them the suite's. The cluster's kubeconfig is a
file of its own, `bin/e2e/kubeconfig`: nothing reads or writes the
default kubeconfig or changes its current context. kind's own network
plugin, kindnetd, enforces the NetworkPolicies the suite checks.

`make e2e` deletes the cluster when it ends, unless `E2E_KEEP_CLUSTER=1`
keeps it, passed or failed. On a kept cluster, `make test-e2e` runs the
suite again, `make e2e-images e2e-deploy` loads and installs a changed
operator first, and `make e2e-cluster-delete` deletes the cluster. The
suite's pool on a kept cluster keeps the image it was made with, so
another Kubernetes version needs a cluster of its own:

```sh
make e2e E2E_KEEP_CLUSTER=1
kubectl --kubeconfig bin/e2e/kubeconfig get clusterpools,pods --all-namespaces
make test-e2e
make e2e-cluster-delete
```

| Variable | Default | What it changes |
| --- | --- | --- |
| `E2E_CLUSTER` | `cluster-pool-e2e` | The kind cluster's name |
| `E2E_KUBECONFIG` | `bin/e2e/kubeconfig` | The file kind writes the cluster's kubeconfig to, and the suite, `kubectl` and Helm read it from |
| `E2E_KUBERNETES_VERSION` | The newest version `kubernetes-versions.txt` lists | The Kubernetes version of the base cluster pod image the suite runs and checks, as `1.37`, one the file lists |
| `E2E_OPERATOR_IMG` | `cluster-pool/operator:e2e` | The operator image built and loaded |
| `E2E_CLUSTER_POD_IMG` | `cluster-pool/base-cluster-pod-kubernetes-<major>-<minor>:e2e`, of `E2E_KUBERNETES_VERSION` | The base cluster pod image built and loaded |
| `E2E_KEEP_CLUSTER` | `0` | `1` keeps the cluster when `make e2e` ends |

### The kagent labs

The six kagent labs are checked by hand on an Educates local cluster,
each from its unchanged instructions on a cluster pod the operator hands
out, with a session waiting on a pool with no warm pod and on a full one,
and a session's end freeing its cluster pod.
[Validating the kagent labs on the operator](docs/validation/kagent-labs.md)
gives the steps.

## CI and releases

```sh
make ci                    # everything the gate runs
```

`make ci` fails when what `make manifests`, `make generate` and `make
fmt` write differs from what is committed, then vets and builds the
code, runs the envtest suite and golangci-lint, and lints and renders the
chart with `make chart-lint`. GitHub Actions run it on every pull request
and push to `main`, in `.github/workflows/ci.yaml`, and run the
end-to-end suite, `make e2e`, on `main` and on `v*` tags, in
`.github/workflows/e2e.yaml`. That workflow runs it once for each
Kubernetes version `kubernetes-versions.txt` lists, in parallel, each in
a job named by its version with a kind cluster of its own, and one
version's failure doesn't cancel the others', so a run shows every
version that fails.

`.github/workflows/release.yaml` runs the gate again, then publishes to
GHCR:

| What | Where | Tags |
| --- | --- | --- |
| The operator image, for amd64 and arm64 | `ghcr.io/educates/cluster-pool-educates-operator` | `main` from each push to `main`; a `v*` tag's own and `latest` |
| The base cluster pod image of Kubernetes 1.35, for amd64 and arm64 | `ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-35` | The same as the operator's |
| The base cluster pod image of Kubernetes 1.36, for amd64 and arm64 | `ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-36` | The same as the operator's |
| The base cluster pod image of Kubernetes 1.37, for amd64 and arm64 | `ghcr.io/educates/cluster-pool-educates-operator/base-cluster-pod-kubernetes-1-37` | The same as the operator's |
| The chart | `oci://ghcr.io/educates/charts/cluster-pool-educates-operator` | A `v*` tag's version, without its `v` |

A release is a `v*` tag pushed, such as `v0.2.0`: every image is
published as `v0.2.0` and `latest`, the chart is packaged as version
`0.2.0` with the appVersion `v0.2.0`, the operator image's tag it runs,
and a GitHub Release carries the chart. The operator image cross-compiles
for both architectures. Each base cluster pod image is built natively on
a runner of each architecture, each with its own preload, and the two are
merged into one manifest list, which the release checks for both
architectures and its Kubernetes version label, as the base images'
[README](images/base-cluster-pod/README.md#the-published-images) says.
The three replace `base-cluster-pod`, which is no longer published from
v0.2.0.

## Install

Install the published chart of a release in a namespace of its own,
naming the release's version without its `v`:

```sh
helm install cluster-pool oci://ghcr.io/educates/charts/cluster-pool-educates-operator \
  --version <version> \
  --namespace cluster-pool-system --create-namespace
```

It runs the operator image of its release,
`ghcr.io/educates/cluster-pool-educates-operator`, tagged as the
release: an empty `image.tag` means the chart's appVersion.

### From a local build

The chart in this repository installs an operator image built locally.
Push the image to the cluster's registry, then install the chart, naming
the image's repository and tag:

```sh
make docker-build docker-push IMG=localhost:5001/cluster-pool/operator:dev

helm install cluster-pool charts/cluster-pool-educates-operator \
  --namespace cluster-pool-system --create-namespace \
  --set image.repository=localhost:5001/cluster-pool/operator \
  --set image.tag=dev
```

With `--set image.tag=main` and no repository, the same chart runs the
operator image each push to `main` publishes, pulled every time.

### What the chart installs

The chart installs, in the release's namespace, the operator's
Deployment, one replica with leader election, its ServiceAccount and a
Role for its Lease, and binds it the generated ClusterRole, and the
generated Role in the cluster pods' namespace, which lets it manage the
cluster pods, their Services, NetworkPolicies and Secrets there alone.
The ClusterRole also lets it read and create Secrets in any namespace,
since it writes each claim's Secret in the claim's workshop namespace,
which is not known in advance, and read namespaces and Educates'
WorkshopEnvironments and WorkshopSessions, which it checks a claim
against before it binds it. The operator needs Educates 4, and with it
those two CRDs, installed first: without them it logs that a CRD should
be installed, and exits after two minutes.

The chart also creates the cluster pods' namespace, `cluster-pool-pods`
unless `clusterPods.namespace` names another, labelled
`pod-security.kubernetes.io/enforce: privileged`, since every cluster
pod is privileged. That namespace must differ from the release's, and
the chart refuses to install otherwise.

Educates' session manager creates a Workshop's session objects as
itself, so the chart installs a ClusterRole, labelled
`rbac.educates.dev/extends-workshop-permissions: "true"`, that lets it
create, read and delete ClusterClaims and nothing else. Educates
aggregates every ClusterRole with that label into its session manager's,
so a Workshop can declare its claim among its session objects with no
RBAC of its own. On a cluster without Educates the ClusterRole grants
nothing.

Check that the operator runs and holds its Lease, and that the cluster
pods' namespace is privileged:

```sh
kubectl get deployment,lease --namespace cluster-pool-system
kubectl get namespace cluster-pool-pods --show-labels
```

### Chart values

| Value | Default | What it sets |
| --- | --- | --- |
| `image.repository` | `ghcr.io/educates/cluster-pool-educates-operator` | The operator image's repository |
| `image.tag` | The chart's appVersion | The operator image's tag |
| `image.pullPolicy` | `Always` for `latest` and `main`, `IfNotPresent` otherwise | The operator image's pull policy |
| `imagePullSecrets` | `[]` | Secrets for pulling the operator image |
| `clusterPods.namespace` | `cluster-pool-pods` | The cluster pods' namespace, which the chart creates |
| `clusterPods.sweepInterval` | `1m` | How often the operator deletes each claimed cluster pod whose cluster claim is gone |
| `clusterClaims.releaseTimeout` | `2m` | How long a cluster claim being deleted waits, at most, for its release to delete its cluster pod |
| `resources`, `nodeSelector`, `tolerations`, `affinity` | empty | The operator pod's resources and scheduling |

### Uninstall

```sh
helm uninstall cluster-pool --namespace cluster-pool-system
kubectl delete namespace cluster-pool-system
```

Uninstalling deletes the cluster pods' namespace, and with it every
cluster pod in it. Helm leaves the release's namespace, which the second
command deletes.

Each cluster claim carries the operator's finalizer
`clusterpool.operators.educates.dev/release`, which only the operator
removes, so uninstall it once no session holds a claim. A claim deleted
after the operator is gone waits for good, until its finalizer is
removed by hand:

```sh
kubectl patch clusterclaim lab-kagent-w01-x7k2 --namespace lab-kagent-w01 \
  --type json --patch '[{"op": "remove", "path": "/metadata/finalizers"}]'
```

## License

The operator, its chart and the base cluster pod image are licensed under
the Apache License, Version 2.0, in [LICENSE](LICENSE).
