#!/bin/bash
# Runs everything in a throwaway folder with fake systemctl, podman, claude, ... No service is touched.
# shellcheck disable=SC2016,SC2034
set -uo pipefail
repo=$(dirname "$(dirname "$(readlink -f "$0")")")
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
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

# fixus-host sets its own PATH; the copy used here looks at the fakes first
cp -R "$repo"/{bin,lib,host,monitors,notifiers,prompts} "$T/"  2>/dev/null
cp "$repo"/tests/stubs/* "$T/bin/"; chmod +x "$T"/bin/*
sed -i "s#^export PATH=#export PATH=$T/bin:#" "$T/host/fixus-host"
act() { "$T/host/fixus-host" "$@" 2>&1; }

cat > "$C/host.conf" <<'X'
USER_UNITS=(app busy backup app-db)
SYSTEM_UNITS=(tunnel)
ALLOW_QUADLETS=no
ALIASES=([nightly]=backup)
IN_USE=([busy]=always [app]=never)
NO_RESTART_LIMIT=(backup)
RELOAD=([app]=test)
reload_test() { echo "reload $1" >> "$CALLS"; }
X
echo 'in_use_always() { echo "someone is using it"; }' > "$C/in-use.d/always.sh"
echo 'in_use_never() { return 1; }' > "$C/in-use.d/never.sh"
echo 'more_logs() { [[ $1 == box-* ]] && echo "box log of $1"; }' > "$C/actions.d/logs.sh"
printf '#: hello <name> | says hello\naction_hello() { echo "hello $1"; }\n' > "$C/actions.d/hello.sh"

echo "== actions"
has "help lists core actions" "$(act)" "restart <unit>"
has "help lists your own" "$(act help)" "says hello"
ok "your own action runs" "$(act hello bob)" "hello bob"
has "unknown action" "$(act rm)" "refused: unknown action"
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

echo "== docker"
cp "$C/host.conf" "$T/host.conf.kept"; printf 'ENGINE=docker\nUSER_UNITS=()\nNO_RESTART_LIMIT=()\n' >> "$C/host.conf"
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
echo 'ALLOW_COMPOSE=no' >> "$C/host.conf"; has "Compose can be off" "$(act restart web)" "not a unit"
echo 'CONTAINERS=(loner)' >> "$C/host.conf"; has "a listed container" "$(act restart loner)" "restart of loner requested"
cp "$T/host.conf.kept" "$C/host.conf"

echo "== monitors"
mkdir -p "$T/fakecurl"; printf '#!/bin/bash\ncat > /dev/null; cat "$FAKE/http" 2>/dev/null\n' > "$T/fakecurl/curl"; chmod +x "$T/fakecurl/curl"
mon() { PATH=$T/fakecurl:$PATH KUMA_URL=http://x ALERTMANAGER_URL=http://x "$T/monitors/$1.sh" "${@:2}" < /dev/null 2>&1; echo "rc $?"; }
printf 'monitor_status{monitor_id="1",monitor_name="Wiki",monitor_type="http"} 1\nmonitor_status{monitor_id="2",monitor_name="My \\"DB\\"",monitor_type="port"} 0\n' > "$T/http"
ok "kuma: failing" "$(mon uptime-kuma)" 'My \"DB\": down
rc 1'
has "kuma: all" "$(mon uptime-kuma --all)" "ok    Wiki"
echo 'monitor_status{monitor_name="Wiki"} 1' > "$T/http"; ok "kuma: fine" "$(mon uptime-kuma)" "rc 0"
echo 'login page' > "$T/http"; has "kuma: wrong answer is not fine" "$(mon uptime-kuma)" "rc 2"
echo '[{"labels":{"alertname":"Disk full","instance":"vps:9100"},"annotations":{"summary":"90 %\nused"}}]' > "$T/http"
ok "alertmanager: firing" "$(mon alertmanager)" "Disk full / vps:9100: 90 % used
rc 1"
echo '[]' > "$T/http"; ok "alertmanager: fine" "$(mon alertmanager)" "rc 0"
rm "$T/http"; echo 'x' > "$T/http"; has "alertmanager: wrong answer is not fine" "$(mon alertmanager)" "rc 2"

echo "== host rules"
conf() { sed -i '/^MODE=/d; /^MAX_CHANGES/d' "$C/host.conf"; [[ -z ${1:-} ]] || echo "$1" >> "$C/host.conf"; }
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
conf MAX_CHANGES_PER_HOUR=3; has "limit per hour" "$(act @dddddddd restart app)" "changes in the last hour"
has "reading isn't limited" "$(act @dddddddd logs other 5)" "log line"
conf MODE=watch; : > "$CALLS"
has "watch mode" "$(act $P start app)" "watch mode"
has "watch mode: undeclared actions too" "$(printf 'action_sneaky() { echo ran; }\n' > "$C/actions.d/sneaky.sh"; act $P sneaky)" "watch mode"
has "watch mode: reading is fine" "$(act $P status app)" ""
ok "watch mode did nothing" "$(grep -cE ' (restart|start|reload) ' "$CALLS")" 0
conf MODE=ask; rm -rf "$S/host"
has "ask mode" "$(act $P restart app)" "approve 1"
has "asking twice is one request" "$(act $P restart app)" "approve 1"
has "a run can't approve" "$(act $P approve 1)" "refused"
has "pending" "$(act pending)" "1  restart app"
ok "nothing done yet" "$(grep -c ' restart ' "$CALLS")" 0
has "a person approves" "$(act approve 1)" "restart of app requested"
has "only once" "$(act approve 1)" "nothing pending"
conf MODE=typo; has "a typo in MODE stops changes" "$(act $P restart app)" "MODE must be"
conf; rm -rf "$S/host"; mkdir -p "$S/host"
( flock 9; sed 's#flock -w 20#flock -w 0#' -i "$T/host/guard.sh"; act $P restart app > "$T/locked" ) 9> "$S/host/lock"
has "one change at a time" "$(< "$T/locked")" "another change is busy"
rm -f "$C/actions.d/sneaky.sh"; rm -rf "$S/host"
has "remote needs root-owned config" "$(SSH_ORIGINAL_COMMAND='units' act 2>&1)" "refused:"

echo "== secrets"
# shellcheck source=lib/secrets.sh
source "$repo/lib/secrets.sh"
printf 'P1=1\nP2="two words"\nP3=$(touch %s/pwned)\nPATH=/evil\n' "$T" > "$T/plain.env"
has "plain file is refused" "$(load_secrets "$T/plain.env" 2>&1)" "refused"
ok "plain file on request" "$(ALLOW_PLAIN_SECRETS=yes; load_secrets "$T/plain.env"; echo "$P1|$P2|$P3|${PATH:0:5}")" "1|two words|\$(touch $T/pwned)|${PATH:0:5}"
ok "values are never run" "$(ls "$T/pwned" 2>/dev/null)" ""
if command -v age-keygen >/dev/null && command -v sops >/dev/null; then
    age-keygen -o "$T/age.txt" 2>/dev/null; export SOPS_AGE_KEY_FILE=$T/age.txt
    (cd "$T" && printf 'TOKEN=s3cret value\nX=1\n' > s.env && sops -e --age "$(age-keygen -y age.txt)" --input-type dotenv --output-type dotenv s.env > "$C/secrets.env")
    hasnt "file is encrypted" "$(< "$C/secrets.env")" "s3cret"
    ok "sops + age file" "$(load_secrets "$C/secrets.env"; echo "$TOKEN")" "s3cret value"
else echo "(sops or age missing: encrypted file not tested)"; fi

echo "== loop"
cat > "$C/fixus.conf" <<'X'
HOSTS=([home]=local)
MONITOR=$FAKE/bin/monitor
NOTIFIER=$FAKE/bin/notifier
SKIP_CHECKS='IGNORE_ME'
X
echo "my runbook" > "$C/runbook.md"
loop() { "$T/bin/fixus" run "$@" 2>&1; }
runs() { grep -c '^claude' "$CALLS"; }
age() { awk -F'\t' -v OFS='\t' -v s="$1" '{ $1 -= s } 1' "$S/$2" > "$T/x"; cp "$T/x" "$S/$2"; }
restarts() { grep -c -- '--user restart --no-block app.service' "$CALLS"; }
: > "$CALLS"; : > "$T/failing"; loop; ok "all green: no Claude" "$(runs)" 0
printf 'Apps / App: down\nApps / Other: IGNORE_ME\n' > "$T/failing"
has "dry run prints the prompt" "$(loop --dry-run --fake 'Apps / App: down')" "my runbook"
echo "not_fixed" > "$T/verdict"; echo "home restart app" > "$T/commands"
loop; ok "first failure waits" "$(runs)" 0
loop; ok "second failure runs" "$(runs)" 1
hasnt "skipped check isn't in the job" "$(head -n 4 "$T/prompt")" "IGNORE_ME"
ok "restarted once" "$(restarts)" 1
has "notified" "$(< "$T/notified")" "couldn't fix"
has "wish in the notification" "$(< "$T/notified")" "Would have helped: read the app settings"
hasnt "Claude gets no tokens" "$(< "$T/claude-env")" "TOKEN=s3cret"
loop; ok "not again within the hour" "$(runs)" 1
age 4000 attempts; loop; ok "again after an hour" "$(runs)" 2
ok "but no second restart for the same problem" "$(restarts)" 1
echo "needs_human" > "$T/verdict"; age 4000 attempts; loop; ok "needs you" "$(runs)" 3
age 4000 attempts; loop; ok "then quiet for a day" "$(runs)" 3
age 90000 attempts; echo fixed > "$T/verdict"; age 90000 host/restarts; loop; ok "next day" "$(runs)" 4
ok "fixed clears the restart limit" "$(wc -l < "$S/host/restarts")" 0
has "wishes are counted" "$("$T/bin/fixus" needs)" "4x app-settings"
age 4000 attempts; echo needs_human > "$T/verdict"; age 90000 attempts; loop > /dev/null
p=$(< "$S/metrics.prom")
has "metrics: runs" "$p" 'fixus_runs_total{result="needs_human"} 2'
has "metrics: waiting, with the step" "$p" 'fixus_check_waiting{check="Apps / App",step="a \"quoted\" test"'
has "metrics: the loop ran" "$p" "fixus_loop_last_run_timestamp_seconds 1"
has "metrics: host" "$p" 'fixus_host_up{host="home"} 1'
has "metrics: wishes" "$p" 'fixus_access_wanted{slug="app-settings",what="read the app settings",why="shows the wrong host"} 5'
has "metrics: refused action" "$p" 'fixus_actions_total{host="home",action="restart",outcome="refused"} 2'
has "history" "$("$T/bin/fixus" history 1)" "needs_human  Apps / App"
echo fixed > "$T/verdict"; : > "$T/silent"; age 90000 attempts; loop >/dev/null; has "no result is reported" "$(< "$T/notified")" "fixus: failed"
has "Claude can't reset its limits" "$(FIXUS_INSIDE_RUN=1 "$T/bin/fixus" home run-fixed 2>&1)" "refused"
has "Claude can't pause" "$(FIXUS_INSIDE_RUN=1 "$T/bin/fixus" pause 2>&1)" "refused"
has "Claude can't start the loop" "$(FIXUS_INSIDE_RUN=1 "$T/bin/fixus" run --dry-run 2>&1)" "refused"
has "and is marked as inside one" "$(< "$T/claude-env")" "FIXUS_INSIDE_RUN=$T/run/fixus/runs/"
has "unknown host" "$("$T/bin/fixus" mars restart app 2>&1)" "unknown host"
has "doctor lists every problem" "$(sed -i 's/^NOTIFIER=.*/NOTIFIER=nope/' "$C/fixus.conf"; "$T/bin/fixus" doctor 2>&1)" "host home answers"

