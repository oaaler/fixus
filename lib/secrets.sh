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
