#: cert-expiry <name> | when a TLS certificate expires
# Your own action: copy this to actions.d/ next to host.conf. The "#:" line is its help text, and
# cert-expiry becomes action_cert_expiry. Arguments are already limited to letters, digits and _ . @ -
declare -gA CERTS=([example]=example.com)
action_cert_expiry() {
    local site=${CERTS[${1:-}]:-}
    [[ -n $site ]] || refuse "unknown name '${1:-}' (only: ${!CERTS[*]})"
    openssl s_client -connect "$site:443" -servername "$site" </dev/null 2>/dev/null | openssl x509 -noout -enddate
}
