#!/bin/bash
# Installs or updates the fixus program in ~/.local/bin. Then run "fixus init".
#   ./install.sh [version]
set -euo pipefail
case $(uname -m) in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; *) echo "only x86_64 and aarch64 are supported" >&2; exit 1 ;; esac
repo=https://github.com/oaaler/fixus/releases bin=$HOME/.local/bin
from=$repo/latest/download; [[ -z ${1:-} ]] || from=$repo/download/v${1#v}
if [[ -e $bin/fixus ]] && ! "$bin/fixus" help 2>/dev/null | grep "let Claude fix failing checks" > /dev/null; then
    echo "not replacing $bin/fixus, which is another program; move it away first" >&2; exit 1
fi
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT; cd "$tmp"
curl -fsSL --remote-name-all "$from/fixus-linux-$arch" "$from/SHA256SUMS"
grep " fixus-linux-$arch\$" SHA256SUMS | sha256sum -c --quiet -
mkdir -p "$bin"; rm -f "$bin/fixus"; install -m 755 "fixus-linux-$arch" "$bin/fixus"
echo "installed fixus $("$bin/fixus" version) in $bin"
[[ :$PATH: == *":$bin:"* ]] || echo "add $bin to your PATH"
[[ -e ${XDG_CONFIG_HOME:-$HOME/.config}/fixus/fixus.toml ]] || echo "next: fixus init"
