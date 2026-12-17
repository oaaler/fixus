#!/bin/bash
# The same things with real Docker, systemd, SSH and sudo. It changes the machine it runs on (installs to
# /usr/local, adds an SSH key), so only for a throwaway machine such as a CI runner: CI=true tests/real.sh
# Needs the program in build/fixus.
set -uo pipefail
[[ ${CI:-} == true ]] || { echo "only for a throwaway machine (CI=true)" >&2; exit 2; }
repo=$(dirname "$(dirname "$(readlink -f "$0")")")
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/run/user/$(id -u)} PATH=$HOME/.local/bin:$PATH
failed=0
has() { if [[ $2 == *"$3"* ]]; then echo "ok    $1"; else failed=1; printf 'FAIL  %s\n  want: ...%s...\n  got:  %s\n' "$1" "$3" "$2"; fi; }
until_has() { local out; for _ in $(seq 40); do out=$("${@:3}" 2>&1); [[ $out == *"$2"* ]] && break; sleep 3; done; has "$1" "$out" "$2"; }

W=$HOME/stack; mkdir -p "$W"; cd "$W" || exit 1
cat > compose.yml <<'X'
name: demo
services:
  web:
    image: nginx:1.27.0-alpine
    ports: ["127.0.0.1:8099:80"]
  db:
    image: "postgres:16-alpine"
    environment: {POSTGRES_PASSWORD: example}
X
git init -q --bare "$HOME/stack.git"; git init -q; git config user.name t; git config user.email t@example.com
git add -A; git commit -qm one; git remote add origin "$HOME/stack.git"; git push -q -u origin HEAD
docker compose up -d --quiet-pull