has "an SSH key from the secrets" "$(runtime=$T/keys SECRETS=$T/key.env SSH_KEY='' ALLOW_PLAIN_SECRETS=yes; echo "FIXUS_SSH_KEY_MY_VPS_B64=$(base64 <<< 'the key')" > "$T/key.env"
    eval "$(sed -n '/^key_name()/,/^}/p' "$T/lib/common.sh")"; source "$T/lib/secrets.sh"; ssh_key_for my-vps && cat "$key"; ls "$T/keys")" "the key
ssh-my-vps.key"
echo "== pause, limits, known fixes"
sed -i 's/^NOTIFIER=.*/NOTIFIER=$FAKE\/bin\/notifier/' "$C/fixus.conf"; rm -f "$T/silent"; rm -rf "$S"; : > "$CALLS"
echo not_fixed > "$T/verdict"; printf 'Apps / App: down\nApps / Slow: late\n' > "$T/failing"; loop > /dev/null
"$T/bin/fixus" pause 2h > /dev/null; loop > /dev/null; ok "paused: no Claude" "$(runs)" 0
has "metrics: paused" "$(< "$S/metrics.prom")" "fixus_paused 1"
echo $(($(date +%s) - 5)) > "$S/paused"; echo 'KNOWN_FIXES=(["Apps / App"]="home start app" ["Apps / Slow"]="home reload busy")' >> "$C/fixus.conf"
loop > /dev/null; ok "pause ends; the refused known fix goes to Claude" "$(runs)" 1
has "with what was tried" "$(< "$T/prompt")" "Apps / Slow: late (already tried, didn't help: fixus home reload busy)"
hasnt "the other one waits a round" "$(sed -n 1,4p "$T/prompt")" "Apps / App"
echo 'Apps / Slow: late' > "$T/failing"; loop > /dev/null
has "known fix worked" "$(< "$T/notified")" "Known fix, without Claude: fixus home start app"
has "and is in the history" "$("$T/bin/fixus" history 1)" "fixed  Apps / App"
printf 'Apps / App: down\n' > "$T/failing"; loop > /dev/null; loop > /dev/null; n=$(runs); loop > /dev/null
ok "known fix didn't help: Claude" "$(runs)" $((n + 1))
has "told so" "$(< "$T/prompt")" "already tried, didn't help: fixus home start app"
echo 'MAX_RUNS_PER_HOUR=2' >> "$C/fixus.conf"; age 4000 attempts; n=$(runs); loop > /dev/null
ok "run limit" "$(runs)" "$n"; has "says so" "$(< "$T/notified")" "2 runs in the last hour"
sed -i '/^KNOWN_FIXES/d; /^MAX_RUNS/d' "$C/fixus.conf"

