#!/bin/bash
# Runs everything in a throwaway folder with fake systemctl, podman, claude, ... No service is touched.
# shellcheck disable=SC2016,SC2034
# Needs Go, or a program built with -tags fixustest in $FIXUS_TEST_BIN.
set -uo pipefail
repo=$(dirname "$(dirname "$(readlink -f "$0")")")
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
real_home=$HOME
export HOME=$T/home XDG_CONFIG_HOME=$T/home/.config XDG_STATE_HOME=$T/state XDG_RUNTIME_DIR=$T/run CALLS=$T/calls FAKE=$T
unset FIXUS_CONFIG_DIR SSH_ORIGINAL_COMMAND CLAUDE_CODE_OAUTH_TOKEN ANTHROPIC_API_KEY SOPS_AGE_KEY_FILE
C=$XDG_CONFIG_HOME/fixus S=$XDG_STATE_HOME/fixus
mkdir -p "$C"/{actions.d,in-use.d} "$T"/{bin,run,state}; : > "$CALLS"
cp "$repo"/tests/stubs/* "$T/bin/"; chmod +x "$T"/bin/*
export PATH=$T/bin:$PATH
pass=0 failed=0
ok() { if [[ $2 == "$3" ]]; then pass=$((pass + 1)); else failed=$((failed + 1)); printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$1" "$3" "$2"; fi; }
has() { if [[ $2 == *"$3"* ]]; then pass=$((pass + 1)); else failed=$((failed + 1)); printf 'FAIL %s\n  want: ...%s...\n  got:  %s\n' "$1" "$3" "$2"; fi; }
hasnt() { if [[ $2 != *"$3"* ]]; then pass=$((pass + 1)); else failed=$((failed + 1)); printf 'FAIL %s\n  unexpected: %s\n  got: %s\n' "$1" "$3" "$2"; fi; }

if [[ -n ${FIXUS_TEST_BIN:-} ]]; then cp "$FIXUS_TEST_BIN" "$T/fixus"
else (cd "$repo" && HOME=$real_home XDG_CONFIG_HOME='' CGO_ENABLED=0 go build -tags fixustest -o "$T/fixus" .) || exit 1; fi
ln -s "$T/fixus" "$T/bin/fixctl"; F=$T/fixus
export FIXUS_TEST_ETC=$T/etc FIXUS_TEST_LOG=$T/log
act() { "$T/bin/fixctl" "$@" 2>&1; }

# hostconf <line>...: the config of this host; the lines replace settings with the same name
hostconf() {
    local l
    printf '%s\n' 'mode = "act"' 'engine = "podman"' 'user_units = ["app", "busy", "backup", "app-db"]' 'system_units = ["tunnel"]' \
        'quadlets = false' 'compose = true' 'containers = []' 'jobs = ["backup"]' 'limits.changes_per_hour = 10' \
        '[aliases]' 'nightly = "backup"' '[in_use]' 'busy = "always"' 'app = "never"' '[reload]' 'app = "test"' > "$C/host.toml"
    for l in "$@"; do sed -i "0,/^${l%% = *} = .*/s//$l/" "$C/host.toml"; done
}
hostconf
echo 'reload_test() { echo "reload $1" >> "$CALLS"; }' > "$C/actions.d/reload.sh"
echo 'in_use_always() { echo "someone is using it"; }' > "$C/in-use.d/always.sh"
echo 'in_use_never() { return 1; }' > "$C/in-use.d/never.sh"
echo 'more_logs() { [[ $1 == box-* ]] && echo "box log of $1"; }' > "$C/actions.d/logs.sh"
printf '#: hello <name> | says hello\naction_hello() { echo "hello $1"; }\n' > "$C/actions.d/hello.sh"

