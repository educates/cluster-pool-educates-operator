# The by-hand proof

Scripts that do by hand, on the Educates local cluster, what the operator
does: make a kagent cluster pod, bind a session to it, and measure both.
They run B02 of the kagent labs from a copy of the Solo.io Site folder whose
Workshops claim a cluster pod rather than run Docker of their own. The
session scripts, `start-session.sh`, `keep-session.sh`,
`run-instructions.sh` and `end-session.sh`, also drive the sessions whose
claims the operator binds, as
[validating the kagent labs](../../docs/validation/kagent-labs.md) does.

They need bash 5 (Homebrew's on macOS), `kubectl` with the context of an
Educates local cluster, `kind-educates` unless `CONTEXT` names another,
`jq`, `yq`, `curl` and OpenSSL 3, and a kagent cluster pod image in the
cluster's registry: `localhost:5001/cluster-pool/kagent-cluster-pod:draft`,
the proof's draft, built from `images/kagent-cluster-pod/` at commit
`0b426a1`, unless `IMAGE` names another, such as the `:latest` that
[`images/kagent-cluster-pod/`](../../images/kagent-cluster-pod/README.md)
builds. Certificates and keys go into `.certs/`, measurements into
`.results/`; Git ignores both.

| Script | What it does |
| --- | --- |
| `mint-certs.sh <pod>` | Mints a cluster pod's two CAs, Docker's server certificate naming its Service, and the Docker and cluster-admin client certificates |
| `cluster-pod.sh create <pod>` | Makes the cluster pods' namespace, `cluster-pool-proof`, privileged for Pod Security, where missing; copies the LLM gateway's workshop key into it; mints the certificates; creates the pod's two Secrets, its NetworkPolicy, admitting nothing, the pod and its Service, all but the pod owned by the pod |
| `cluster-pod.sh wait <pod>` | Waits until the pod is ready and writes its timeline, split by the image's phases |
| `cluster-pod.sh delete <pod>` | Deletes the pod, and with it what it owns |
| `bind-session.sh <pod> <session>` | Writes the session's Secret, `<session>-cluster`, into its workshop namespace, owned by its WorkshopSession, and admits its workshop pod alone in the pod's NetworkPolicy |
| `bind-session.sh <pod> --next <environment>` | Waits for the environment's next session and binds it at once |
| `start-session.sh <portal> <workshop>` | Requests a session from the portal's REST API as a Site does, and times it to a usable terminal, then to the lab's setup marker and, where the lab has one, the `kagent` ingress; starts `keep-session.sh` once the session is activated, and stops when the lab's setup ends without its marker. For a session whose Workshop declares a cluster claim, it also times the claim: when it waits with `PoolFull`, is bound and is `Ready`, and keeps its cluster pod, UID and events |
| `keep-session.sh <session> <host>` | Polls the session's gateway as an open dashboard does, every 15 s, so that the portal doesn't end a session a script drives as orphaned; stops when the session is gone |
| `run-instructions.sh <workshop dir> <session>` | Runs the workshop's instructions in the session, in order, timing each action: `terminal:execute` in one shell, or in the background for a second terminal; `terminal:interrupt`; `editor:replace-matching-text`; and, with `CHAT_AGENT=<agent>`, each `workshop:copy` on a page that opens the kagent UI, sent to that agent's chat with the kagent CLI |
| `end-session.sh <portal> <session>` | Ends the session through the portal's REST API, as a Site does, stops its `keep-session.sh`, and waits until it is gone; for a session whose claim `start-session.sh` followed, also until the claim and its cluster pod are gone, timing each |
| `sample.sh <pod> [<namespace>/<session>]` | Samples the pod's CPU, memory and storage as the kubelet reports them, beside Docker's view inside, until stopped |

## Run it

```sh
cd hack/proof

# A fresh cluster pod, sampled from its start.
./cluster-pod.sh create kagent-proof-01
./sample.sh kagent-proof-01 &
./cluster-pod.sh wait kagent-proof-01

# The Site copy, at ~/Sites/solo-io-site-cluster-pool, once:
#   make cluster images render theme workshops site CLUSTER_CONTEXT=${CONTEXT:-kind-educates}
# Its B02 environment is solo-io-cp-w01.

# Bind the next session to the pod, then request one.
./bind-session.sh kagent-proof-01 --next solo-io-cp-w01 &
./start-session.sh solo-io-cp lab-b02-agent-mcp-tools-cp

# B02's instructions, unchanged, in that session.
./run-instructions.sh ~/Sites/solo-io-site-cluster-pool/courses/kagent/workshops/lab-b02-agent-mcp-tools-cp <session>

# A lab whose Learner chats in the kagent UI, such as A03, names the agent
# its instructions select.
CHAT_AGENT=app-deployer ./run-instructions.sh ~/Sites/solo-io-site-cluster-pool/courses/kagent/workshops/lab-a03-agent-skills-cp <session>

# End the session, then delete its cluster pod.
./end-session.sh solo-io-cp <session>
./cluster-pod.sh delete kagent-proof-01
```

One cluster pod serves one session. For another session, create another
cluster pod, and delete the old one once its session is gone. Ending a
session deletes its Secret, which its WorkshopSession owns, but not a
cluster pod `bind-session.sh` bound: only a claim's release deletes one.

The Site copy's portal creates an environment for each workshop it adds.
From educates/educates-training-platform#1405 on, every environment shares
one set of Kyverno policies, and all six labs can be added at once. On an
earlier Educates, 4.0.0-alpha.15 included, each environment brings 13
Kyverno policies of its own, and Educates fails an environment for good
when Kyverno doesn't configure them within 120 s, or its webhooks keep
timing out: it happened to five labs added at once, and to C01 alone while
Kyverno's admission controller was failing its probes. There, add the labs
to `WORKSHOPS` and the catalog one at a time. To recover a failed one, take
it out of both and apply the portal, wait until its environment is gone,
and add it again.
