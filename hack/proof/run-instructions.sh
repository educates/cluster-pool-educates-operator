#!/usr/bin/env bash

# Runs a workshop's instructions in a session as a Learner clicks them: each
# terminal:execute command of its content, page by page in order, in one
# login shell in the session's workshop container, from ~/exercises, where
# its terminal starts. The other clickable actions, which act on the
# dashboard or the editor, are listed and skipped. Each command's output and
# time go into .results/<session>/instructions.log.
#
#   run-instructions.sh <workshop directory> <session>

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# = 2 ] || die "Usage: run-instructions.sh <workshop directory> <session>"
workshop_dir=$1
session=$2
environment=$(kc get workshopsession "$session" --output jsonpath='{.spec.environment.name}')
out=$RESULTS_ROOT/$session
mkdir -p "$out"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Each fenced clickable action of each page, in order, into a file of its own.
for page in "$workshop_dir"/workshop/content/*.md; do
    awk -v dir="$work" -v page="$(basename "$page" .md)" '
        /^```[a-z]+:[a-z-]+/ { n++; kind = substr($0, 4); file = sprintf("%s/%s.%02d.%s", dir, page, n, kind); next }
        /^```$/ && file != "" { close(file); file = ""; next }
        file != "" { print > file }
    ' "$page"
done

runner=$work/run.sh
{
    echo 'cd ~/exercises'
    for block in $(ls "$work" | grep -v '^run.sh$' | sort); do
        case "$block" in
            *.terminal:execute)
                printf 'echo; echo "@@@ %s start $EPOCHREALTIME"\n' "$block"
                yq -r '.command' "$work/$block"
                printf 'echo "@@@ %s end $EPOCHREALTIME rc=$?"\n' "$block"
                ;;
            *)
                printf 'echo; echo "@@@ %s skipped"\n' "$block"
                ;;
        esac
    done
} > "$runner"

kc exec --stdin --namespace "$environment" "deployment/$session" --container workshop -- \
    sh -c 'cat > /tmp/run-instructions.sh' < "$runner"
log "Running the instructions of $(basename "$workshop_dir") in $session."
kc exec --namespace "$environment" "deployment/$session" --container workshop -- \
    bash -l /tmp/run-instructions.sh < /dev/null 2>&1 | tee "$out/instructions.log"

echo "Each command's time and exit status:"
awk '/^@@@ .* start / { start[$2] = $4 }
     /^@@@ .* end / { printf "  %-60s %6.1f s  %s\n", $2, $4 - start[$2], $5 }
     /^@@@ .* skipped/ { printf "  %-60s skipped\n", $2 }' "$out/instructions.log" | tee "$out/instructions-summary.txt"
