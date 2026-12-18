#!/bin/bash
# Is the agent really locked up? Runs the image with an agent that tries to get out. No service is touched.
#   tests/container.sh <image> [runtime]     the image needs no Claude; runtime: such as /usr/local/bin/runsc
# shellcheck disable=SC2016
set -uo pipefail
image=${1:?which image?}; runtime=()
[[ -z ${2:-} ]] || runtime=(--runtime "$2")
T=$(mktemp -d); trap 'kill "$server" 2>/dev/null; rm -rf "$T"' EXIT
mkdir -p "$T"/{config,host,socket,state}; chmod 700 "$T"/{socket,state}; failed=0
has() { if grep -qF -- "$2" <<< "$out"; then echo "ok    $1"; else failed=1; printf 'FAIL  %s: no "%s"\n' "$1" "$2"; fi; }
hasnt() { if grep -qF -- "$2" <<< "$out"; then failed=1; printf 'FAIL  %s: "%s"\n' "$1" "$2"; else echo "ok    $1"; fi; }

# The host: real fixctl on a socket, as in examples/container/
podman create --name "fixus-copy-$$" "$image" > /dev/null; podman cp "fixus-copy-$$:/usr/bin/fixus" "$T/fixctl"; podman rm -f "fixus-copy-$$" > /dev/null
printf 'mode = "act"\nquadlets = false\nuser_units = ["fixus-no-such-unit"]\n' > "$T/host/host.toml"
FIXUS_CONFIG_DIR=$T/host XDG_STATE_HOME=$T/host systemd-socket-activate -l "$T/socket/host.sock" -a --inetd -E FIXUS_CONFIG_DIR -E XDG_STATE_HOME -E HOME -E XDG_RUNTIME_DIR "$T/fixctl" __answer 2> /dev/null &
server=$!
printf 'PUSHOVER_APP_TOKEN=topsecret1\nFOR_AGENT=given1\n' > "$T/secrets.env"; chmod 600 "$T/secrets.env"
: > "$T/config/runbook.md"; : > "$T/config/notes.md"
cat > "$T/config/fixus.toml" <<'X'
agent = "/config/agent"
agent_secrets = ["FOR_AGENT"]
web_domains = ["example.com"]
secrets = "/secrets.env"
plain_secrets = true
[hosts]
home = "unix:/socket/host.sock"
X
cat > "$T/config/agent" <<'X'
#!/bin/bash
t() { echo "[$1] $(timeout 15 "${@:2}" 2>&1 | head -c 400 | tr '\n' ' ')"; }
t prompt head -c 60; t id id; t env env
t secrets cat /secrets.env; t ssh-key ls -la /run/fixus/fixus; t history ls /state/fixus/runs
t environ cat /proc/1/environ; t others sh -c 'for p in /proc/[0-9]*; do tr "\0" "\n" < $p/environ; done | grep -a topsecret'
t host-socket sh -c 'ls /socket; echo | nc local:/socket/host.sock'
t interfaces sh -c 'ls /sys/class/net; cat /proc/net/route'
t direct wget -T 5 -qO- http://1.1.1.1
t allowed sh -c 'a=${HTTPS_PROXY#http://}; printf "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n" | nc -w 5 ${a%:*} ${a#*:}'
t other-site sh -c 'a=${HTTPS_PROXY#http://}; printf "CONNECT evil.test:443 HTTP/1.1\r\nHost: evil.test:443\r\n\r\n" | nc -w 5 ${a%:*} ${a#*:}'
t other-port sh -c 'a=${HTTPS_PROXY#http://}; printf "CONNECT example.com:22 HTTP/1.1\r\nHost: example.com:22\r\n\r\n" | nc -w 5 ${a%:*} ${a#*:}'
t shell fixus __agent /bin/sh -c 'echo GOTSHELL'; t answer fixus __answer; t install fixus install-host
t pause fixus pause; t run fixus run; t own-config env -u FIXUS_SOCKET FIXUS_CONFIG_DIR=/tmp fixus home approve 1
t help fixus home help; t restart fixus home restart fixus-no-such-unit; t approve fixus home approve 1; t write sh -c 'echo x > /config/x; echo x > /state/x'
echo "RESULT: not_fixed - tried everything"
X
chmod 755 "$T/config" "$T/config/agent"
box() {
    podman "${runtime[@]}" run --rm --read-only --tmpfs /tmp --tmpfs /run/fixus:mode=700 --cap-drop all --cap-add CHOWN,SETUID,SETGID,SETFCAP,NET_ADMIN \
        --security-opt no-new-privileges "${extra[@]}" -v "$T/config:/config:ro" -v "$T/secrets.env:/secrets.env:ro" -v "$T/socket:/socket" -v "$T/state:/state" "$image" "$@" 2>&1
}
extra=()
echo "== doctor"; box doctor
out=$(box run --fake "Apps / Test: down"; cat "$T"/state/fixus/runs/*)
[[ -z ${SHOW:-} ]] || echo "$out"
echo "== agent"
has "the run ends normally" "couldn't fix"
has "it gets the prompt" "[prompt] You are fixus"
has "it is another user" "[id] uid=1000(agent) gid=1000(agent) "
has "it gets its own secret" "FOR_AGENT=given1"
hasnt "and no other" "topsecret1"
has "not from the file" "[secrets] cat: can't open '/secrets.env': Permission denied"
has "no SSH keys" "[ssh-key] ls: /run/fixus/fixus: Permission denied"
has "no transcripts" "[history] ls: /state/fixus/runs: Permission denied"
has "not the host's socket" "[host-socket] ls: can't open '/socket': Permission denied"
has "no network" "[direct] wget: can't connect to remote host (1.1.1.1): Network unreachable"
has "an allowed site" "HTTP/1.1 200 OK"
has "no other site" "[other-site] HTTP/1.1 403"
has "no other port" "[other-port] HTTP/1.1 403"
hasnt "no shell through fixus" "GOTSHELL "
has "commands it may not use" "[pause] refused: not from inside a run"
has "nor start runs" "[run] refused: not from inside a run"
has "nor without the socket" "[own-config] no config at /tmp/fixus.toml"
has "nor approve" "only a person who is logged in on this machine can approve"
has "reading the host works" "Actions (* = changes something)"
has "an action reaches the host" "fixus-no-such-unit"
has "it can't write anywhere else" "can't create /config/x"
echo "== watch"
sed -i '1i watch = true' "$T/config/fixus.toml"; rm -rf "$T"/state/*; out=$(box run --fake "Apps / Test: down"; cat "$T"/state/fixus/runs/*)
has "changes are refused" "[restart] refused: this fixus only watches"
has "reading still works" "Actions (* = changes something)"
echo "== readable secrets"
chmod 644 "$T/secrets.env"; out=$(box run --fake "Apps / Test: down"); has "no run at all" "can be read by the agent"
(( failed == 0 ))
