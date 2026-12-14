# Validating the kagent labs on the operator

**Not part of CI.** This needs an Educates 4 cluster with a training
portal, the kagent cluster pod image, the Solo.io Site's six kagent labs
and a model that answers, and is run by hand before a release, or after a
change to the operator's binding or release or to the kagent image.

What it proves is what no automated test here can: that the six kagent
labs, A01, A02, A03, B01, B02 and C01, run end to end from their unchanged
instructions on cluster pods the operator hands out, each session on a
fresh one; that a session waits and then starts when its pool has no warm
pod, and when its pool is full; and that ending a session frees its
cluster pod promptly, the pool returning to its warm count.

## Why this is not automated

Every layer below it is. The reconcilers are covered by the envtest
suite, and a real cluster pod, its claim's Secret, its NetworkPolicy and
its release by the end-to-end suite on kind, with the base image and no
Educates. What remains is Educates itself creating the claim as a session
object, a session's pod waiting for the claim's Secret and starting with
it, and the labs' own setups and instructions against a remote kind
cluster with kagent installed. Standing that up in CI would need Educates,
the kagent image, the Site and a model key, which costs far more than it
catches.

## Prerequisites

- **An Educates 4 local cluster** with
  educates/educates-training-platform#1405, which gives every workshop
  environment one set of Kyverno policies, so the Site's six environments
  start together. The cluster used here is the named local cluster
  `cluster-pool`, made from Educates `develop`, whose kube context is
  `kind-educates-cluster-pool`. Pass the context to every command, as
  below; nothing here sets or changes the kubeconfig's current context.