echo "== runs at the same time, standby"
rm -rf "$S" "$T/run/fixus"; : > "$CALLS"; echo not_fixed > "$T/verdict"; R=$T/run/fixus/runs
printf 'Apps / One: down\n' > "$T/failing"; loop > /dev/null
mkdir -p "$R/busy"; echo 'Apps / One' > "$R/busy/checks"; exec 5> "$R/busy/lock"; flock 5
loop > /dev/null; ok "a check that is being worked on isn't given out again" "$(runs)" 0
printf 'Apps / One: down\nApps / Two: down\n' > "$T/failing"; loop > /dev/null; loop > /dev/null
ok "another one doesn't wait for it" "$(runs)" 1
has "and Claude knows about the other run" "$(grep -A1 'Other fixus runs' "$T/prompt")" "- Apps / One"
has "metrics: busy" "$(< "$S/metrics.prom")" "fixus_loop_running 1"
mkdir -p "$R/busy2"; exec 6> "$R/busy2/lock"; flock 6; rm "$S/attempts"
has "not more than MAX_PARALLEL" "$(loop)" "2 runs busy"; exec 6>&-
exec 5>&-; loop > /dev/null; has "a worker that died is cleaned up" "$(ls "$R")" ""; ok "and its check goes to Claude" "$(tail -n 1 <<< "$(cut -f2 "$S/attempts")")" "Apps / Two"
has "its check" "$(< "$S/attempts")" "Apps / One"
mkdir "$R/never"; echo 'Apps / One' > "$R/never/checks"; touch -d '10 minutes ago' "$R/never"; loop > /dev/null
ok "a worker that never started too" "$(ls "$R")" ""
has "a finished run can't act" "$(FIXUS_INSIDE_RUN=$R/gone "$T/bin/fixus" home restart app 2>&1)" "this run has ended"
echo 'STANDBY_FOR=main' >> "$C/fixus.conf"; rm "$S/attempts"; n=$(runs)
"$T/bin/fixus" home beat main; has "standby waits" "$(loop)" "main is on duty"; ok "without Claude" "$(runs)" "$n"
touch -d '1 hour ago' "$S/host/controllers/main"; loop > /dev/null; ok "and takes over" "$(runs)" $((n + 1))
sed -i '/^STANDBY_FOR/d' "$C/fixus.conf"; echo 'BEAT_TO=(home) CONTROLLER=main' >> "$C/fixus.conf"; loop > /dev/null
has "the main one tells it is alive" "$(act controllers)" "main 0"; sed -i '/^BEAT_TO/d' "$C/fixus.conf"
touch "$T/upgrading"; has "no changes during an upgrade" "$(act @abababab restart app)" "fixus-upgrade-wiki is running"; rm "$T/upgrading"

