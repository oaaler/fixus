# Prints what an old bash config sets: type, name, (key,) value, each ending with a zero byte.
set -u
root=/nonexistent config_dir=$(dirname "$1") conf_dir=$(dirname "$1") FIXUS_CONFIG_DIR=$(dirname "$1")
declare -A HOSTS=() KNOWN_FIXES=() ALIASES=() HEALTH=() RELOAD=() IN_USE=() ARR=()
__before=" $(compgen -v | tr '\n' ' ') "
# shellcheck disable=SC1090
source "$1" > /dev/null
for __v in $(compgen -v); do
    case $__v in __*|_|BASH*|FUNCNAME|PIPESTATUS|LINENO|RANDOM|SECONDS|EPOCH*|SRANDOM) continue ;; esac
    if [[ $__before == *" $__v "* && $__v != @(HOSTS|KNOWN_FIXES|ALIASES|HEALTH|RELOAD|IN_USE|ARR) ]]; then continue; fi
    declare -n __r=$__v
    case $(declare -p "$__v") in
        "declare -A"*) for __k in "${!__r[@]}"; do printf 'map\0%s\0%s\0%s\0' "$__v" "$__k" "${__r[$__k]}"; done ;;
        "declare -a"*) for __k in "${__r[@]}"; do printf 'list\0%s\0\0%s\0' "$__v" "$__k"; done ;;
        *) printf 'text\0%s\0\0%s\0' "$__v" "$__r" ;;
    esac
    unset -n __r
done
for __v in $(compgen -A function); do printf 'function\0%s\0\0\0' "$__v"; done
