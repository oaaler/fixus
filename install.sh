#!/bin/bash
# ./install.sh             the controller: fixctl and fixloop for your user, with example config
# sudo ./install.sh host   a remote host: only fixer-actions, root-owned, with config in /etc/fixctl
# Run it again to update. Your config is never overwritten.
set -euo pipefail
src=$(dirname "$(readlink -f "$0")")
copy() { [[ -e $2 ]] || { install -m "${3:-644}" "$1" "$2"; echo "created $2"; }; }
put() {  # <dest> <folders...>: replace the installed code
    local dest=$1; shift
    rm -rf "$dest.new"; mkdir -p "$dest.new"; (cd "$src" && cp -R "$@" "$dest.new/")
    chmod -R u=rwX,go=rX "$dest.new"; rm -rf "$dest"; mv "$dest.new" "$dest"; echo "installed $dest"
}
case ${1:-controller} in
    controller)
        (( EUID != 0 )) || { echo "run this as your own user" >&2; exit 2; }
        lib=$HOME/.local/lib/fixctl conf=${XDG_CONFIG_HOME:-$HOME/.config}/fixctl units=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user
        for f in fixctl fixloop; do
            f=$HOME/.local/bin/$f
            if [[ -e $f && $(readlink "$f") != "$lib"/* ]]; then echo "not replacing $f, which is not from this repo; move it away first" >&2; exit 1; fi
        done
        mkdir -p "$HOME/.local/lib" "$HOME/.local/bin" "$conf"/{actions.d,in-use.d} "$units"
        put "$lib" bin lib host monitors notifiers prompts
        ln -sf "$lib/bin/fixctl" "$lib/bin/fixloop" "$HOME/.local/bin/"
        for f in fixctl.conf host.conf runbook.md; do copy "$src/examples/$f" "$conf/$f"; done
        for f in fixloop.service fixloop.timer; do copy "$src/examples/systemd/$f" "$units/$f"; done
        systemctl --user daemon-reload 2>/dev/null || true
        cat <<EOF

Next:
  1. Edit $conf/fixctl.conf, host.conf and runbook.md
  2. Put your tokens in $conf/secrets.env, encrypted with sops (docs/secrets.md)
  3. fixctl doctor
  4. fixloop --dry-run --fake "Media / Jellyfin: status 502"
  5. systemctl --user enable --now fixloop.timer
EOF
        ;;
    host)
        (( EUID == 0 )) || { echo "run this with sudo" >&2; exit 2; }
        install -d -m 755 /etc/fixctl /etc/fixctl/{actions.d,in-use.d,upgrades.d} /usr/local/lib
        put /usr/local/lib/fixctl lib host
        ln -sf /usr/local/lib/fixctl/host/fixer-actions /usr/local/sbin/fixer-actions
        copy "$src/examples/host.conf" /etc/fixctl/host.conf
        echo "Next: edit /etc/fixctl/host.conf and add the SSH key (docs/remote-host.md)" ;;
    *) sed -n '2,4s/^# //p' "$0" >&2; exit 2 ;;
esac
