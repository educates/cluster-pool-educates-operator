---
status: accepted
---

# The cluster lives outside the session, and a cluster pod serves one session

A session that needs a Kubernetes cluster does not build one. It claims a
cluster pod from a cluster pool, kept by this operator in a namespace of
its own, beside Educates. A cluster pod serves one session and is
destroyed when that session ends, and the pool replaces it with a fresh
one.

## Context

The kagent Course's six labs each build a kind cluster in every session:
a privileged Docker sidecar in the session, in which a script creates the
cluster and installs kagent and Agent Substrate. That takes about five
minutes, which the Learner spends waiting before the first instruction
can work.

The cluster is also invisible to capacity planning. Each session asks for
1 GiB, and 6 GiB of memory and 40 GiB of storage for its Docker, yet
Docker in the sidecar starts its containers outside the pod's cgroup, so
the kubelet neither counts nor limits the cluster. A kagent session's kind
node used 2.9 GiB, peaking at 5.4 GiB, while its pod showed 0.5 GiB. The
Platform administrator plans nodes blind, and they can be overcommitted
without anything noticing.

## Decision

- The cluster leaves the session. A cluster pod is a privileged pod
  running Docker with TLS, and in that Docker a kind cluster with what its
  kind of cluster needs installed from images baked into the pod's image.
  Its Docker keeps its containers inside the pod's cgroup, so the kubelet
  counts and limits the whole cluster, and the pool sets the pod's
  requests and limits from measured numbers.
- A session claims its cluster when it is created, through a cluster
  claim among its session objects, and waits until the cluster is ready.
  The session itself stays small, with no Docker of its own, and each lab
  stays a Workshop of its own.
- A cluster pod serves one session. When the session ends the operator
  deletes it, and the pool refills with a fresh one.

A cluster pod used once means no state passes from one Learner to the
next, no Learner sees another's work or leftovers, and nothing has to be
cleaned between sessions.

## Considered options

- **Reserved sessions, to hide the five minutes.** Each lab would hold
  idle sessions, each with an idle cluster: six reserves for six labs,
  each paying for a cluster nobody uses. With the cluster outside the
  session a reserved session would still claim a cluster, tying the
  reserve's size to the pool's and defeating an external pool, so labs
  that claim a cluster keep no reserved sessions.
- **One pool of warm sessions shared by the labs.** A warm session would
  be bound to a lab only when a Learner asks for it, which needs Educates
  to change: late binding of a session to a Workshop, portal aliases,
  relabelled sessions and renamed analytics events. It also keeps the
  cluster in the session, with its uncounted memory. Pooling the cluster,
  where the cost sits, keeps every lab a Workshop of its own and leaves
  Educates as it is.
- **Claiming at allocation, the session polling for its credentials.** It
  is needed only if sessions start too slowly once their cluster is
  outside them. A session bound to a ready cluster pod was usable 7.4 to
  8.6 seconds after its request, in all six labs, against a bar of about
  a minute.
- **Reusing a cluster pod for a later session.** It would need a reset
  that leaves nothing of the previous Learner behind. One session per pod
  is the only policy; a pool may offer others later.

## Consequences

- A Learner waits for a fresh cluster pod when the pool has no warm pod:
  one was ready 122 to 152 seconds after it was created. The pool's warm
  count is what keeps that wait off the Learner's path.
- Measured with the kubelet counting the cluster, a kagent cluster pod's
  working set peaked at 3.17 GiB and its 6 GiB limit held, so pools are
  sized from what the kubelet reports.
- Every cluster pod is privileged, and runs in one namespace the operator
  owns, outside the workshop namespaces. Only its claimant's workshop pod
  may reach it, and its credentials reach nothing else.
- A reserved session on a lab that claims a cluster holds a cluster pod
  for as long as it waits.
