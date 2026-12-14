# Writing a Workshop that claims a cluster

A Workshop author gives each session of a Workshop a cluster of its own by
adding one cluster claim to the Workshop's `session.objects`. Educates
creates the claim with each session, the operator binds it a cluster pod
of the pool it names, and once that cluster pod is ready the operator
writes the claim's Secret. The session mounts the Secret, so its workshop
pod starts only once its cluster is ready, with `kubectl` and `docker`
pointing at its own cluster pod.

This page shows a complete Workshop definition that claims a cluster,
says what each part does, and how to set the training portal that hosts
the Workshop: no reserved sessions, and capacities that fit the pool. How
a claim is admitted and bound, in detail, is in
[Cluster claims and their Secrets](cluster-claims.md). How a Platform
administrator writes the pool is in
[Writing a cluster pool](writing-a-cluster-pool.md).

## A Workshop that claims a cluster

This Workshop claims a cluster of the `kagent` pool for each session:

```yaml
apiVersion: training.educates.dev/v1beta1
kind: Workshop
metadata:
  name: lab-kagent-getting-started
spec:
  title: Getting Started with kagent
  description: Write an agent of your own and talk to it.
  workshop:
    files:
      - image:
          url: $(image_repository)/lab-kagent-getting-started-files:$(workshop_version)
  session:
    # The session runs terminals, an editor and the lab's own setup: the
    # kind cluster runs in the cluster pod, so the session stays small.
    resources:
      memory: 1Gi
    # The session needs no access to the cluster Educates runs on.
    namespaces:
      security:
        token:
          enabled: false
    # The session's cluster claim, named after the session, in the
    # workshop namespace.
    objects:
      - apiVersion: clusterpool.operators.educates.dev/v1alpha1
        kind: ClusterClaim
        metadata:
          name: $(session_name)
          namespace: $(workshop_namespace)
        spec:
          pool: kagent
    # Docker is the cluster pod's, reached over TLS.
    env:
      - name: DOCKER_HOST
        valueFrom:
          secretKeyRef:
            name: $(session_name)-cluster
            key: DOCKER_HOST
      - name: DOCKER_TLS_VERIFY
        value: "1"
      - name: DOCKER_CERT_PATH
        value: /opt/cluster-pod/docker
    # The kind cluster's kubeconfig, which the base image installs as
    # ~/.kube/config, and the Docker client's certificates.
    volumes:
      - name: cluster-pod-kubeconfig
        secret:
          secretName: $(session_name)-cluster
          items:
            - key: kubeconfig
              path: config
      - name: cluster-pod-docker
        secret:
          secretName: $(session_name)-cluster
          items:
            - key: ca.pem
              path: ca.pem
            - key: cert.pem
              path: cert.pem
            - key: key.pem
              path: key.pem
    volumeMounts:
      - name: cluster-pod-kubeconfig
        mountPath: /opt/kubeconfig
        readOnly: true
      - name: cluster-pod-docker
        mountPath: /opt/cluster-pod/docker
        readOnly: true
    applications:
      terminal:
        enabled: true
        layout: split
      editor:
        enabled: true
      # No Docker of the session's own: the cluster pod's serves it.
      docker:
        enabled: false
```

Everything else a Workshop sets, its files, its other applications, the
environment variables and ingresses its lab needs, stays as it is. A
lab's own setup, such as a script that installs what the lab adds to the
cluster, runs from the session as before, against the claimed cluster.

### The claim

