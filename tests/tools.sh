#!/bin/bash
# For CI: age and sops.
set -euo pipefail
apt-get update -q; apt-get install -y -q age
cd "$(mktemp -d)"; v=3.10.2 base=https://github.com/getsops/sops/releases/download
curl -fsSL --remote-name-all "$base/v$v/sops-v$v.linux.amd64" "$base/v$v/sops-v$v.checksums.txt"
grep " sops-v$v.linux.amd64\$" "sops-v$v.checksums.txt" | sha256sum -c --quiet -
install -m 755 "sops-v$v.linux.amd64" /usr/local/bin/sops
