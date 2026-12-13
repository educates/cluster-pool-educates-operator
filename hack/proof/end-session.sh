#!/usr/bin/env bash

# Ends a session through its portal's REST API, as a Site does when a
# Learner ends one, stops the poller start-session.sh started for it, and
# waits until its WorkshopSession is gone, and with it the Secret its
# cluster pod gave it. The cluster pod stays, for cluster-pod.sh delete.
#
#   end-session.sh <portal> <session>

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# = 2 ] || die "Usage: end-session.sh <portal> <session>"
portal=$1
session=$2
out=$RESULTS_ROOT/$session

portal_get "$(portal_token "$portal")" "$(portal_url "$portal")/workshops/session/$session/terminate/" > /dev/null
log "Asked $portal to end the session $session."
if [ -f "$out/keep-session.pid" ]; then
    kill "$(cat "$out/keep-session.pid")" 2> /dev/null || :
    rm -f "$out/keep-session.pid"
fi
kc wait --for=delete "workshopsession/$session" --timeout=5m
log "The session $session is gone."
