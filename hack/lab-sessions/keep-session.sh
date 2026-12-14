#!/usr/bin/env bash

# Keeps a session that a script drives, with no browser on it, from being
# ended as orphaned. The portal ends a session whose gateway has not been
# polled for its orphaned period, which a Site's portal sets to 5 minutes;
# a Learner's open dashboard polls the gateway's /session/poll every 15
# seconds. This polls it as the dashboard does, until the session is gone.
# The gateway only notes the time of the poll: nothing on the cluster
# changes. start-session.sh starts it, and end-session.sh stops it.
#
#   keep-session.sh <session> <session host>

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# = 2 ] || die "Usage: keep-session.sh <session> <session host>"
session=$1
host=$2

log "Polling $session at https://$host/session/poll every 15 s."
while kc get workshopsession "$session" > /dev/null 2>&1; do
    curl -sk -o /dev/null --max-time 5 "https://$host/session/poll?hidden=false" || :
    sleep 15
done
log "The session $session is gone."
