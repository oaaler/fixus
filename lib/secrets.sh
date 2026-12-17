# Secrets come from an env file encrypted with sops (age), decrypted in memory. Nothing is written to
# disk and values are never run as shell code. YAML or JSON with flat keys works too.
# shellcheck shell=bash
is_encrypted() { grep -qE '^sops_|^sops:|"sops":|ENC\[AES256_GCM' "$1"; }
read_secrets() {  # <file> -> KEY=value lines
    if is_encrypted "$1"; then
        command -v sops >/dev/null || { echo "$1 is encrypted, but sops is not installed" >&2; return 1; }
        SOPS_AGE_KEY_FILE=${SOPS_AGE_KEY_FILE:-$HOME/.config/sops/age/keys.txt} sops -d --output-type dotenv "$1"
    elif [[ ${ALLOW_PLAIN_SECRETS:-no} == yes ]]; then cat "$1"
    else echo "refused: $1 is not encrypted (encrypt it with sops, or set ALLOW_PLAIN_SECRETS=yes)" >&2; return 1; fi
}
load_secrets() {  # <file>: export every KEY=value; variables already set win
    local text line key value
    [[ -e $1 ]] || return 0
    text=$(read_secrets "$1") || return 1
    while IFS= read -r line; do
        [[ $line =~ ^([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]] || continue
        key=${BASH_REMATCH[1]} value=${BASH_REMATCH[2]}
        [[ $key == sops_* || $key =~ ^(PATH|IFS|SHELLOPTS|BASH.*|LD_.*)$ ]] && continue
        [[ $value =~ ^\"(.*)\"$ || $value =~ ^\'(.*)\'$ ]] && value=${BASH_REMATCH[1]}
        [[ -n ${!key:-} ]] || export "$key=$value"
    done <<< "$text"
}
age_key() { echo "${SOPS_AGE_KEY_FILE:-$HOME/.config/sops/age/keys.txt}"; }
save_secret() {  # <file> <KEY>, value on stdin: adds or replaces it; plain text only ever is in memory
    local value tmp; value=$(cat)
    [[ -d ${XDG_RUNTIME_DIR:-} ]] || { echo "XDG_RUNTIME_DIR is needed" >&2; return 1; }
    if [[ ! -e $1 ]]; then
        if [[ ${ALLOW_PLAIN_SECRETS:-no} == yes ]]; then (umask 077; : > "$1")
        else
            command -v sops >/dev/null && command -v age-keygen >/dev/null || { echo "install sops and age first" >&2; return 1; }
            [[ -r $(age_key) ]] || (umask 077; mkdir -p "$(dirname "$(age_key)")"; age-keygen -o "$(age_key)" 2>/dev/null) || return 1
            printf '%s=%s\n' "$2" "$value" | (cd / && sops -e --age "$(age-keygen -y "$(age_key)" | paste -sd,)" --input-type dotenv --output-type dotenv /dev/stdin) > "$1.new" &&
                mv "$1.new" "$1" || { rm -f "$1.new"; return 1; }
            return
        fi
    fi
    [[ $1 != *.yaml && $1 != *.yml && $1 != *.json ]] || { echo "add $2 to $1 yourself: only env files can be changed here" >&2; return 1; }
    if is_encrypted "$1"; then   # sops keeps the recipients of the file
        tmp=$(mktemp -d -p "$XDG_RUNTIME_DIR")
        printf '#!/bin/bash\n{ grep -v "^$ADD_KEY=" "$1"; printf "%%s=%%s\\n" "$ADD_KEY" "$ADD_VALUE"; } > "$1.add"; cat "$1.add" > "$1"; rm -f "$1.add"\n' > "$tmp/edit"; chmod 700 "$tmp/edit"
        ADD_KEY=$2 ADD_VALUE=$value TMPDIR=$tmp EDITOR=$tmp/edit SOPS_EDITOR=$tmp/edit SOPS_AGE_KEY_FILE=$(age_key) sops --input-type dotenv --output-type dotenv "$1"
        set -- "$?"; rm -rf "$tmp"; return "$1"
    fi
    tmp=$(grep -v "^$2=" "$1"); (umask 077; { [[ -z $tmp ]] || printf '%s\n' "$tmp"; printf '%s=%s\n' "$2" "$value"; } > "$1")
}
