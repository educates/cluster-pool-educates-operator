# cluster pool Educates operator

An operator installed beside [Educates](https://educates.dev) 4 that keeps
pools of cluster pods, each a kind cluster in its own Docker, and hands
one to the Workshop session that claims it. The session stays small,
with no Docker of its own, and opens onto a cluster that is already
running and already has what its Workshop needs installed.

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
[Writing a cluster pool](docs/writing-a-cluster-pool.md), and how a
cluster claim is bound and what its Secret holds is in
[Cluster claims and their Secrets](docs/cluster-claims.md).

## Repository layout

| Path | What it holds |
| --- | --- |
| `api/v1alpha1/` | The API group `clusterpool.operators.educates.dev`, version `v1alpha1` |
| `cmd/` | The operator's manager |
| `internal/controller/` | The reconcilers and their envtest suite |
| `internal/pki/` | The CAs and certificates the operator mints for cluster pods |
| `charts/cluster-pool-educates-operator/` | The Helm chart, the only way to install the operator, with the generated CRDs and RBAC |
| `images/` | The cluster pod images |
| `hack/proof/` | Scripts that do by hand, on a local cluster, what the operator does |

## Requirements

Go 1.27, Docker, Helm and `kubectl`. Installing needs a cluster that can
pull from the registry the image is pushed to: an Educates local cluster,
made with `educates create-cluster`, pulls from its registry on
`localhost:5001`.

## Build

```sh
make build                 # the manager binary, in bin/manager
make docker-build          # the operator image, for the host's platform
make docker-push           # pushes it
```

The image is `localhost:5001/cluster-pool/operator:latest` unless `IMG`
names another, as in `make docker-build docker-push
IMG=localhost:5001/cluster-pool/operator:dev`. Images build for the
host's platform alone. A multiarch image is built and pushed only when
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

## Install

Push the image to the cluster's registry, then install the chart in a
namespace of its own:

```sh
make docker-build docker-push IMG=localhost:5001/cluster-pool/operator:dev

helm install cluster-pool charts/cluster-pool-educates-operator \
  --namespace cluster-pool-system --create-namespace \
  --set image.tag=dev
```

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
| `image.repository` | `localhost:5001/cluster-pool/operator` | The operator image's repository |
| `image.tag` | `latest` | The operator image's tag |
| `image.pullPolicy` | `Always` for `latest`, `IfNotPresent` otherwise | The operator image's pull policy |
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