echo "== setup"
install -D -m 755 "$repo/build/fixus" ~/.local/bin/fixus
printf 'gatus\nhttp://127.0.0.1:1\nstdout\n\n' | fixus init
has "Docker was found" "$(cat ~/.config/fixus/host.toml)" 'engine = "docker"'
has "units" "$(fixus home units)" "web "
has "databases are marked" "$(fixus home units)" "demo-db-1, logs only"
mkdir -p ~/.ssh; chmod 700 ~/.ssh; ssh-keygen -q -t ed25519 -N '' -f ~/.ssh/id_ed25519; printf '%s' "$(< ~/.ssh/id_ed25519.pub)" >> ~/.ssh/authorized_keys; chmod 600 ~/.ssh/authorized_keys
sudo systemctl start ssh; ssh-keyscan 127.0.0.1 2>/dev/null >> ~/.ssh/known_hosts
has "host add" "$(fixus host add vps "$(id -un)@127.0.0.1" < /dev/null 2>&1)" "vps works"
has "your own SSH line is intact" "$(ssh -o BatchMode=yes 127.0.0.1 echo still here)" "still here"
has "the new key runs nothing else" "$(ssh -F /dev/null -i "$XDG_RUNTIME_DIR/fixus/ssh-vps.key" -o IdentitiesOnly=yes 127.0.0.1 id 2>&1)" "refused: unknown action"
has "the key is encrypted on disk" "$(grep FIXUS_SSH_KEY_VPS_B64 ~/.config/fixus/secrets.env)" "ENC["
rm -f "$XDG_RUNTIME_DIR"/fixus/*.key; has "and is read back" "$(fixus vps help)" "mode: watch"
conf() { printf '%s\n' 'engine = "docker"' "service_user = \"$(id -un)\"" "$@" | sudo tee /etc/fixus/host.toml > /dev/null; }
has "host add again updates" "$(fixus host add vps "$(id -un)@127.0.0.1" < /dev/null 2>&1)" "up to date"
has "with one key" "$(grep -c fixus-host ~/.ssh/authorized_keys)" 1

echo "== a broken service"
asrun() { mkdir -p "$W.run"; echo "Demo / Web" > "$W.run/checks"; FIXUS_INSIDE_RUN=$W.run fixus "$@" 2>&1; }
docker stop demo-web-1 > /dev/null
has "status says why" "$(asrun vps status web)" "exited"
has "watch mode" "$(asrun vps start web)" "watch mode"
conf 'mode = "ask"'; has "ask mode" "$(asrun vps start web)" "approve 1"
has "not over SSH" "$(fixus vps approve 1 2>&1)" "logged in on this machine"
has "approve there" "$(/usr/local/sbin/fixus-host approve 1 2>&1)" "start of web requested"
until_has "web is back" 200 curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8099
conf 'mode = "act"'; before=$(docker inspect -f '{{.State.StartedAt}}' demo-web-1)
has "restart" "$(asrun vps restart web)" "requested"
has "it really restarted" "$([[ $before == "$(docker inspect -f '{{.State.StartedAt}}' demo-web-1)" ]] || echo yes)" yes
has "once" "$(asrun vps restart web)" "already restarted"
has "database" "$(asrun vps restart db)" "never"
has "logs" "$(asrun vps logs db 50)" "database system is ready"
has "audit" "$(fixus vps audit)" "restart web  (done)"

echo "== a systemd service"
printf '[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/bin/true\n' | sudo tee /etc/systemd/system/fixus-demo.service > /dev/null; sudo systemctl daemon-reload
conf 'system_units = ["fixus-demo"]'; asrun vps start fixus-demo > /dev/null; until_has "started" active fixus vps status fixus-demo

echo "== the timer"
mkdir -p ~/fake; echo 'Demo / One: down' > ~/fake/failing
printf '#!/bin/bash\n[[ -s ~/fake/failing ]] || exit 0\ncat ~/fake/failing; exit 1\n' > ~/fake/monitor
printf '#!/bin/bash\necho "$1 $2" >> ~/fake/notified\n' > ~/fake/notifier
# One is slow, as with an upgrade; Two is not
printf '#!/bin/bash\n[[ $2 != *"- Demo / One: down"*"Everything"* ]] || sleep 45\nfixus home status web > /dev/null && echo "{\\"type\\": \\"result\\", \\"result\\": \\"RESULT: fixed - done\\"}"\n' > ~/fake/claude
chmod +x ~/fake/*; sudo ln -sf ~/fake/claude /usr/local/bin/claude; rm -f ~/.local/bin/claude
sed -i -e 's#^monitor = .*#monitor = "~/fake/monitor"#' -e 's#^notifier = .*#notifier = "~/fake/notifier"#' ~/.config/fixus/fixus.toml
systemctl --user daemon-reload
go() { systemctl --user start fixus.service; has "a round ends at once" "$(systemctl --user show -p Result,SubState fixus.service | paste -sd' ')" "success"; }
start=$(date +%s); go; go
has "its worker has a unit" "$(systemctl --user list-units 'fixus-run-*' --no-legend)" "running"
printf 'Demo / One: down\nDemo / Two: down\n' > ~/fake/failing; go; go
until_has "the second failure is done first" "Demo / Two" cat ~/fake/notified
(( $(date +%s) - start < 45 )); has "while the first is busy" "$(grep -c 'Demo / One' ~/fake/notified)" 0
until_has "and the first ends too" "Demo / One" cat ~/fake/notified
has "both in the history" "$(fixus history | grep -c fixed)" 2

echo "== upgrades"
conf 'actions = ["system", "upgrade"]' '[upgrade]' "repo = \"$W\""
recipe() {
    sudo tee /etc/fixus/upgrades.d/web.toml > /dev/null <<X
image = "nginx"
tag_suffix = "-alpine"
compose = "$W/compose.yml"
units = ["web"]
ready_url = "http://127.0.0.1:8099/$1"
ready_timeout = "30s"
database = { container = "db", user = "postgres", name = "postgres" }
X
}
recipe ""; has "upgrade starts" "$(asrun vps upgrade web 1.27.1)" "started"
until_has "upgrade" "status: ok 1.27.0 -> 1.27.1" fixus vps job web
has "it runs" "$(docker inspect -f '{{.Config.Image}}' demo-web-1)" "nginx:1.27.1-alpine"
has "it is pushed" "$(git -C "$HOME/stack.git" log -1 --format=%s)" "web: 1.27.1 (fixus)"
recipe nothing-here; asrun vps upgrade web 1.27.2 > /dev/null
until_has "never healthy" "isn't healthy after the rollback either" fixus vps job web
has "rolled back" "$(docker inspect -f '{{.Config.Image}}' demo-web-1)" "nginx:1.27.1-alpine"
has "the database is still there" "$(docker exec demo-db-1 psql -U postgres -Atc 'select 1')" 1
has "the config belongs to root" "$(sudo chown "$(id -un)" /etc/fixus/host.toml; fixus vps units 2>&1)" "must be owned by root"
exit "$failed"