The claim is the only object the Workshop adds. Its name must be
`$(session_name)` and its namespace `$(workshop_namespace)`: the operator
honours a claim only when it is named after a live session, in that
session's workshop namespace, so a claim named or placed otherwise stays
`Pending` with the reason `NotASession`. `spec.pool` names the pool, and
so the kind of cluster the session gets. A pool that asks for a shared
secret needs it in the claim too, as
[Writing a cluster pool](writing-a-cluster-pool.md#claimauthorization)
shows.

Educates creates session objects as its session manager, which the chart
lets create, read and delete ClusterClaims, so the Workshop needs no RBAC
for its claim. The claim goes with the session's namespace when the
session ends, and its release deletes the cluster pod.

### The claim's Secret

The operator writes the Secret `<claim name>-cluster`, which for a claim
named after its session is `$(session_name)-cluster`, in the workshop
namespace, once the cluster pod is ready and never before. It holds:

| Key | What it holds | How the session uses it |
| --- | --- | --- |
| `kubeconfig` | A kubeconfig for the kind cluster, whose context is `kind-session` and whose server is the cluster pod's Service | Mounted as `/opt/kubeconfig/config`, which Educates' base image copies to `~/.kube/config` before the session's programs start |
| `ca.pem` | The certificate of the CA that signed Docker's server certificate | Mounted in the directory `DOCKER_CERT_PATH` names |
| `cert.pem` | The Docker client certificate | Mounted in the same directory |
| `key.pem` | The Docker client certificate's key | Mounted in the same directory |
| `DOCKER_HOST` | Where the cluster pod's Docker listens, as `tcp://<cluster pod>.cluster-pool-pods.svc.cluster.local:2376` | Taken into the session's environment with `valueFrom` |

`DOCKER_TLS_VERIFY` set to `1` makes the Docker client verify the
server's certificate against `ca.pem`, and present its own. Mount the
certificates at a path of their own, as `/opt/cluster-pod/docker`, rather
than over `~/.docker`, which the Docker client writes to. Tools that run
the `docker` command, such as kind and kmcp, follow the same variables:
`kind load` into the kind cluster named `session` works from the session.

The kind cluster's API server is reachable from the session alone, so
`kubectl port-forward` to a Service of the kind cluster works from the
session, and a session ingress can serve what it forwards.

### What the session waits for

The workshop pod mounts the claim's Secret, so Kubernetes starts it only
once the Secret exists. Until then the portal shows the session starting.
How long that takes depends on the pool:

- **A warm pod**, ready and unclaimed, is bound at once, and the session
  is usable about 7 seconds after it is requested.
- **No warm pod**, with the pool below its maximum, binds a cluster pod
  that is still starting, or a new one, and the session waits until it
  is ready: about two minutes for a kagent cluster pod.
- **The pool at its maximum** leaves the claim `Pending` with the reason
  `PoolFull` until another session ends and its cluster pod is deleted.
  The claim then binds a new cluster pod, and waits for it to start.

Once the Secret is written, the kubelet may take a while longer to
notice it: it retries a volume it could not mount with a back-off that
doubles up to about two minutes. A session that waited a few minutes for
its cluster can so take up to two minutes more to start.

`kubectl get clusterclaims` in the workshop namespace shows what a
session's claim waits for, as
[Following a claim](cluster-claims.md#following-a-claim) describes.

## Hosting it on a training portal

Each session of the Workshop holds one cluster pod of the pool for as
long as it runs. A training portal's settings for the Workshop decide how
many sessions there are, and so how many cluster pods they take.

### No reserved sessions

**A reserved session holds a cluster.** Educates creates a Workshop's
session objects with every session, reserved sessions included, so a
reserved session claims a cluster pod the moment it is created and holds
it, unused, until a Learner is given the session or the portal ends it.
A reserved session of each Workshop on a pool takes that many cluster
pods from it, and when they reach the pool's maximum, the sessions
Learners ask for wait with `PoolFull` behind sessions nobody uses.

Set `reserved` and `initial` to 0 for every Workshop that claims a
cluster. A portal's `portal.workshop.defaults` may set `initial` apart
from `reserved`, and Educates creates that many sessions when the
Workshop's environment starts, so set both:

```yaml
apiVersion: training.educates.dev/v1beta1
kind: TrainingPortal
metadata:
  name: kagent-course
spec:
  portal:
    sessions:
      maximum: 2
  workshops:
    - name: lab-kagent-getting-started
      reserved: 0
      initial: 0
      capacity: 2
      expires: 90m
```

The pool's warm count does what reserved sessions would: it keeps a
cluster ready for the next session, and a session that gets it is usable
in seconds. One warm pod serves every Workshop on the pool, where reserved
sessions would hold one cluster for each Workshop.

### Capacities that fit the pool's maximum

A session whose claim finds the pool at its maximum waits, so plan the
portal's capacities to fit the pool's maximum. A pool's maximum counts
its cluster pods, claimed and unclaimed together, and every session of
every Workshop that claims from it, on every portal, holds one.

- **A Workshop's `capacity`** caps how many sessions of that Workshop a
  portal runs at once. Keep it at most the pool's maximum: a Workshop
  that can run more sessions than its pool has cluster pods makes the
  rest wait.
- **The sum** of the capacities of every Workshop that claims from one
  pool is how many cluster pods they can ask for at once. When it is at
  most the pool's maximum, no session waits with `PoolFull`.
- **A portal's `portal.sessions.maximum`** caps the sessions of all its
  Workshops together. A portal whose Workshops all claim from one pool,
  which serves no other portal, fits the pool by setting it to the pool's
  maximum, whatever each Workshop's capacity.
- **The warm count**, not the maximum, is how many sessions start in
  seconds. Sessions past it, while the pool is below its maximum, wait
  for a cluster pod to start.

A portal with `updates.workshop` set keeps an old workshop environment
while its sessions run when a Workshop changes, and its new environment
can then run as many sessions again. Educates advises a portal's
`portal.sessions.maximum` for that case, and it keeps such a portal
within its pool too.

A portal whose capacities add up past the pool's maximum still works:
the sessions past it wait with `PoolFull` and start as others end. That
suits a test cluster, where a full pool is worth seeing, better than a
course, where a Learner waits minutes without being told why.
