#!/usr/bin/env bash

# Runs a workshop's instructions in a session as a Learner clicks them, page
# by page in order, in one login shell in the session's workshop container,
# from ~/exercises, where its terminal starts:
#
# - terminal:execute runs its command in that shell. One for another
#   terminal, such as session: 2, runs in the background as that terminal,
#   from ~/exercises, its output in /tmp/terminal-<n>.log, and the next
#   action waits 3 s for it to start, as a Learner would.
# - terminal:interrupt sends that terminal's command an interrupt, as Ctrl-C
#   does.
# - editor:replace-matching-text replaces the first exact match in its file
#   and saves it, as the editor does.
# - workshop:copy, on a page that opens the kagent UI, is a message the
#   Learner pastes into the UI's chat. With CHAT_AGENT naming the agent the
#   lab has them select, it is sent to that agent with the kagent CLI, which
#   talks to the same kagent controller as the UI, in one conversation per
#   page.
#
# The other actions, which only show the editor or a dashboard, are listed
# and skipped. Each action's output and time go into
# .results/<session>/instructions.log.
#
#   [CHAT_AGENT=<agent>] run-instructions.sh <workshop directory> <session>

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# = 2 ] || die "Usage: [CHAT_AGENT=<agent>] run-instructions.sh <workshop directory> <session>"
workshop_dir=$1
session=$2
chat_agent=${CHAT_AGENT:-}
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

# What editor:replace-matching-text does, for the one form the labs use.
replace_py='
import json, os, sys
action = json.loads(sys.argv[1])
if action.get("isRegex") or action.get("start") is not None or action.get("stop") is not None \
        or action.get("count") not in (None, 0, 1):
    sys.exit("run-instructions.sh makes only the first exact replacement")
path = os.path.expanduser(action["file"])
with open(path) as f:
    text = f.read()
if action["match"] not in text:
    sys.exit("No match in " + path)
with open(path, "w") as f:
    f.write(text.replace(action["match"], action["replacement"], 1))
print("Replaced the first match in " + path)
'

start() {
    printf 'echo; echo "@@@ %s start $EPOCHREALTIME"\n' "$1"
}
end() {
    printf 'echo "@@@ %s end $EPOCHREALTIME rc=%s"\n' "$1" "${2:-\$?}"
}

runner=$work/run.sh
{
    echo 'cd ~/exercises'
    current_page= kagent_ui= chatting=
    for block in $(ls "$work" | grep -v '^run.sh$' | sort); do
        file=$work/$block
        page=${block%%.*}
        kind=${block##*.}
        if [ "$page" != "$current_page" ]; then
            current_page=$page kagent_ui= chatting=
        fi
        case "$kind" in
            terminal:execute)
                terminal=$(yq -r '.session // 1' "$file")
                start "$block"
                if [ "$terminal" = 1 ]; then
                    yq -r '.command' "$file"
                    end "$block"
                else
                    printf 'setsid bash -c %q >> /tmp/terminal-%s.log 2>&1 < /dev/null &\n' \
                        "cd ~/exercises && $(yq -r '.command' "$file")" "$terminal"
                    printf 'echo $! > /tmp/terminal-%s.pid; sleep 3\n' "$terminal"
                    end "$block" "terminal-$terminal"
                fi
                ;;
            terminal:interrupt)
                terminal=$(yq -r '.session // 1' "$file")
                start "$block"
                printf 'if [ -f /tmp/terminal-%s.pid ]; then kill -INT -- "-$(cat /tmp/terminal-%s.pid)"; sleep 1; rm -f /tmp/terminal-%s.pid; fi\n' \
                    "$terminal" "$terminal" "$terminal"
                end "$block"
                ;;
            editor:replace-matching-text)
                start "$block"
                printf 'python3 -c %q %q\n' "$replace_py" "$(yq -o json -I0 '.' "$file")"
                end "$block"
                ;;
            dashboard:create-dashboard|dashboard:open-dashboard)
                # Its url holds a Hugo shortcode, which isn't YAML.
                [ "$(sed -n 's/^name: *//p' "$file")" = kagent ] && kagent_ui=1
                printf 'echo; echo "@@@ %s skipped"\n' "$block"
                ;;
            workshop:copy)
                if [ -n "$chat_agent" ] && [ -n "$kagent_ui" ]; then
                    start "$block"
                    if [ -z "$chatting" ]; then
                        printf 'CHAT_SESSION=$(kagent agent session create --agent %q -o json | jq -r .session.id) && echo "A conversation with %s: $CHAT_SESSION"\n' \
                            "$chat_agent" "$chat_agent"
                        chatting=1
                    fi
                    printf 'kagent agent invoke --session "$CHAT_SESSION" --task %q\n' "$(yq -r '.text' "$file")"
                    end "$block"
                else
                    printf 'echo; echo "@@@ %s skipped"\n' "$block"
                fi
                ;;
            *)
                printf 'echo; echo "@@@ %s skipped"\n' "$block"
                ;;
        esac
    done
    # What still runs in another terminal, as a Learner closing the session.
    echo 'for pid in /tmp/terminal-*.pid; do [ -f "$pid" ] && kill -INT -- "-$(cat "$pid")" 2> /dev/null; rm -f "$pid"; done'
} > "$runner"

kc exec --stdin --namespace "$environment" "deployment/$session" --container workshop -- \
    sh -c 'cat > /tmp/run-instructions.sh' < "$runner"
log "Running the instructions of $(basename "$workshop_dir") in $session."
kc exec --namespace "$environment" "deployment/$session" --container workshop -- \
    bash -l /tmp/run-instructions.sh < /dev/null 2>&1 | tee "$out/instructions.log"

echo "Each action's time and exit status:"
awk '/^@@@ .* start / { start[$2] = $4 }
     /^@@@ .* end / { printf "  %-60s %6.1f s  %s\n", $2, $4 - start[$2], $5 }
     /^@@@ .* skipped/ { printf "  %-60s skipped\n", $2 }' "$out/instructions.log" | tee "$out/instructions-summary.txt"
