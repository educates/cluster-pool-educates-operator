# Driving lab sessions

Scripts that drive a session of a Workshop as a Learner would, on an
Educates cluster where the operator hands out cluster pods, and time it:
from the request to a usable terminal, through the lab's own setup and
instructions, to the session's end and its cluster pod's release.
[Validating the kagent labs](../../docs/validation/kagent-labs.md) runs
the kagent labs with them.

They need bash 5 (Homebrew's on macOS), `kubectl`, `jq`, `yq` and `curl`.
`CONTEXT` must name the kube context of the Educates cluster: every
`kubectl` command names it, and none changes the current context. A
session's timelines and measurements go into `.results/<session>/`, and a
cluster pod's samples into `.results/<cluster pod>/`; Git ignores both.

| Script | What it does |
| --- | --- |
| `start-session.sh <portal> <workshop>` | Requests a session from the portal's REST API as a Site does, and times it to a usable terminal, then to the lab's setup marker and, where the lab has one, the `kagent` ingress; starts `keep-session.sh` once the session is activated, and stops when the lab's setup ends without its marker. For a session whose Workshop declares a cluster claim, it also times the claim: when it waits with `PoolFull`, is bound and is `Ready`, and keeps its cluster pod, UID and events |
| `keep-session.sh <session> <host>` | Polls the session's gateway as an open dashboard does, every 15 s, so that the portal doesn't end a session a script drives as orphaned; stops when the session is gone |
| `run-instructions.sh <workshop dir> <session>` | Runs the workshop's instructions in the session, in order, timing each action: `terminal:execute` in one shell, or in the background for a second terminal; `terminal:interrupt`; `editor:replace-matching-text`; and, with `CHAT_AGENT=<agent>`, each `workshop:copy` on a page that opens the kagent UI, sent to that agent's chat with the kagent CLI |
| `end-session.sh <portal> <session>` | Ends the session through the portal's REST API, as a Site does, stops its `keep-session.sh`, and waits until it is gone; for a session whose claim `start-session.sh` followed, also until the claim and its cluster pod are gone, timing each |
| `sample.sh <cluster pod> [<namespace>/<session>]` | Samples the cluster pod's CPU, memory and storage as the kubelet reports them, beside Docker's view inside, and the session's workshop pod's when one is named, until stopped |

| Variable | Default | What it changes |
| --- | --- | --- |
| `CONTEXT` | none, required | The kube context of the Educates cluster |
| `NAMESPACE` | `cluster-pool-pods` | The cluster pods' namespace, which `sample.sh` reads |
| `CHAT_AGENT` | none | The kagent agent `run-instructions.sh` sends a page's chat messages to |
| `INTERVAL` | `10` | The seconds between `sample.sh`'s samples |

## Run a session

```sh
cd hack/lab-sessions
export CONTEXT=kind-educates-cluster-pool

./start-session.sh solo-io-cp lab-b02-agent-mcp-tools-cp
./run-instructions.sh ~/Sites/solo-io-site-cluster-pool/courses/kagent/workshops/lab-b02-agent-mcp-tools-cp <session>
./end-session.sh solo-io-cp <session>
```

`start-session.sh` prints the session's name and ends once the lab's
setup has written its marker, leaving `keep-session.sh` polling the
session until `end-session.sh` ends it. A lab whose Learner chats in the
kagent UI names the agent its instructions select:

```sh
CHAT_AGENT=app-deployer ./run-instructions.sh ~/Sites/solo-io-site-cluster-pool/courses/kagent/workshops/lab-a03-agent-skills-cp <session>
```

To sample what a session's cluster pod uses while its lab runs, start
`sample.sh` with the cluster pod `start-session.sh` names, and stop it
once the session ends:

```sh
./sample.sh "$(cat .results/<session>/cluster-pod)" <workshop namespace>/<session> &
```
