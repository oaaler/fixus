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
NO_RESTART_LIMIT=(backup)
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
age 90000 attempts; echo fixed > "$T/verdict"; age 90000 restarts; loop; ok "next day" "$(runs)" 4
ok "fixed clears the restart limit" "$(wc -l < "$S/restarts")" 0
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
has "Claude can't start the loop" "$(FIXUS_INSIDE_RUN=1 "$T/bin/fixus" run --dry-run 2>&1)" "refused"
has "and is marked as inside one" "$(< "$T/claude-env")" "FIXUS_INSIDE_RUN=1"
has "unknown host" "$("$T/bin/fixus" mars restart app 2>&1)" "unknown host"
has "doctor lists every problem" "$(sed -i 's/^NOTIFIER=.*/NOTIFIER=nope/' "$C/fixus.conf"; "$T/bin/fixus" doctor 2>&1)" "host home answers"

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
has "installed fixus works" "$(HOME=$T/new XDG_CONFIG_HOME=$T/new/.config "$T/new/.local/bin/fixus" hosts 2>&1)" "home"
mkdir -p "$T/old/.local/bin"; echo mine > "$T/old/.local/bin/fixus"
has "another fixus is not replaced" "$(HOME=$T/old XDG_CONFIG_HOME=$T/old/.config "$repo/install.sh" 2>&1)" "not replacing"
ok "and is still there" "$(cat "$T/old/.local/bin/fixus")" mine
echo "$pass passed, $failed failed"; (( failed == 0 ))
