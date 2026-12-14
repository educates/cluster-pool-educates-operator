#!/usr/bin/env bash

# Requests a session of a workshop from a training portal's REST API, as a
# Site does for a Learner, and times it from the request to a usable
# terminal: the Secret its cluster pod gives it, its workshop pod, its
# address answering through the ingress, its dashboard and terminal loading
# once activated, and kubectl and docker working in its workshop container.
# Then it waits for the lab's own setup to write the marker its first page
# waits for. Once the session is activated, keep-session.sh polls it as an
# open dashboard does, until end-session.sh ends it. The timeline goes into
# .results/<session>/; the activation token goes nowhere.
#
#   start-session.sh <portal> <workshop>
#
# A session whose Workshop declares a cluster claim gets its cluster pod
# from the operator: the timeline then follows the claim too, when it is
# made, when it waits with PoolFull, when it is bound and when it is ready,
# and records its events, and its cluster pod and UID, which end-session.sh
# reads. For a session with no claim, run bind-session.sh --next first, so
# that a cluster pod is bound to the session as soon as it appears.

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# = 2 ] || die "Usage: start-session.sh <portal> <workshop>"
portal=$1
workshop=$2

portal_url=$(portal_url "$portal")
environment=$(kc get workshopenvironments --selector "training.educates.dev/portal.name=$portal" --output json \
    | jq -r --arg workshop "$workshop" '.items[] | select(.spec.workshop.name == $workshop and .status.educates.phase == "Running") | .metadata.name')
[ -n "$environment" ] || die "The portal $portal has no running environment of $workshop."

token=$(portal_token "$portal")

t_request=$(now)
response=$(portal_get "$token" \
    "$portal_url/workshops/environment/$environment/request/?index_url=$portal_url/&timeout=900")
t_response=$(now)
session=$(jq -r .name <<< "$response")
activation=$(jq -r .url <<< "$response")
out=$RESULTS_ROOT/$session
mkdir -p "$out"
log "Requested the session $session of $environment."

host=$(kc get workshopsession "$session" --output jsonpath='{.status.educates.url}' | sed -E 's#^https?://##')
if [ -z "$host" ]; then
    host=$session.$(sed -E 's#^https?://[^.]*\.##' <<< "$portal_url")
fi

# The session's cluster claim, when its Workshop declares one: each change
# of its phase, its Bound condition's reason or its cluster pod is logged
# and timed.
t_claim= t_pool_full= t_bound= t_ready= claim_last=
follow_claim() {
    local state phase reason pod uid
    state=$(claim_state "$environment" "$session") || state=
    [ -n "$state" ] || return 0
    [ "$state" != "$claim_last" ] || return 0
    claim_last=$state
    read -r phase reason pod uid <<< "$state"
    [ -n "$t_claim" ] || { t_claim=$(now); echo "$uid" > "$out/claim-uid"; }
    log "Its ClusterClaim is $phase, Bound $reason, cluster pod $pod."
    if [ "$reason" = PoolFull ] && [ -z "$t_pool_full" ]; then
        t_pool_full=$(now)
    fi
    if [ "$pod" != - ] && [ -z "$t_bound" ]; then
        t_bound=$(now)
        echo "$pod" > "$out/cluster-pod"
    fi
    if [ "$phase" = Ready ] && [ -z "$t_ready" ]; then
        t_ready=$(now)
    fi
}

# The session's address answers once its gateway runs; until then the
# ingress answers 502, 503 or nothing.
t_secret= t_gateway=
while [ -z "$t_gateway" ]; do
    follow_claim
    if [ -z "$t_secret" ] && kc get secret "$session-cluster" --namespace "$environment" > /dev/null 2>&1; then
        t_secret=$(now)
        log "Its Secret $session-cluster is there."
    fi
    code=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 2 "https://$host/" || :)
    case "$code" in
        000|502|503|504) sleep 0.25 ;;
        *) t_gateway=$(now); log "Its address answers $code." ;;
    esac
done

# As a Learner's browser: the activation signs the session's user in to the
# portal, and the session's gateway then signs it in through the portal.
jar=$(mktemp)
curl -sk -L -c "$jar" -b "$jar" -o /dev/null "$portal_url$activation"
dashboard=$(curl -sk -L -c "$jar" -b "$jar" -o /dev/null -w '%{http_code} %{url_effective}' "https://$host/")
t_dashboard=$(now)
terminal=$(curl -sk -L -c "$jar" -b "$jar" -o /dev/null -w '%{http_code}' "https://$host/terminal/session/1")
t_terminal=$(now)
log "Its dashboard answers ${dashboard%% *} at ${dashboard#* }, its terminal page $terminal."