echo "== actions"
has "help lists core actions" "$(act)" "restart <unit>"
has "help lists your own" "$(act help)" "says hello"
ok "your own action runs" "$(act hello bob)" "hello bob"
has "unknown action" "$(act rm)" "refused: unknown action"
has "an action that is not in help" "$(act more-logs app)" "unknown action"
has "shell characters" "$(act logs 'app;id')" "refused: bad argument"
has "option injection" "$(act logs --all)" "refused: bad argument"
has "too many words" "$(act logs app 1 2)" "refused: too many"
has "can't call helpers" "$(act as_user id)" "refused: unknown action"
has "unlisted unit" "$(act restart sshd)" "refused: sshd is not a unit"
has "database" "$(act restart app-db)" "refused: app-db is never"
has "in use" "$(act restart busy)" "refused: someone is using it"
has "starting a running unit" "$(act start app)" "nothing done"
ok "nothing was changed so far" "$(grep -cE ' (restart|start) ' "$CALLS")" 0
has "restart" "$(act restart app)" "restart of app requested"
has "restart reached systemd" "$(< "$CALLS")" "--user restart --no-block app.service"
has "evidence is kept" "$(act evidence app)" "saved as app."
act restart tunnel >/dev/null; has "system unit uses sudo" "$(< "$CALLS")" "sudo -n systemctl restart --no-block tunnel.service"
act restart nightly >/dev/null; has "alias" "$(< "$CALLS")" "restart --no-block backup.service"
has "reload" "$(act reload app)" "app reloaded"
has "reload refused" "$(act reload busy)" "can't reload"
has "logs of any unit" "$(act logs other 5)" "log line of other"
hasnt "logs are masked" "$(act logs other 5)" "abc123def456"
ok "logs of something else" "$(act logs box-1)" "box log of box-1"
has "unknown log" "$(act logs nope)" "refused: no service"

has "a script in another language" "$(printf '#!/usr/bin/env python3\n#: pyhello <x> | hi\nimport sys\nprint(sys.argv[1:])\n' > "$C/actions.d/py"; chmod +x "$C/actions.d/py"; act pyhello you)" "['pyhello', 'you']"
has "a script's output is masked" "$(printf '#: leak | x\naction_leak() { echo "password=abc123def456"; }\n' > "$C/actions.d/leak.sh"; act leak)" "password=***"
has "helpers for scripts" "$(printf '#+: clear <app> | x\naction_clear() { want_unit "$1"; may_start; echo "cleared $unit on $ENGINE"; }\n' > "$C/actions.d/clear.sh"; act clear nightly)" "cleared backup on podman"
has "helpers refuse too" "$(act clear sshd)" "refused: sshd is not a unit"
has "and databases" "$(act clear app-db)" "refused: app-db is never"
has "unknown setting" "$(hostconf 'mode = "act"\nmoed = 1'; act units)" 'unknown setting "moed"'; hostconf

echo "== docker"
docker=('engine = "docker"' 'user_units = []' 'jobs = []'); hostconf "${docker[@]}"
has "a Compose service is a unit" "$(act restart web)" "restart of web requested"
has "found by its container name" "$(grep '^docker' "$CALLS")" "docker restart media-web-1"
has "database by service name" "$(act restart db)" "never started or restarted"
has "database by container name" "$(act restart media-db-1)" "never started or restarted"
has "database by image" "$(act restart store)" "is a database"
has "not from Compose" "$(act restart loner)" "not a unit fixus may touch"
has "its logs can be read" "$(act logs loner 5)" "log of loner"
has "two with one name" "$(act restart twin)" "more than one container"
has "units lists services" "$(act units)" "web "
hasnt "units leaves out others" "$(act units)" "loner"
has "failed lists containers" "$(act failed)" "media-bad-1"
has "start does nothing when running" "$(act start web)" "nothing done"
hostconf "${docker[@]}" 'compose = false'; has "Compose can be off" "$(act restart web)" "not a unit"
hostconf "${docker[@]}" 'containers = ["loner"]'; has "a listed container" "$(act restart loner)" "restart of loner requested"
hostconf

