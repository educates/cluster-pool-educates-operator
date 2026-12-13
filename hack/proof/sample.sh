#!/usr/bin/env bash

# Samples what a cluster pod uses, every few seconds, until stopped: as the
# kubelet reports it, through the API server's proxy to its stats summary,
# beside what Docker inside the pod reports. One JSON line a sample, into
# .results/<cluster pod>/samples.jsonl; the kubelet's view of the session's
# workshop pod too, when one is named.
#
#   sample.sh <cluster pod> [<workshop namespace>/<session>]
#
# INTERVAL is the seconds between samples, 10 by default. Every sixth
# sample also asks Docker how much of its data root it uses.

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# -ge 1 ] || die "Usage: sample.sh <cluster pod> [<workshop namespace>/<session>]"
pod=$1
session=${2:-}
interval=${INTERVAL:-10}
out=$RESULTS_ROOT/$pod/samples.jsonl
until node=$(kc get pod "$pod" --namespace "$NAMESPACE" --output jsonpath='{.spec.nodeName}') && [ -n "$node" ]; do
    sleep 1
done
mkdir -p "$(dirname "$out")"

log "Sampling $pod every $interval s into $out."
count=0
while :; do
    t=$(now)
    if ! summary=$(kc get --raw "/api/v1/nodes/$node/proxy/stats/summary"); then
        sleep "$interval"
        continue
    fi
    raw=$(kc exec "$pod" --namespace "$NAMESPACE" -- \
        docker stats --no-stream --format '{{json .}}' 2> /dev/null) || raw=
    docker_stats=$(printf '%s\n' "$raw" | jq -s -c . 2> /dev/null) || docker_stats=null
    docker_df=null
    if [ $((count % 6)) = 0 ]; then
        raw=$(kc exec "$pod" --namespace "$NAMESPACE" -- \
            sh -c 'du -sxb /var/lib/docker | cut -f1; docker system df --format "{{json .}}"' 2> /dev/null) || raw=
        docker_df=$(printf '%s\n' "$raw" | jq -s -c '{data_root_bytes: .[0], system_df: .[1:]}' 2> /dev/null) \
            || docker_df=null
    fi
    jq -c --argjson t "$t" --arg pod "$pod" --arg namespace "$NAMESPACE" --arg session "$session" \
        --argjson docker_stats "$docker_stats" --argjson docker_df "$docker_df" '
        def usage(p): {
            cpu_nanocores: p.cpu.usageNanoCores,
            memory_working_set: p.memory.workingSetBytes,
            memory_usage: p.memory.usageBytes,
            memory_rss: p.memory.rssBytes,
            ephemeral_used: p["ephemeral-storage"].usedBytes,
            volumes: ([p.volume[]? | {(.name): .usedBytes}] | add)
        };
        {
            t: $t,
            node: {memory_working_set: .node.memory.workingSetBytes, fs_available: .node.fs.availableBytes},
            cluster_pod: ([.pods[] | select(.podRef.name == $pod and .podRef.namespace == $namespace)][0]
                | if . == null then null else usage(.) end),
            session: (if $session == "" then null else
                ([.pods[] | select(.podRef.namespace == ($session | split("/")[0])
                    and (.podRef.name | startswith($session | split("/")[1])))][0] // null
                 | if . == null then null else usage(.) end) end),
            docker_stats: $docker_stats,
            docker_df: $docker_df
        }' <<< "$summary" >> "$out"
    count=$((count + 1))
    sleep "$interval"
done