- **The kagent cluster pod image**, which lives in the repository
  [`jorgemoralespou/educates-cluster-pod-images`](https://github.com/jorgemoralespou/educates-cluster-pod-images)
  and is published at `ghcr.io/jorgemoralespou/educates-cluster-pod-images/kagent`,
  `:main` until its first release. The pool below runs the published
  image. To validate a change to the image before it is published, build
  it from that repository, push it to the cluster's registry on
  `localhost:5001`, and name it in the pool's `image`.
- **A copy of the Solo.io Site folder**, at
  `~/Sites/solo-io-site-cluster-pool`, running on the cluster with its six
  kagent labs and its own LLM gateway in `solo-io-llm`, made once with
  `make cluster images render theme workshops site
  CLUSTER_CONTEXT=$CONTEXT` in that folder. Its labs are renamed with
  `-cp`, and its portal is `solo-io-cp`.
- **bash 5** (Homebrew's on macOS), `jq`, `yq`, `curl`, Helm and
  `kubectl`.
- **Disk.** A kagent cluster pod's Docker storage peaks at about 9 GB, and
  two run at once here. Check the node's free disk before installing and
  before each session, and stop when under 10 GB would remain:

  ```sh
  docker exec educates-cluster-pool-control-plane df -h /
  ```

The commands below take the cluster's context from `CONTEXT`:

```sh
export CONTEXT=kind-educates-cluster-pool
```

## 1. Install the operator

Build the operator image for the host's platform, push it with a tag of
its own, and install the chart:

```sh
TAG=dev-$(git rev-parse --short HEAD)
make docker-build docker-push IMG=localhost:5001/cluster-pool/operator:$TAG

helm install cluster-pool charts/cluster-pool-educates-operator \
  --kube-context "$CONTEXT" \
  --namespace cluster-pool-system --create-namespace \
  --set image.repository=localhost:5001/cluster-pool/operator \
  --set image.tag=$TAG --wait

kubectl --context "$CONTEXT" get deployment,lease --namespace cluster-pool-system
kubectl --context "$CONTEXT" get namespace cluster-pool-pods --show-labels
```

The Deployment is ready, its Lease has a holder, and `cluster-pool-pods`
is labelled `pod-security.kubernetes.io/enforce: privileged`.

## 2. The kagent pool

The kagent cluster pods install kagent with the Site's workshop key, which
the pool reads from a Secret in the cluster pods' namespace. Copy it there
from the LLM gateway's namespace, its value passing through a pipe and
never shown:

```sh
kubectl --context "$CONTEXT" get secret llm-workshop-key --namespace solo-io-llm --output json \
  | jq '{apiVersion, kind, type, data, metadata: {name: .metadata.name, namespace: "cluster-pool-pods"}}' \
  | kubectl --context "$CONTEXT" apply --filename -
```

Then the pool, sized as the checkpoint set for this cluster, its claim
authorization admitting the six labs' workshop namespaces alone, and its
model the Site's gateway, at the cluster's ingress domain:

```sh
INGRESS_DOMAIN=$(kubectl --context "$CONTEXT" get ingress llm-gateway --namespace solo-io-llm \
  --output jsonpath='{.spec.rules[0].host}' | sed 's/^llm-gateway\.//')

kubectl --context "$CONTEXT" apply --filename - <<EOF
apiVersion: clusterpool.operators.educates.dev/v1alpha1
kind: ClusterPool
metadata:
  name: kagent
spec:
  warm: 1
  maximum: 2
  startupTimeout: 5m
  template:
    image: ghcr.io/jorgemoralespou/educates-cluster-pod-images/kagent:main
    imagePullPolicy: Always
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
                baseUrl: http://llm-gateway.$INGRESS_DOMAIN/v1
    resources:
      requests:
        cpu: "1"
        memory: 3328Mi
      limits:
        cpu: "4"
        memory: 6Gi
    dockerStorage:
      sizeLimit: 12Gi
  claimAuthorization:
    namespaceSelector:
      matchExpressions:
        - key: training.educates.dev/workshop.name
          operator: In
          values:
            - lab-a01-kagent-getting-started-cp
            - lab-a02-operations-agent-cp
            - lab-a03-agent-skills-cp
            - lab-b01-kmcp-servers-cp
            - lab-b02-agent-mcp-tools-cp
            - lab-c01-agents-over-a2a-cp
EOF
```

Follow the pool and its cluster pods in two other terminals for the rest
of the run. Their output, with the time of each change, is the record of
the checks below:

```sh
kubectl --context "$CONTEXT" get clusterpool kagent --watch \
  | while IFS= read -r line; do echo "$(date +%T) $line"; done

kubectl --context "$CONTEXT" get pods --namespace cluster-pool-pods --watch \
  --label-columns clusterpool.operators.educates.dev/claim-name \
  | while IFS= read -r line; do echo "$(date +%T) $line"; done
```

**Check: the pool keeps its warm count within its maximum.** One cluster
pod starts and is ready in about two minutes, and the pool shows `WARM 1`,
`MAXIMUM 2` and `READY True`. Throughout the run the pool never has more
than two cluster pods, those being deleted included, and keeps one
unclaimed, warm or starting, whenever its maximum leaves room for it.

## 3. The Site's Workshops claim a cluster

Each of the six Workshops in the Site copy claims a cluster pod of the
`kagent` pool, as
[Writing a Workshop that claims a cluster](../writing-a-workshop-that-claims-a-cluster.md)
shows: a ClusterClaim `$(session_name)` in `$(workshop_namespace)` naming
the pool among its `session.objects`, the claim's Secret mounted and
`DOCKER_HOST` taken from it, Docker off and 1 GiB of memory. Their
annotations keep no reserved session and cap each lab at the pool's
maximum:

```yaml
metadata:
  annotations:
    educates-sites.educates.dev/portal-reserved: "0"
    educates-sites.educates.dev/portal-initial: "0"
    educates-sites.educates.dev/portal-capacity: "2"
```

Six labs of capacity 2 can ask for twelve cluster pods, past the pool's
maximum of 2, so a third session at once waits with `PoolFull`, which
check 6 needs.

Apply them from the Site copy:

```sh
cd ~/Sites/solo-io-site-cluster-pool
make workshops CLUSTER_CONTEXT=$CONTEXT
kubectl --context "$CONTEXT" get workshopenvironments \
  --selector training.educates.dev/portal.name=solo-io-cp
```

The portal replaces the environment of each Workshop that changed. Its
six new environments are `Running` within a few minutes. `make
workshops` waits for every environment of the portal, the ones being
replaced too, so its last step can time out on those although the new
ones run.

## 4. The model answers

Every lab but B01 talks to the model through the Site's LLM gateway. A
chat completion through it answers 200 when the model is there, the key
again never shown:

```sh
kubectl --context "$CONTEXT" get secret llm-workshop-key --namespace solo-io-llm --output json \
  | jq -r '"header = \"Authorization: Bearer \(.data.WORKSHOP_LLM_KEY | @base64d)\""' \
  | curl -s --config - -H 'Content-Type: application/json' -o /dev/null -w '%{http_code}\n' \
      "http://llm-gateway.$INGRESS_DOMAIN/v1/chat/completions" \
      -d '{"model": "workshop-model", "messages": [{"role": "user", "content": "Say hi."}]}'
```

Run it before each lab that uses the model. During a live La Liga match,
Spanish ISPs block hosts behind Cloudflare: a timeout then, here or in a
lab's setup, is that block and not the lab.

## 5. Each lab, end to end

[`hack/lab-sessions/`](../../hack/lab-sessions/README.md)'s scripts
drive a session as a Learner would. `start-session.sh` requests one
through the portal's REST API, as the Site does, follows its claim, and
times it to a usable terminal and to the lab's setup marker;
`run-instructions.sh` runs the lab's instructions, unchanged, page by
page; and `end-session.sh` ends the session through the portal and times
the claim's release. Each writes into
`hack/lab-sessions/.results/<session>/`.

```sh
cd hack/lab-sessions
./start-session.sh solo-io-cp lab-b02-agent-mcp-tools-cp
./run-instructions.sh ~/Sites/solo-io-site-cluster-pool/courses/kagent/workshops/lab-b02-agent-mcp-tools-cp <session>
./end-session.sh solo-io-cp <session>
```

A lab whose Learner chats in the kagent UI names the agent the lab has
them select, in `CHAT_AGENT`, and its messages go to that agent through
the kagent CLI. Run A02 last: its setup fetches kgateway from
`cr.kgateway.dev`, behind Cloudflare.

| Lab | Workshop | `CHAT_AGENT` |
| --- | --- | --- |
| A01 | `lab-a01-kagent-getting-started-cp` | `cluster-reader` |
| A02 | `lab-a02-operations-agent-cp` | |
| A03 | `lab-a03-agent-skills-cp` | `app-deployer` |
| B01 | `lab-b01-kmcp-servers-cp` | |
| B02 | `lab-b02-agent-mcp-tools-cp` | |
| C01 | `lab-c01-agents-over-a2a-cp` | |

**Check: each lab runs end to end on a fresh cluster pod.** For a session
that finds a warm pod, `start-session.sh`'s timeline shows its claim
`Ready` and its Secret there within a second, and `kubectl` and `docker`
working in the session in about 7 seconds. The lab's setup then writes
its marker, from about 10 seconds for A01, A03 and C01 to about a minute
for B02. Every action of `run-instructions.sh` exits 0, but the two A03
expects to fail: its skill's script run with no arguments, and an
AgentTemplate naming the skill by tag rather than digest. And in each lab:

- **A01**: the four chats answer, two in the UI and two from the
  terminal, about what runs in the cluster.
- **A02**: kgateway runs, the agent creates the Gateway `http` and the
  HTTPRoute `httpbin`, the Gateway is `PROGRAMMED True`, `curl` through it
  gets httpbin's `/get`, and the agent declines to delete the route.
- **A03**: the skill is pushed to `localhost:5001` in the cluster pod's
  Docker and pulled as `kind-registry:5000`; the first chat deploys
  httpbin, which answers, and after the skill's new version the second
  deploys `web`, whose Service on port 80 answers 200.
- **B01**: `kmcp build --kind-load-cluster session` loads the MCP
  server's image into the kind cluster, the MCP Inspector lists its tools
  through the port-forward and `echo` answers, and after `kmcp add-tool`
  the new `fetch` tool returns kagent.dev's text.
- **B02**: the MCP server is `Ready`, the agent's two chats answer about
  kagent.dev and agentgateway.dev, using the session's own MCP server.
- **C01**: every A2A call through the port-forward answers, the error the
  lab expects without the version header included; the streamed reply
  arrives in chunks; and the help desk agent hands the first question to
  its specialist with `transfer_to_agent`.

And the session's claim records `Bound` and `Ready` once each:

```sh
cat .results/<session>/clusterclaim-events.txt
```

## 6. A session with no warm pod, and one with the pool full

Three sessions, of three labs, requested one after the other while the
pool has its one warm pod:

```sh
./start-session.sh solo-io-cp lab-a01-kagent-getting-started-cp
./start-session.sh solo-io-cp lab-c01-agents-over-a2a-cp > c01.log 2>&1 &
sleep 5
./start-session.sh solo-io-cp lab-b01-kmcp-servers-cp > b01.log 2>&1 &
```

The first takes the warm pod, and the pool starts another. The second
finds no warm pod and binds the one starting. The third finds both
cluster pods claimed and the pool at its maximum.

**Check: a session with no warm pod waits, then starts.** The second
session's claim is `Bound` at once and `Ready` once its cluster pod is,
about two minutes later. Its workshop pod waits for the claim's Secret,
then starts: its terminal works up to a minute after the Secret is
written, as the kubelet retries the volume it could not mount.

**Check: a session with the pool full waits with `PoolFull`, then
starts.** The third session's claim is `Pending`, its `Bound` condition's
reason `PoolFull`, and the pool shows `CLAIMED 2` and the reason
`AtMaximum`:

```sh
kubectl --context "$CONTEXT" get clusterclaims --all-namespaces
kubectl --context "$CONTEXT" describe clusterpool kagent
```

Run the first lab's instructions, then end its session with
`end-session.sh`. Once its cluster pod is gone, the third session's
claim binds a new cluster pod, `Ready` about two minutes later,
and the session starts, up to two minutes after its Secret, the kubelet's
back-off having grown while it waited. Its claim's events are one
`PoolFull` warning, then `Bound` and `Ready`. Run the other two labs'
instructions, which pass as in check 5, and end both sessions.

## 7. Ending a session frees its cluster pod

**Check: ending a session deletes its cluster pod within two minutes,
and the pool returns to its warm count.** `end-session.sh` times it, from
the request to end the session:

```console
From the request to end it, by the clock of this machine:
  WorkshopSession gone                     0.3 s
  ClusterClaim gone                       17.0 s
  cluster pod gone                        17.0 s
```

The claim goes with the session's namespace, with a `Released` event
naming its cluster pod, and the cluster pod, its Service, NetworkPolicy
and Secrets with it, in about 20 seconds. The pool's watch shows the
claimed count drop. When the cluster pod freed was holding the pool at
its maximum, the pool starts a new one once it is gone, and two minutes
later shows `WARM 1` and `READY True` again. The pods' watch never shows
more than two cluster pods, those terminating included.

## Leaving the cluster

The pool keeps one cluster pod running, about 2.5 GiB of memory and a
few GB of disk, for as long as it exists. Delete the pool to stop it, or
uninstall the operator, which deletes the cluster pods' namespace and
everything in it:

```sh
kubectl --context "$CONTEXT" delete clusterpool kagent
helm uninstall cluster-pool --kube-context "$CONTEXT" --namespace cluster-pool-system
kubectl --context "$CONTEXT" delete namespace cluster-pool-system
```

Uninstall only once no session runs: a claim deleted while the operator
is gone waits for good, as [the README](../../README.md#uninstall) says.
The Site copy's sessions wait for a cluster that never comes once the
pool or the operator is gone, so take the claims out of its Workshops
first.