echo "== host rules"
P=@aaaaaaaa.bbbbbbbb
: > "$CALLS"; rm -rf "$S/host"
has "a run may restart" "$(act $P restart app)" "requested"
has "once for this problem" "$(act @bbbbbbbb restart app)" "already restarted"
has "not limited for another problem" "$(act @cccccccc restart app)" "requested"
has "a person isn't limited" "$(act restart app)" "requested"
act $P restart backup > /dev/null; has "jobs may run again" "$(act $P restart backup)" "requested"
act $P run-fixed; has "fixed: may restart again" "$(act $P restart app)" "requested"
has "audit" "$(act audit)" "run     restart app  (done)"
has "audit has refusals" "$(act audit)" "(refused or failed)"
hostconf 'limits.changes_per_hour = 3'; has "limit per hour" "$(act @dddddddd restart app)" "changes in the last hour"
has "reading isn't limited" "$(act @dddddddd logs other 5)" "log line"
hostconf 'mode = "watch"'; : > "$CALLS"
has "watch mode" "$(act $P start app)" "watch mode"
has "an undeclared function is no action" "$(printf 'action_sneaky() { echo ran; }\n' > "$C/actions.d/sneaky.sh"; act $P sneaky)" "unknown action"
has "watch mode: reading is fine" "$(act $P status app)" ""
ok "watch mode did nothing" "$(grep -cE ' (restart|start|reload) ' "$CALLS")" 0
hostconf 'mode = "ask"'; rm -rf "$S/host"
has "ask mode" "$(act $P restart app)" "approve 1"
has "asking twice is one request" "$(act $P restart app)" "approve 1"
has "a run can't approve" "$(act $P approve 1)" "refused"
has "pending" "$(act pending)" "1  restart app"
ok "nothing done yet" "$(grep -c ' restart ' "$CALLS")" 0
has "a person approves" "$(act approve 1)" "restart of app requested"
has "only once" "$(act approve 1)" "nothing pending"
hostconf 'mode = "typo"'; has "a typo in MODE stops changes" "$(act $P restart app)" "mode must be"
hostconf; rm -rf "$S/host"; mkdir -p "$S/host"
( flock 9; act $P restart app > "$T/locked" ) 9> "$S/host/lock"
has "one change at a time" "$(< "$T/locked")" "another change is busy"
rm -f "$C/actions.d/sneaky.sh"; rm -rf "$S/host"
has "remote needs root-owned config" "$(mkdir -p "$T/etc"; cp "$C/host.toml" "$T/etc/"; SSH_ORIGINAL_COMMAND='units' act)" "must be owned by root"
rm -r "${T:?}/etc"

