# Cluster pool

The vocabulary of the cluster pool Educates operator, which keeps
Kubernetes clusters outside Educates sessions and hands one to each
session that claims one. Terms only: the decisions are in
[`docs/adr/`](docs/adr/).

## Language

### Educates

Educates' own terms, defined here where this project relies on them.

**Workshop**:
The definition of a piece of training content, which Educates runs as
workshop environments and their sessions. A template, not a running
thing.

**Workshop environment**:
A deployed instance of a Workshop, which hosts that Workshop's sessions.
Its workshop namespace bears its name.

**Workshop namespace**:
The namespace of a workshop environment, named after it, where its
sessions' workshop pods run and where a session's cluster claim is made.

**Session**:
One Learner's live instance of a Workshop, in a workshop environment. A
session holds at most one cluster claim.
_Avoid_: workshop session, except for Educates' WorkshopSession resource

**Session namespace**:
The namespace Educates creates for one session, apart from the workshop
namespace. It owns the session's session objects, wherever they are
created, so they go when it goes.

**Session object**:
A resource a Workshop declares in `session.objects`, which Educates
creates with each session, reserved sessions included. A cluster claim is
one.

**Workshop pod**:
The pod that runs a session's terminals and dashboard, in the workshop
namespace.

**Learner**:
The person who works through a Workshop in a session.
_Avoid_: attendee, student, user

**Workshop author**:
The person who writes a Workshop, and with it the Workshop's cluster
claim.
_Avoid_: user

**Platform administrator**:
The person who installs and runs Educates, and this operator beside it,
on a cluster, and who writes its cluster pools.
_Avoid_: admin, cluster operator, user

### Cluster pools

**Kind of cluster**:
A category of Kubernetes cluster a Workshop can claim, such as a kind
cluster with kagent and Agent Substrate installed. Each has a cluster pod
image and a cluster pool of its own.
_Avoid_: cluster type, flavour. Not a Kubernetes resource kind, and not
kind, the tool that runs Kubernetes in Docker

**Cluster pool**:
The cluster pods of one kind of cluster, kept between a warm count and a
hard maximum. A ClusterPool resource declares one.
_Avoid_: warm pool, pool of sessions

**Cluster pod**:
A privileged pod that runs Docker and, in that Docker, a kind cluster of
one kind of cluster. It belongs to one cluster pool, serves at most one
session, and is destroyed after.
_Avoid_: cluster, kind pod, sandbox

**Kind cluster**:
The Kubernetes cluster that runs inside a cluster pod's Docker, which the
claimant's session uses as its own. Not the cluster Educates runs on.
_Avoid_: session cluster, the cluster

**Warm pod**:
A cluster pod that is ready and bound to no cluster claim. A pool's warm
count is how many unbound cluster pods it keeps, warm or still starting.
_Avoid_: idle pod, spare pod

**Cluster claim**:
A session's request for a cluster pod from one cluster pool, made as a
session object named after the session, in its workshop namespace. A
ClusterClaim resource is one.
_Avoid_: cluster request, reservation

**Live session**:
A session whose WorkshopSession exists and is not being deleted, of a
workshop environment that exists and is not being deleted. Only a live
session's cluster claim, named after its WorkshopSession in its workshop
namespace, binds a cluster pod.

**Claim authorization**:
What a cluster pool admits of the live sessions' cluster claims: those
from the workshop namespaces its namespace selector matches, that present
its shared secret. A pool with none admits every workshop namespace.

**Shared secret**:
A value a cluster pool's claim authorization may ask for, which a cluster
claim must present to be admitted, so a Workshop must be written to use
the pool. Kept in clear: it is not a credential.
_Avoid_: password, token

**Claim's Secret**:
The Secret `<claim name>-cluster` that the operator writes in a cluster
claim's namespace once its cluster pod is ready, owned by the claim. It
holds what the claimant's session needs to use its cluster: a kubeconfig
for the kind cluster, the Docker client's certificates and `DOCKER_HOST`.
_Avoid_: cluster Secret, session Secret, credentials

**Claimant**:
The session that holds a cluster claim. Its workshop pod is the only pod
a bound cluster pod admits.
_Avoid_: owner, tenant

**Binding**:
The pairing of one cluster claim with one cluster pod, which lasts until
the claim goes. A cluster pod is bound once in its life, and a claim to
one cluster pod at a time.
_Avoid_: allocation, which Educates uses for handing a session to a
Learner; assignment

**Release**:
What ends a binding: when a cluster claim goes, the operator deletes its
cluster pod, and with it everything made for the pod, before it lets the
claim go. The sweep deletes a claimed cluster pod whose claim went
without its release.
_Avoid_: cleanup. Not a Helm release, an installation of a chart

**Cluster pod image contract**:
What the operator gives a cluster pod image, and what the image must do
in return, which every image for a kind of cluster meets. It is
documented in
[`docs/cluster-pod-image-contract.md`](docs/cluster-pod-image-contract.md).
_Avoid_: image API, image interface
