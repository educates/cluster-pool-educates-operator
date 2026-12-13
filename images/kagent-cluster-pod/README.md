# The kagent cluster pod image, a first draft

A cluster pod runs Docker, listening with TLS, and in it a kind cluster
named `session` with kagent and Agent Substrate installed, for one session
of the kagent labs to use from outside. This draft is what the by-hand proof
in [`hack/proof/`](../../hack/proof/README.md) runs; it grows into the base
and kagent images later.

## Build it

```sh
./build.sh
```

`build.sh` pulls the images of `preload/docker-images.txt` and
`preload/node-images.txt` for the Docker server's platform, saves each list
into a `.tar` beside it, which Git ignores, builds the image for that
platform only, and pushes it to `localhost:5001/cluster-pool/kagent-cluster-pod:draft`,
the Educates local cluster's registry. `IMAGE`, `PLATFORM`, `BUILDER` and
`PUSH=0` change that. It needs Docker with the containerd image store, whose
`docker save` keeps an image's index: the kubelet looks an image pinned by
digest up by its index's digest.

## What the pod is given, and what the image does

The pod runs privileged, with Docker's data root, `/var/lib/docker`, on a
size-limited `emptyDir`, and a Secret mounted at `/etc/cluster-pod/certs`
holding `docker-ca.pem`, `docker-server-cert.pem`, `docker-server-key.pem`,
`kind-ca.crt` and `kind-ca.key`. Its environment:

| Variable | Default | What it is |
| --- | --- | --- |
| `CLUSTER_POD_SERVICE_DNS_NAME` | required | The DNS name of the pod's Service, which the API server's certificate names |
| `CLUSTER_POD_CLUSTER_NAME` | `session` | The kind cluster's name |
| `CLUSTER_POD_DOCKER_PORT` | `2376` | Docker's TLS port |
| `CLUSTER_POD_API_SERVER_PORT` | `6443` | The kind API server's port |
| `CLUSTER_POD_CERTS_DIR` | `/etc/cluster-pod/certs` | Where the Secret is mounted |
| `KAGENT_PROVIDER` | `OpenAI` | kagent's default model provider |
| `OPENAI_API_KEY` | none | The provider's key, from a Secret, which the kagent CLI keeps in kagent's own Secret |
| `KAGENT_VALUES` | empty | Values for kagent's chart, as YAML: the model and gateway URL a Site uses |
| `KAGENT_ATELET_VALUES` | A03's | Values for Substrate's node agent; by default skill images on `localhost:5001` are pulled from `kind-registry:5000` |
| `CLUSTER_POD_OOM_GROUP` | `0` | `1` keeps the kubelet's choice to kill the whole pod on an out-of-memory |
| `CLUSTER_POD_STOP_AFTER` | empty | For tests: `docker`, `load-images` or `create-cluster`, after which the pod reports ready |

`cluster-pod`, the entrypoint, in order:

1. Enters a cgroup namespace rooted at the container's own cgroup and
   mounts cgroup2 again, so that Docker's containers go under the pod's
   cgroup, where the kubelet counts and limits them. A privileged container
   otherwise shares the node's cgroup namespace.
2. Clears `memory.oom.group` on the container's cgroup and gives its own
   processes, Docker's among them, an `oom_score_adj` of -999, so that an
   out-of-memory kills one process of the kind cluster, which its kubelet
   restarts, rather than the whole pod.
3. Starts Docker through the image's `dind`, which moves the container's
   processes into a child cgroup and enables the controllers, listening on
   the Unix socket and on its TLS port with client certificates verified,
   its networks in `10.219.0.0/24` and `10.220.0.0/16`, away from the
   Educates local cluster's `172.17`, `172.18`, `10.96` and `10.244`.
4. Loads `preload/docker-images.tar` into Docker.
5. Creates the kind cluster from the labs' configuration, with the API
   server on the pod's interfaces and port, the Service's DNS name in its
   certificate, and the given CA mounted where kubeadm finds and keeps it,
   then checks the certificate against the CA.
6. Runs each step of `/usr/local/lib/cluster-pod/install.d/`: imports
   `preload/node-images.tar` into the node's containerd and names the
   images pinned by digest by their digest; installs kagent and Substrate
   with the kagent CLI, whose charts still come from `ghcr.io`.
7. Writes `/run/cluster-pod/ready`, the readiness probe's marker, and
   records each phase's start in `/run/cluster-pod/phases`.

It then lives as long as Docker does, and exits with an error if Docker
stops on its own. Docker's log is `/var/log/dockerd.log` in the pod.
