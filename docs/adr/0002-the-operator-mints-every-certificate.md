---
status: accepted
---

# The operator mints every certificate, the kind cluster's CA included

The operator mints every certificate a cluster pod and its claimant use,
the kind cluster's own CA included, and writes the claimant's kubeconfig
itself. It never reads anything back from a cluster pod.

## Context

A claimant's session needs two credentials for its cluster pod: a
kubeconfig for the kind cluster, and Docker client certificates for the
pod's Docker over TLS. Left to itself, kind generates its cluster's CA
when it creates the cluster and writes an admin kubeconfig inside the
pod. The operator would then have to fetch that kubeconfig from the
running pod, by exec-ing into it, which puts `pods/exec` on privileged
pods into the operator's RBAC, and which envtest, with no kubelet and no
running pod, could only fake.

## Decision

- For each cluster pod the operator mints two CAs of its own: one for
  Docker's TLS, and one the kind cluster uses as its own.
- At the pod's creation it signs Docker's server certificate, naming the
  pod's Service, and writes what the pod needs into the Secret the pod
  mounts: the Docker CA's certificate, Docker's server certificate and
  key, and the kind cluster's CA certificate and key. The image hands
  the kind CA to kubeadm through kind, which then signs the API server's
  certificate with it. The CA keys the operator needs later are kept in a
  second Secret of the pod's, which only the operator reads.
- At binding, once the pod is ready, it signs a Docker client certificate
  and a cluster-admin client certificate for the kind cluster, and writes
  them, with the kubeconfig it renders, into the claim's Secret alone.

## Consequences

- `pods/exec` stays out of the operator's RBAC, and nothing in a claim's
  Secret comes from a running pod, so the envtest suite checks the whole
  Secret: a kubeconfig that parses, client certificates that chain to the
  pod's CAs and server names that match its Service.
- Each cluster pod has CAs of its own, and its client certificates exist
  only in its claim's Secret, so the credentials for one cluster reach
  nothing else.
- Every cluster pod image must create its kind cluster with the CA it is
  given; the cluster pod image contract says so. kubeadm in kind keeps a
  CA it is given: the API server's certificate is issued by it, and a
  cluster-admin certificate signed by it, which the cluster never saw,
  is accepted.
- Whoever can read Secrets in the cluster pods' namespace can read the
  CA keys and mint credentials for every cluster there, so no one but
  the operator is granted that.
