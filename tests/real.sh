#!/bin/bash
# The same things with real Docker, systemd, SSH and sudo. It changes the machine it runs on (installs to
# /usr/local, adds an SSH key), so only for a throwaway machine such as a CI runner: CI=true tests/real.sh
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
"$repo/install.sh" > /dev/null
printf 'gatus\nhttp://127.0.0.1:1\nstdout\n\n' | fixus init
has "Docker was found" "$(cat ~/.config/fixus/host.conf)" "ENGINE=docker"
has "units" "$(fixus home units)" "web "
mkdir -p ~/.ssh; chmod 700 ~/.ssh; ssh-keygen -q -t ed25519 -N '' -f ~/.ssh/id_ed25519; printf '%s' "$(< ~/.ssh/id_ed25519.pub)" >> ~/.ssh/authorized_keys; chmod 600 ~/.ssh/authorized_keys
sudo systemctl start ssh; ssh-keyscan 127.0.0.1 2>/dev/null >> ~/.ssh/known_hosts
has "host add" "$(fixus host add vps "$(id -un)@127.0.0.1" < /dev/null 2>&1)" "vps works"
has "your own SSH line is intact" "$(ssh -o BatchMode=yes 127.0.0.1 echo still here)" "still here"
has "the new key runs nothing else" "$(ssh -F /dev/null -i "$XDG_RUNTIME_DIR/fixus/ssh-vps.key" -o IdentitiesOnly=yes 127.0.0.1 id 2>&1)" "refused: unknown action"
has "the key is encrypted on disk" "$(grep FIXUS_SSH_KEY_VPS_B64 ~/.config/fixus/secrets.env)" "ENC["
rm -f "$XDG_RUNTIME_DIR"/fixus/*.key; has "and is read back" "$(fixus vps help)" "mode: watch"
conf() { echo "$1" | sudo tee -a /etc/fixus/host.conf > /dev/null; }

echo "== a broken service"
asrun() { mkdir -p ~/.local/state/fixus; echo "Demo / Web" > ~/.local/state/fixus/current-checks; FIXUS_INSIDE_RUN=1 fixus "$@" 2>&1; }
docker stop demo-web-1 > /dev/null
has "status says why" "$(asrun vps status web)" "exited"
has "watch mode" "$(asrun vps start web)" "watch mode"
conf MODE=ask; has "ask mode" "$(asrun vps start web)" "approve 1"
has "approve" "$(fixus vps approve 1)" "start of web requested"
until_has "web is back" 200 curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8099
conf MODE=act; before=$(docker inspect -f '{{.State.StartedAt}}' demo-web-1)
has "restart" "$(asrun vps restart web)" "requested"
has "it really restarted" "$([[ $before == "$(docker inspect -f '{{.State.StartedAt}}' demo-web-1)" ]] || echo yes)" yes
has "once" "$(asrun vps restart web)" "already restarted"
has "database" "$(asrun vps restart db)" "never"
has "logs" "$(asrun vps logs db 50)" "database system is ready"
has "audit" "$(fixus vps audit)" "restart web  (done)"

echo "== a systemd service"
printf '[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/bin/true\n' | sudo tee /etc/systemd/system/fixus-demo.service > /dev/null; sudo systemctl daemon-reload
conf 'SYSTEM_UNITS=(fixus-demo)'; asrun vps start fixus-demo > /dev/null; until_has "started" active fixus vps status fixus-demo

echo "== upgrades"
conf 'ACTIONS=(system upgrade)'; conf "REPO=$W"
recipe() { printf 'IMAGE=nginx\nTAG_SUFFIX=-alpine\nCOMPOSE=%s/compose.yml\nUNITS=(web)\nREADY_URL=http://127.0.0.1:8099/%s\nREADY_TIMEOUT=30\nDB=(db postgres postgres)\n' "$W" "$1" | sudo tee /etc/fixus/upgrades.d/web.sh > /dev/null; }
recipe ""; has "upgrade starts" "$(asrun vps upgrade web 1.27.1)" "started"
until_has "upgrade" "status: ok 1.27.0 -> 1.27.1" fixus vps job web
has "it runs" "$(docker inspect -f '{{.Config.Image}}' demo-web-1)" "nginx:1.27.1-alpine"
has "it is pushed" "$(git -C "$HOME/stack.git" log -1 --format=%s)" "web: 1.27.1 (fixus)"
recipe nothing-here; asrun vps upgrade web 1.27.2 > /dev/null
until_has "never healthy" "isn't healthy after the rollback either" fixus vps job web
has "rolled back" "$(docker inspect -f '{{.Config.Image}}' demo-web-1)" "nginx:1.27.1-alpine"
has "the database is still there" "$(docker exec demo-db-1 psql -U postgres -Atc 'select 1')" 1
exit "$failed"
