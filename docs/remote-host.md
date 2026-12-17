# Add a remote host

The remote host gets one program, `fixer-actions`, and an SSH key that can run only that.

**On the remote host:**

```sh
git clone https://github.com/oaaler/fixctl && cd fixctl
sudo ./install.sh host
sudoedit /etc/fixctl/host.conf          # what may be restarted there
```

**On the controller**, make a key and put it in the [secrets file](secrets.md) as `FIXCTL_SSH_KEY_B64`:

```sh
cd "$XDG_RUNTIME_DIR" && ssh-keygen -t ed25519 -N '' -C fixctl -f fixctl-key
base64 -w0 < fixctl-key                 # goes into secrets.env
cat fixctl-key.pub                      # goes into authorized_keys, below
rm fixctl-key
```

**On the remote host**, add one line to `~/.ssh/authorized_keys` of the account it logs in to:

```
restrict,command="/usr/local/sbin/fixer-actions" ssh-ed25519 AAAA... fixctl
```

**On the controller**, add the host to `fixctl.conf`. Connect once with your normal key first, so its host key
is in `known_hosts`.

```bash
HOSTS=([home]=local [vps]=me@vps.example.com:22)
```

`fixctl vps help` should now list the actions.

System services, reboots and upgrades need passwordless sudo for that account. Without it, leave
`SYSTEM_UNITS` empty and the `system` and `upgrade` actions off.