echo "== secrets"
load() { "$F" __secrets "$1" 2>&1 | tr '\0' '\n' | sort; }
printf 'P1=1\nP2="two words"\nP3=$(touch %s/pwned)\nPATH=/evil\n' "$T" > "$T/plain.env"
has "plain file is refused" "$(load "$T/plain.env")" "refused"
ok "plain file on request" "$(ALLOW_PLAIN_SECRETS=yes load "$T/plain.env")" "P1=1
P2=two words
P3=\$(touch $T/pwned)"
ok "values are never run" "$(ls "$T/pwned" 2>/dev/null)" ""
if command -v age-keygen >/dev/null && command -v sops >/dev/null; then
    age-keygen -o "$T/age.txt" 2>/dev/null; export SOPS_AGE_KEY_FILE=$T/age.txt
    (cd "$T" && printf 'TOKEN=s3cret value\nX=1\n' > s.env && sops -e --age "$(age-keygen -y age.txt)" --input-type dotenv --output-type dotenv s.env > "$C/secrets.env")
    hasnt "file is encrypted" "$(< "$C/secrets.env")" "s3cret"
    has "sops + age file" "$(load "$C/secrets.env")" "TOKEN=s3cret value"
    has "a script can read it" "$(printf '#: usesecret | x\naction_usesecret() { load_secrets "$FIXUS_DIR/secrets.env"; echo "got ${#TOKEN}"; }\n' > "$C/actions.d/s.sh"; act usesecret)" "got 12"
else echo "(sops or age missing: encrypted file not tested)"; fi

echo "== loop"
loopconf() {  # [line]...: added before or, from a line with [, after the tables
    { printf 'monitor = "%s"\nnotifier = "%s"\nskip_checks = "IGNORE_ME"\n' "$T/bin/monitor" "${NOTIFIER:-$T/bin/notifier}"; printf '%s\n' "$@"; printf '[hosts]\nhome = "local"\n'; } > "$C/fixus.toml"
}
loopconf
echo "my runbook" > "$C/runbook.md"
loop() { "$F" run "$@" 2>&1; }
runs() { grep -c '^claude' "$CALLS"; }
age() { awk -F'\t' -v OFS='\t' -v s="$1" '{ $1 -= s } 1' "$S/$2" > "$T/x"; cp "$T/x" "$S/$2"; }
restarts() { grep -c -- '--user restart --no-block app.service' "$CALLS"; }
: > "$CALLS"; : > "$T/failing"; loop; ok "all green: no the agent" "$(runs)" 0
printf 'Apps / App: down\nApps / Other: IGNORE_ME\n' > "$T/failing"
has "dry run prints the prompt" "$(loop --dry-run --fake 'Apps / App: down')" "my runbook"
echo "not_fixed" > "$T/verdict"; echo "home restart app" > "$T/commands"
loop; ok "first failure waits" "$(runs)" 0
loop; ok "second failure runs" "$(runs)" 1
hasnt "skipped check isn't in the job" "$(head -n 4 "$T/prompt")" "IGNORE_ME"
ok "restarted once" "$(restarts)" 1
has "notified" "$(< "$T/notified")" "couldn't fix"
has "wish in the notification" "$(< "$T/notified")" "Would have helped: read the app settings"
hasnt "the agent gets no tokens" "$(< "$T/claude-env")" "TOKEN=s3cret"
loop; ok "not again within the hour" "$(runs)" 1
age 4000 attempts; loop; ok "again after an hour" "$(runs)" 2
ok "but no second restart for the same problem" "$(restarts)" 1
echo "needs_human" > "$T/verdict"; age 4000 attempts; loop; ok "needs you" "$(runs)" 3
age 4000 attempts; loop; ok "then quiet for a day" "$(runs)" 3
age 90000 attempts; loop; ok "still the same text: quiet for days" "$(runs)" 3
printf 'Apps / App: connection refused\nApps / Other: IGNORE_ME\n' > "$T/failing"; age 4000 attempts; echo fixed > "$T/verdict"; age 90000 host/restarts; loop; ok "it says something else: tried at once" "$(runs)" 4
ok "fixed clears the restart limit" "$(wc -l < "$S/host/restarts")" 0
has "wishes are counted" "$("$F" needs)" "4x app-settings"
age 4000 attempts; echo needs_human > "$T/verdict"; age 90000 attempts; loop > /dev/null
p=$(< "$S/metrics.prom")
has "metrics: runs" "$p" 'fixus_runs_total{result="needs_human"} 2'
has "metrics: waiting, with the step" "$p" 'fixus_check_waiting{check="Apps / App",step="a \"quoted\" test"'
has "metrics: the loop ran" "$p" "fixus_loop_last_run_timestamp_seconds 1"
has "metrics: host" "$p" 'fixus_host_up{host="home"} 1'
has "metrics: wishes" "$p" 'fixus_access_wanted{slug="app-settings",what="read the app settings",why="shows the wrong host"} 5'
has "metrics: refused action" "$p" 'fixus_actions_total{host="home",action="restart",outcome="refused"} 2'
has "history" "$("$F" history 1)" "needs_human  Apps / App"
echo fixed > "$T/verdict"; : > "$T/silent"; age 700000 attempts; loop >/dev/null; has "no result is reported" "$(< "$T/notified")" "fixus: failed"
has "the agent can't reset its limits" "$(FIXUS_INSIDE_RUN=1 "$F" home run-fixed 2>&1)" "refused"
has "the agent can't use the helpers" "$(FIXUS_INSIDE_RUN=1 "$F" __host uctl restart app 2>&1)" "refused"
has "or read secrets" "$(FIXUS_INSIDE_RUN=1 "$F" __secrets "$C/secrets.env" 2>&1)" "refused"
has "the agent can't pause" "$(FIXUS_INSIDE_RUN=1 "$F" pause 2>&1)" "refused"
has "the agent can't start the loop" "$(FIXUS_INSIDE_RUN=1 "$F" run --dry-run 2>&1)" "refused"
has "and is marked as inside one" "$(< "$T/claude-env")" "FIXUS_INSIDE_RUN=$T/run/fixus/runs/"
has "unknown host" "$("$F" mars restart app 2>&1)" "unknown host"
has "doctor lists every problem" "$(NOTIFIER=/nope loopconf; "$F" doctor 2>&1)" "FAIL  notifier /nope"
has "and goes on" "$("$F" doctor 2>&1)" "ok    host home answers"

# An agent of your own: the prompt on stdin, only the secrets you name, a report on stdout
cat > "$C/my-agent" <<'X'
#!/bin/bash
env > "$(dirname "$0")/agent-env"; grep -c 'my runbook' > "$(dirname "$0")/agent-prompt"
fixus home status app > /dev/null; fixus home restart sshd 2> /dev/null; fixus pause 2> /dev/null
echo "It was the app."; echo "RESULT: needs_human - look at the app"
X
chmod +x "$C/my-agent"; rm -f "$T/silent"; printf 'MY_KEY=k3y\nOTHER=n0\n' > "$T/agent.env"
own=('limits.runs_per_hour = 99' 'plain_secrets = true' "secrets = \"$T/agent.env\"" 'agent = "my-agent"' 'agent_secrets = ["MY_KEY"]' 'env.WHERE = "there"')
loopconf "${own[@]}"; n=$(runs); age 700000 attempts; loop > /dev/null
ok "another agent instead of the agent" "$(runs)" "$n"
has "its report is read" "$(tail -n 1 "$S/history.jsonl")" '"result":"needs_human"'
has "with what it used" "$(tail -n 1 "$S/history.jsonl")" '"actions":[{"host":"home","action":"status","refused":false},{"host":"home","action":"restart","refused":true}]'
ok "it gets the prompt" "$(< "$C/agent-prompt")" 1
has "the secret you named" "$(< "$C/agent-env")" "MY_KEY=k3y"
has "and [env]" "$(< "$C/agent-env")" "WHERE=there"
hasnt "and no other secret" "$(< "$C/agent-env")" "OTHER"
ok "it can't pause" "$(ls "$S/paused" 2>/dev/null)" ""
has "doctor checks it" "$(loopconf 'agent = "nope"' 'agent_secrets = ["NO_KEY"]'; "$F" doctor 2>&1)" "FAIL  agent $C/nope is installed"
has "and its secrets" "$("$F" doctor 2>&1)" "FAIL  agent secret NO_KEY"
# The example for OpenAI-style APIs, with a stand-in for the model
cat > "$T/model.py" <<'X'
import http.server, json, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        m = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["messages"]
        run = lambda i, a: {"role": "assistant", "tool_calls": [{"id": i, "type": "function", "function": {"name": "fixus", "arguments": a}}]}
        steps = [run("a", '{"args": "fixus home status app; touch %s/pwned"}' % sys.argv[1]), run("b", "nonsense"), run("c", '{"args": "home status app"}')]
        n = len(m) // 2
        a = steps[n] if n < len(steps) else {"role": "assistant", "content": "answers: %d\nRESULT: fixed - by a model" % sum(x["role"] == "tool" for x in m)}
        self.send_response(200); self.end_headers(); self.wfile.write(json.dumps({"choices": [{"message": a}]}).encode())
    def log_message(self, *a): pass
s = http.server.HTTPServer(("127.0.0.1", 0), H); print(s.server_port, flush=True); s.serve_forever()
X
exec 6< <(exec python3 "$T/model.py" "$T"); model=$!; read -r port <&6
loopconf 'limits.runs_per_hour = 99' "agent = \"$repo/examples/agents/openai.py\"" "env.AGENT_URL = \"http://127.0.0.1:$port/v1\"" 'env.AGENT_MODEL = "m"'; age 700000 attempts; loop > /dev/null
has "the example agent" "$(tail -n 1 "$S/history.jsonl")" '"summary":"by a model"'
has "answers every call" "$(cat "$S"/runs/*.log)" "answers: 3"
ok "and has no shell" "$(ls "$T/pwned" 2>/dev/null)" ""
kill "$model"; exec 6<&-; loopconf; : > "$T/silent"

cat > "$T/bin/ssh" <<'X'
#!/bin/bash
printf '%s\n' "$*" > "$FAKE/ssh-args"; while [[ $1 != -i ]]; do shift; done; cat "$2" > "$FAKE/ssh-key"; stat -c %a "$2" >> "$FAKE/ssh-key"
X
chmod +x "$T/bin/ssh"; printf 'FIXUS_SSH_KEY_MY_VPS_B64=%s\n' "$(base64 <<< 'the key')" > "$T/key.env"
loopconf 'plain_secrets = true' "secrets = \"$T/key.env\"" 'hosts.my-vps = "me@vps:2222"'; sed -i 's/^\[hosts\]//; s/^home = /hosts.home = /' "$C/fixus.toml"
"$F" my-vps restart app; ok "an SSH key from the secrets" "$(< "$T/ssh-key")" "the key
600"
has "and the port" "$(< "$T/ssh-args")" "-p 2222 -- me@vps restart app"
echo "== pause, limits, known fixes"
loopconf; rm -f "$T/silent"; rm -rf "$S"; : > "$CALLS"
echo not_fixed > "$T/verdict"; printf 'Apps / App: down\nApps / Slow: late\n' > "$T/failing"; loop > /dev/null
"$F" pause 2h > /dev/null; loop > /dev/null; ok "paused: no the agent" "$(runs)" 0
has "metrics: paused" "$(< "$S/metrics.prom")" "fixus_paused 1"
echo $(($(date +%s) - 5)) > "$S/paused"; known=('[known_fixes]' '"Apps / App" = "home start app"' '"Apps / Slow" = "home reload busy"'); loopconf "${known[@]}"
loop > /dev/null; ok "pause ends; the refused known fix goes to the agent" "$(runs)" 1
has "with what was tried" "$(< "$T/prompt")" "Apps / Slow: late (already tried, didn't help: fixus home reload busy)"
hasnt "the other one waits a round" "$(sed -n 1,4p "$T/prompt")" "Apps / App"
echo 'Apps / Slow: late' > "$T/failing"; loop > /dev/null
has "known fix worked" "$(< "$T/notified")" "Known fix: fixus home start app"
has "and is in the history" "$("$F" history 1)" "fixed  Apps / App"
printf 'Apps / App: down\n' > "$T/failing"; loop > /dev/null; loop > /dev/null; n=$(runs); loop > /dev/null
ok "known fix didn't help: the agent" "$(runs)" $((n + 1))
has "told so" "$(< "$T/prompt")" "already tried, didn't help: fixus home start app"
loopconf 'limits.runs_per_hour = 2' "${known[@]}"; age 4000 attempts; n=$(runs); loop > /dev/null
ok "run limit" "$(runs)" "$n"; has "says so" "$(< "$T/notified")" "2 runs in the last hour"
loopconf 'watch = true' "${known[@]}"; age 700000 attempts; : > "$CALLS"; loop > /dev/null
hasnt "watch: no known fix" "$(< "$CALLS")" "start app"; ok "but the agent looks" "$(runs)" 1
has "watch: nobody changes anything" "$("$F" home restart app 2>&1)" "only watches"
has "reading is fine" "$("$F" home units 2>&1)" "tunnel"
loopconf

echo "== runs at the same time, standby"
rm -rf "$S" "$T/run/fixus"; : > "$CALLS"; echo not_fixed > "$T/verdict"; R=$T/run/fixus/runs
printf 'Apps / One: down\n' > "$T/failing"; loop > /dev/null
mkdir -p "$R/busy"; echo 'Apps / One' > "$R/busy/checks"; exec 5> "$R/busy/lock"; flock 5
loop > /dev/null; ok "a check that is being worked on isn't given out again" "$(runs)" 0
printf 'Apps / One: down\nApps / Two: down\n' > "$T/failing"; loop > /dev/null; loop > /dev/null
ok "another one doesn't wait for it" "$(runs)" 1
has "and the agent knows about the other run" "$(grep -A1 'Other fixus runs' "$T/prompt")" "- Apps / One"
has "metrics: busy" "$(< "$S/metrics.prom")" "fixus_loop_running 1"
mkdir -p "$R/busy2"; exec 6> "$R/busy2/lock"; flock 6; rm "$S/attempts"
has "not more than MAX_PARALLEL" "$(loop)" "2 runs busy"; exec 6>&-
exec 5>&-; loop > /dev/null; has "a worker that died is cleaned up" "$(ls "$R")" ""; ok "and its check goes to the agent" "$(tail -n 1 <<< "$(cut -f2 "$S/attempts")")" "Apps / Two"
has "its check" "$(< "$S/attempts")" "Apps / One"
mkdir "$R/never"; echo 'Apps / One' > "$R/never/checks"; touch -d '10 minutes ago' "$R/never"; loop > /dev/null
ok "a worker that never started too" "$(ls "$R")" ""
has "a finished run can't act" "$(FIXUS_INSIDE_RUN=$R/gone "$F" home restart app 2>&1)" "this run has ended"
printf '#!/bin/sh\necho "$@" > "%s/beat"\n' "$T" > "$T/beat.sh"; chmod +x "$T/beat.sh"; loopconf 'standby.for = "main"' "heartbeat = \"$T/beat.sh\""; rm "$S/attempts"; n=$(runs)
"$F" home beat main; has "standby waits" "$(loop)" "main is on duty"; ok "without the agent" "$(runs)" "$n"; ok "and is alive" "$(cat "$T/beat")" "true"
loopconf 'standby.for = "main"'
touch -d '1 hour ago' "$S/host/controllers/main"; loop > /dev/null; ok "and takes over" "$(runs)" $((n + 1))
loopconf 'standby.beat_to = ["home"]' 'standby.name = "main"'; loop > /dev/null
has "the main one tells it is alive" "$(act controllers)" "main 0"; loopconf
touch "$T/upgrading"; has "no changes during an upgrade" "$(act @abababab restart app)" "fixus-upgrade-wiki is running"; rm "$T/upgrading"

echo "== upgrade"
if unshare -r true 2>/dev/null; then   # looks like root, but isn't
    mkdir -p "$T"/{etc/upgrades.d,log}
    git init -q --bare -b main "$T/remote.git"; git clone -q "$T/remote.git" "$T/repo" 2>/dev/null
    g() { git -C "$T/repo" "$@"; }
    g config user.name t; g config user.email t@example.com; g checkout -q -B main
    echo 'Image=example/app:1.0.0' > "$T/repo/app.container"; g add .; g commit -q -m one; g push -q -u origin main
    cat > "$T/etc/host.toml" <<X
[upgrade]
repo = "$T/repo"
quadlets = "$T/repo"
backup_dir = "$T/backup"
deploy = 'echo deploy >> "\$CALLS"'
X
    cat > "$T/etc/upgrades.d/app.toml" <<X
image = "example/app"
units = ["app"]
ready_command = '! grep -q ":2.0.0" "$T/repo/app.container"'
ready_timeout = "1s"
after = 'echo after >> "\$CALLS"'
database = { container = "app-db", user = "u", name = "d" }
X
    cat > "$T/etc/upgrades.d/own.sh" <<'X'
VERSION_RE=
upgrade() { log "hello"; [[ $version != bad ]] || die "no good"; [[ $version != crash ]] || exit 7; newer 1.9 1.10 && status "ok $version"; }
X
    up() { env -u HOME GIT_CONFIG_GLOBAL=/dev/null unshare -r "$F" __upgrade "$@" > "$T/up.out" 2>&1; cat "$T/log/$1.status"; }
    image() { cat "$T/repo/app.container"; }
    has "bad version" "$(up app 'latest')" "doesn't look like a version"
    has "older version" "$(up app 0.9.0)" "not newer"
    ok "upgrade" "$(up app 1.1.0)" "ok 1.0.0 -> 1.1.0"
    ok "new version is in git" "$(git -C "$T/remote.git" show main:app.container)" "Image=example/app:1.1.0"
    has "with what comes after" "$(< "$CALLS")" "after"
    has "a script of your own" "$(up own 5)" "ok 5"
    has "that says no" "$(up own bad)" "failed: no good"
    has "that crashes" "$(up own crash)" "failed: the recipe stopped"
    : > "$CALLS"
    has "unhealthy: rolled back" "$(up app 2.0.0)" "rolled-back to 1.1.0"
    ok "old version is back" "$(image)" "Image=example/app:1.1.0"
    ok "also in git" "$(git -C "$T/remote.git" show main:app.container)" "Image=example/app:1.1.0"
    has "database restored" "$(< "$CALLS")" "pg_restore"
    mv "$T/remote.git" "$T/gone.git"; has "git down: nothing deployed" "$(up app 1.2.0)" "nothing changed"
    ok "and nothing left behind" "$(image)$(g status --porcelain)" "Image=example/app:1.1.0"
    mv "$T/gone.git" "$T/remote.git"; printf '#!/bin/sh\nexit 1\n' > "$T/remote.git/hooks/pre-receive"; chmod +x "$T/remote.git/hooks/pre-receive"
    has "push refused: undone" "$(up app 1.2.0)" "undone, nothing deployed"
    ok "commit is gone" "$(image)$(g log origin/main..main --oneline)" "Image=example/app:1.1.0"
    touch "$T/no-dump"; : > "$CALLS"; has "no backup, no upgrade" "$(up app 1.3.0)" "database dump failed"
    hasnt "no backup, no deploy" "$(< "$CALLS")" "deploy"
else echo "(user namespaces are off: upgrades not tested)"; fi

echo "== install"
mkdir -p "$T/new"; setup() { (unset SOPS_AGE_KEY_FILE; export HOME=$T/new XDG_CONFIG_HOME=$T/new/.config XDG_STATE_HOME=$T/new/state; "$F" "$@" 2>&1); }
has "before setup" "$(setup doctor)" "no config"
has "setup refuses a bad address" "$(printf 'gatus\nnot an address\n' | setup init)" "isn't an address"
if command -v sops age-keygen > /dev/null; then
    has "guided setup" "$(printf 'gatus\nhttp://127.0.0.1:1/\npushover\nmy app\nuser=1\n\n' | setup init)" "watch mode"
    hasnt "its secrets are encrypted" "$(cat "$T/new/.config/fixus/secrets.env")" "my app"
    ok "and complete" "$(SOPS_AGE_KEY_FILE=$T/new/.config/sops/age/keys.txt load "$T/new/.config/fixus/secrets.env")" "PUSHOVER_APP_TOKEN=my app
PUSHOVER_USER_KEY=user=1"
else echo "skipped: no sops and age"; printf 'gatus\nhttp://127.0.0.1:1\nstdout\n\n' | setup init > /dev/null; fi
has "its config works" "$(setup hosts)" "home"
has "the timer is there" "$(cat "$T/new/.config/systemd/user/fixus.service")" "fixus run"
has "setup won't overwrite" "$(setup init < /dev/null)" "exists already"
has "new hosts only watch" "$(cat "$T/new/.config/fixus/host.toml")" 'mode = "watch"'
has "host name can't be a command" "$(setup host add history me@x)" "pick another name"
has "bad destination" "$(setup host add vps '-oProxyCommand=x')" "usage"
has "the agent can't add hosts" "$(FIXUS_INSIDE_RUN=1 setup host add vps me@x)" "refused"

echo "== migrate"
O=$T/old; mkdir -p "$O/upgrades.d"
cat > "$O/fixus.conf" <<'X'
HOSTS=([home]=local [vps]=me@vps:22)
base=/srv
SECRETS=$base/secrets.env
MONITOR=gatus
export GATUS_URL=http://127.0.0.1:8080
SKIP_CHECKS='it\.s "odd"'
KNOWN_FIXES=(["Media / Jellyfin"]="home start jellyfin")
RETRY_AFTER=1800 MY_OWN=1
X
cat > "$O/host.conf" <<'X'
MODE=ask ALLOW_QUADLETS=no
USER_UNITS=(backup "two words")
NO_RESTART='^(.*-db)$'
ARR=([sonarr]="http://127.0.0.1:8989/api/v3 /srv/config.xml")
X
printf 'IMAGE=a/b\nUNITS=(b)\nDB=(b-db u n)\nREADY_URL=http://x/\n' > "$O/upgrades.d/b.sh"; printf 'upgrade() { true; }\n' > "$O/upgrades.d/apt.sh"
has "migrate" "$("$F" migrate "$O" 2>&1)" "still there"
ok "controller" "$(grep -v '^#' "$O/fixus.toml")" 'monitor = "gatus"
monitor_url = "http://127.0.0.1:8080"
secrets = "/srv/secrets.env"
skip_checks = '"'it\\.s \"odd\"'"'

[hosts]
home = "local"
vps = "me@vps:22"

[known_fixes]
"Media / Jellyfin" = "home start jellyfin"

[limits]
retry_after = "1800s"

[env]
MY_OWN = "1"'
ok "host" "$(grep -v '^#' "$O/host.toml")" 'mode = "ask"
quadlets = false
user_units = ["backup", "two words"]
never = "^(.*-db)$"

[arr.sonarr]
url = "http://127.0.0.1:8989/api/v3"
config = "/srv/config.xml"'
has "recipe" "$(cat "$O/upgrades.d/b.toml")" 'container = "b-db"'
ok "scripts stay scripts" "$(ls "$O/upgrades.d")" "apt.sh
b.sh
b.toml"
echo "$pass passed, $failed failed"; (( failed == 0 ))
