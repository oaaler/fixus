# Secrets

`fixus init` and `fixus host add` fill this file for you. By hand, or to change it later:

`~/.config/fixus/secrets.env` is encrypted with [sops](https://github.com/getsops/sops) and
[age](https://github.com/FiloSottile/age). It is decrypted in memory for each run. An unencrypted file is
refused, unless you set `plain_secrets = true` in `fixus.toml`.

```sh
mkdir -p ~/.config/sops/age
[ -e ~/.config/sops/age/keys.txt ] || age-keygen -o ~/.config/sops/age/keys.txt
cp examples/secrets.env ~/.config/fixus/secrets.env && cd ~/.config/fixus
sops encrypt -i --age "$(age-keygen -y ~/.config/sops/age/keys.txt)" secrets.env
sops edit secrets.env
```

Fill in the values only after encrypting, as above, so they are never on disk in plain text. The key is read
from `~/.config/sops/age/keys.txt`; set `SOPS_AGE_KEY_FILE` for another place, and `secrets` in `fixus.toml`
for another secrets file. YAML and JSON files with flat keys work too.

| Name | For |
|---|---|
| `CLAUDE_CODE_OAUTH_TOKEN` | Claude Code, from `claude setup-token`. Or use `ANTHROPIC_API_KEY`. Leave both empty to use your normal login. |
| `PUSHOVER_APP_TOKEN`, `PUSHOVER_USER_KEY` | the Pushover notifier |
| `NTFY_URL`, `NTFY_TOKEN` | the ntfy notifier |
| `KUMA_API_KEY` | the Uptime Kuma monitor |
| `FIXUS_SSH_KEY_<HOST>_B64` | the SSH key of a remote host: `base64 -w0 < key`. `FIXUS_SSH_KEY_B64` is one for all. |

Variables that are already set win, so systemd credentials or another secret manager work too. Claude Code
only gets its own login token, and [another agent](extending.md#agents) only what `agent_secrets` names.

Actions can read an encrypted file on their host with `load_secrets <file>`; see [Extending](extending.md).
