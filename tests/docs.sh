#!/bin/bash
# Do the docs still match the code? Broken links inside docs/ are found by "zensical build --strict".
set -uo pipefail
cd "$(dirname "$(dirname "$(readlink -f "$0")")")" || exit 1
docs=(README.md docs/*.md) bad=0
fail() { echo "FAIL $*"; bad=1; }
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT

# Code blocks are valid bash. <placeholders> are filled in first.
for f in "${docs[@]}"; do
    rm -f "${T:?}"/*; awk -v t="$T/block" '/^```(sh|bash)$/ { n++; on = 1; next } /^```/ { on = 0 } on { print > (t n) }' "$f"
    for b in "$T"/block*; do
        [[ -e $b ]] || continue
        sed -i -E 's/<[a-z][a-z@:. -]*>/x/g' "$b"
        bash -n "$b" 2> "$T/err" || fail "$f: code block ${b##*block}: $(head -n 1 "$T/err")"
    done
done

# Files that the README links to, and files of this repo that the docs link to, exist.
while IFS=: read -r f link; do
    path=${link#https://github.com/oaaler/fixus/blob/main/}
    [[ $path == http* || $path == \#* ]] || [[ -e ${path%%#*} ]] || fail "$f links to $path"
done < <(grep -oE '\]\([^) ]+\)' README.md | sed -E 's/^\]\((.*)\)$/README.md:\1/'
         grep -oE '\]\(https://github.com/oaaler/fixus/blob/main/[^) ]+\)' docs/*.md | sed -E 's/:\]\((.*)\)$/:\1/')

# Settings like `this_one`, and secrets like THIS_ONE, exist. TOML blocks are checked by "go test".
while read -r name; do
    [[ $name != action_* ]] || continue   # functions you write yourself
    name=${name#fixus_}                   # metrics have their names without it in the code
    grep -rqw --include='*.toml' --include='*.sh' --include='*.go' --include='*.py' -e "$name" examples assets internal || [[ $name == FIXUS_SSH_KEY_* ]] || fail "unknown name $name"
done < <(grep -ohE '`[^`]+`' "${docs[@]}" | grep -oE '\b[A-Z]+(_[A-Z0-9]+)+\b|\b[a-z]+(_[a-z]+)+\b' | sort -u)

# Commands and actions exist. Example hosts are home and vps.
commands=" $(sed -nE 's/^var commands = .*\{(.*)\}/\1/p' internal/controller/cli.go | tr -d '",') "
actions=" help $(sed -nE 's/.*(reads|changes)\("([a-z0-9-]+).*/\2/p' internal/host/actions.go | tr '\n' ' ') $(sed -nE 's/^#\+?: *([a-z0-9-]+).*/\1/p' examples/actions.d/*.sh | tr '\n' ' ') "
while read -r _ word action; do
    case $word in
        home|vps|'<host>') [[ -z $action || $action == '<action>' || $actions == *" $action "* ]] || fail "unknown action: fixus $word $action" ;;
        *) [[ $commands == *" $word "* ]] || fail "unknown command: fixus $word" ;;
    esac
done < <(awk '/^```/ { on = !on; next } on' "${docs[@]}" | grep -oE '^fixus .*' | awk '{ print $1, $2, $3 }'
         grep -ohE '`fixus [^`]+`' "${docs[@]}" | tr -d '`' | awk '{ print $1, $2, $3 }')

# Every metric is documented, and every documented one exists.
comm -3 <(grep -oE '\badd\("[a-z_]+"' internal/controller/history.go | sed 's/add("\(.*\)"/fixus_\1/' | sort -u) <(grep -oE 'fixus_[a-z_]+' docs/metrics.md | sort -u) > "$T/metrics"
[[ ! -s $T/metrics ]] || fail "in the code but not in docs/metrics.md, or the other way round: $(tr -s '\t\n' '  ' < "$T/metrics")"

# Every page is in the menu.
for f in docs/*.md; do grep -q "\"${f##*/}\"" zensical.toml || fail "$f is not in the menu (zensical.toml)"; done
(( bad )) || echo "docs match the code"
exit "$bad"