# A Learner's open dashboard polls the session's gateway, which keeps the
# portal from ending the session as orphaned; keep-session.sh polls as it
# does, until end-session.sh ends the session.
nohup "$PROOF_DIR/keep-session.sh" "$session" "$host" > "$out/keep-session.log" 2>&1 &
echo $! > "$out/keep-session.pid"

in_session() {
    kc exec --namespace "$environment" "deployment/$session" --container workshop -- bash -lc "$1"
}
in_session 'kubectl get nodes --output name && docker version --format "Docker {{.Server.Version}}"' \
    | sed 's/^/  /'
t_tools=$(now)

log "Waiting for the lab's setup to write its marker."
until in_session 'test -f ~/.local/share/workshop/cluster-ready' 2> /dev/null; do
    if ! in_session 'pgrep -f prepare-cluster.sh' > /dev/null 2>&1 \
            && ! in_session 'test -f ~/.local/share/workshop/cluster-ready' 2> /dev/null; then
        in_session 'cat /tmp/prepare-cluster.log' > "$out/prepare-cluster.log" 2>&1 || :
        die "The lab's setup ended without writing its marker; its log is in $out/prepare-cluster.log."
    fi
    sleep 2
done
t_marker=$(now)
in_session 'cat /tmp/prepare-cluster.log' > "$out/prepare-cluster.log" 2>&1 || :

# The session's kagent ingress, where the lab has one, which kagent-ui.sh's
# port-forward through the kind cluster's API server serves once the marker
# is there.
t_kagent= kagent=
if kc get workshop "$workshop" --output jsonpath='{.spec.session.ingresses[*].name}' | grep -qw kagent; then
    for attempt in $(seq 60); do
        kagent=$(curl -sk -L -c "$jar" -b "$jar" -o "$out/kagent-ui.html" -w '%{http_code}' "https://kagent-$host/" || :)
        if [ "$kagent" = 200 ]; then
            t_kagent=$(now)
            break
        fi
        sleep 1
    done
    log "Its kagent ingress answers $kagent: $(grep -o '<title>[^<]*</title>' "$out/kagent-ui.html" | head -n 1)."
fi
rm -f "$jar"
kc get pods --namespace "$environment" --selector "training.educates.dev/session.name=$session" \
    --output json > "$out/workshop-pod.json"
kc get workshopsession "$session" --output json > "$out/workshopsession.json"
follow_claim
if [ -n "$t_claim" ]; then
    kc get clusterclaim "$session" --namespace "$environment" --output json > "$out/clusterclaim.json"
    kc events --namespace "$environment" --for "clusterclaim/$session" > "$out/clusterclaim-events.txt" 2>&1 || :
fi

since() {
    awk -v a="$t_request" -v b="$1" 'BEGIN { if (b == "") print "-"; else printf "%6.1f s\n", b - a }'
}
{
    echo "Session $session of $environment, its cluster pod $(cat "$out/cluster-pod" 2> /dev/null || echo unknown)."
    echo "From the request, by the clock of this machine:"
    echo "  portal answered the request          $(since "$t_response")"
    [ -f "$out/session-seen" ] && echo "  binder saw the WorkshopSession        $(since "$(cat "$out/session-seen")")"
    if [ -n "$t_claim" ]; then
        echo "  ClusterClaim there                    $(since "$t_claim")"
        echo "  claim waits with PoolFull             $(since "$t_pool_full")"
        echo "  claim bound to its cluster pod        $(since "$t_bound")"
        echo "  claim Ready                           $(since "$t_ready")"
    fi
    echo "  Secret <session>-cluster there        $(since "$t_secret")"
    echo "  session address answers               $(since "$t_gateway")"
    echo "  dashboard loads, after activation     $(since "$t_dashboard")"
    echo "  terminal page loads                   $(since "$t_terminal")"
    echo "  kubectl and docker work in it         $(since "$t_tools")"
    echo "  lab setup's marker written            $(since "$t_marker")"
    echo "  kagent ingress serves the kagent UI   $(since "$t_kagent")"
    echo "The workshop pod, by the API server's clock:"
    jq -r '.items[0] | "  created \(.metadata.creationTimestamp), scheduled \(.status.conditions[] | select(.type == "PodScheduled") | .lastTransitionTime), workshop container started \(.status.containerStatuses[] | select(.name == "workshop") | .state.running.startedAt)"' "$out/workshop-pod.json"
    jq -r '"  WorkshopSession created \(.metadata.creationTimestamp)"' "$out/workshopsession.json"
    printf '  request sent at %s\n' "$(jq -nr --argjson t "$t_request" '$t | floor | todate')"
} | tee "$out/timeline.txt"
