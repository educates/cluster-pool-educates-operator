#!/usr/bin/env bash

# Ends a session through its portal's REST API, as a Site does when a
# Learner ends one, stops the poller start-session.sh started for it, and
# waits until its WorkshopSession is gone, and with it the Secret its
# cluster pod gave it.
#
#   end-session.sh <portal> <session>
#
# A session whose cluster claim start-session.sh followed has its cluster
# pod deleted by the claim's release: this then waits until the claim and
# the cluster pod are gone too, and times each from the request to end the
# session, into .results/<session>/release.txt. A cluster pod bound by
# bind-session.sh stays, for cluster-pod.sh delete.

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# = 2 ] || die "Usage: end-session.sh <portal> <session>"
portal=$1
session=$2
out=$RESULTS_ROOT/$session
environment=$(kc get workshopsession "$session" --output jsonpath='{.spec.environment.name}')
claim_uid=$(cat "$out/claim-uid" 2> /dev/null || :)

t_end=$(now)
portal_get "$(portal_token "$portal")" "$(portal_url "$portal")/workshops/session/$session/terminate/" > /dev/null
log "Asked $portal to end the session $session."
if [ -f "$out/keep-session.pid" ]; then
    kill "$(cat "$out/keep-session.pid")" 2> /dev/null || :
    rm -f "$out/keep-session.pid"
fi
kc wait --for=delete "workshopsession/$session" --timeout=5m
t_session=$(now)
log "The session $session is gone."
[ -n "$claim_uid" ] || exit 0

# The claim goes with the session's namespace, and its release deletes its
# cluster pod, which the pod's labels name by the claim's UID.
pod=$(cat "$out/cluster-pod" 2> /dev/null || echo unknown)
t_claim= t_pod=
for attempt in $(seq 300); do
    if [ -z "$t_claim" ] && ! kc get clusterclaim "$session" --namespace "$environment" > /dev/null 2>&1; then
        t_claim=$(now)
        log "Its ClusterClaim is gone."
    fi
    if [ -z "$t_pod" ] && [ -z "$(kc get pods --all-namespaces --output name \
            --selector "clusterpool.operators.educates.dev/claim-uid=$claim_uid")" ]; then
        t_pod=$(now)
        log "Its cluster pod $pod is gone."
    fi
    [ -n "$t_claim" ] && [ -n "$t_pod" ] && break
    sleep 1
done

since() {
    awk -v a="$t_end" -v b="$1" 'BEGIN { if (b == "") print "not within 5 minutes"; else printf "%6.1f s\n", b - a }'
}
{
    echo "Session $session of $environment, its cluster pod $pod."
    echo "From the request to end it, by the clock of this machine:"
    echo "  WorkshopSession gone                  $(since "$t_session")"
    echo "  ClusterClaim gone                     $(since "$t_claim")"
    echo "  cluster pod gone                      $(since "$t_pod")"
} | tee "$out/release.txt"
kc events --namespace "$environment" --for "clusterclaim/$session" > "$out/release-events.txt" 2>&1 || :