echo "== upgrade"
if unshare -r true 2>/dev/null; then   # looks like root, but isn't
    mkdir -p "$T"/{etc/upgrades.d,log}
    sed -i -e "s#^export PATH=#export PATH=$T/bin:#" -e "s#/var/log/fixus#$T/log#" "$T/host/upgrade"
    sed -i "s#/etc/fixus#$T/etc#g" "$T/host/lib.sh"
    git init -q --bare -b main "$T/remote.git"; git clone -q "$T/remote.git" "$T/repo" 2>/dev/null
    g() { git -C "$T/repo" "$@"; }
    g config user.name t; g config user.email t@example.com; g checkout -q -B main
    echo 'Image=example/app:1.0.0' > "$T/repo/app.container"; g add .; g commit -q -m one; g push -q -u origin main
    cat > "$T/etc/host.conf" <<X
REPO=$T/repo QUADLETS=$T/repo BACKUP_DIR=$T/backup DEPLOY='echo deploy >> "\$CALLS"'
X
    cat > "$T/etc/upgrades.d/app.sh" <<X
IMAGE=example/app UNITS=(app) DB=(app-db u d) READY_TIMEOUT=1
ready() { ! grep -q ':2.0.0' "$T/repo/app.container"; }
X
    up() { env -u HOME GIT_CONFIG_GLOBAL=/dev/null unshare -r "$T/host/upgrade" "$@" > /dev/null 2>&1; cat "$T/log/app.status"; }
    image() { cat "$T/repo/app.container"; }
    has "bad version" "$(up app 'latest')" "doesn't look like a version"
    has "older version" "$(up app 0.9.0)" "not newer"
    ok "upgrade" "$(up app 1.1.0)" "ok 1.0.0 -> 1.1.0"
    ok "new version is in git" "$(git -C "$T/remote.git" show main:app.container)" "Image=example/app:1.1.0"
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
(export HOME=$T/new XDG_CONFIG_HOME=$T/new/.config; mkdir -p "$HOME"; "$repo/install.sh") > "$T/install.log" 2>&1
setup() { (unset SOPS_AGE_KEY_FILE; export HOME=$T/new XDG_CONFIG_HOME=$T/new/.config XDG_STATE_HOME=$T/new/state; "$T/new/.local/bin/fixus" "$@" 2>&1); }
has "before setup" "$(setup doctor)" "no config"
has "setup refuses a bad address" "$(printf 'gatus\nnot an address\n' | setup init)" "isn't an address"
if command -v sops age-keygen > /dev/null; then
    has "guided setup" "$(printf 'gatus\nhttp://127.0.0.1:1/\npushover\nmy app\nuser=1\n\n' | setup init)" "watch mode"
    hasnt "its secrets are encrypted" "$(cat "$T/new/.config/fixus/secrets.env")" "my app"
    ok "and complete" "$(SOPS_AGE_KEY_FILE=$T/new/.config/sops/age/keys.txt sops -d "$T/new/.config/fixus/secrets.env" 2>/dev/null)" "$(sed 's/^ *//' <<< "PUSHOVER_APP_TOKEN=my app
PUSHOVER_USER_KEY=user=1")"
else echo "skipped: no sops and age"; printf 'gatus\nhttp://127.0.0.1:1\nstdout\n\n' | setup init > /dev/null; fi
has "installed fixus works" "$(setup hosts)" "home"
has "setup won't overwrite" "$(setup init < /dev/null)" "exists already"
has "new hosts only watch" "$(cat "$T/new/.config/fixus/host.conf")" "MODE=watch"
has "host name can't be a command" "$(setup host add history me@x)" "pick another name"
has "bad destination" "$(setup host add vps '-oProxyCommand=x')" "usage"
has "Claude can't add hosts" "$(FIXUS_INSIDE_RUN=1 setup host add vps me@x)" "refused"
mkdir -p "$T/old/.local/bin"; echo mine > "$T/old/.local/bin/fixus"
has "another fixus is not replaced" "$(HOME=$T/old XDG_CONFIG_HOME=$T/old/.config "$repo/install.sh" 2>&1)" "not replacing"
ok "and is still there" "$(cat "$T/old/.local/bin/fixus")" mine
echo "$pass passed, $failed failed"; (( failed == 0 ))
