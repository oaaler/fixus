# Add a remote host

The remote host gets one program, `fixus-host`, and an SSH key that can run only that.

**On the remote host:**

```sh
git clone https://github.com/oaaler/fixus && cd fixus
sudo ./install.sh host
sudoedit /etc/fixus/host.conf          # what may be restarted there
```

**On the controller**, make a key and put it in the [secrets file](secrets.md) as `FIXUS_SSH_KEY_B64`:

```sh
cd "$XDG_RUNTIME_DIR" && ssh-keygen -t ed25519 -N '' -C fixus -f fixus-key
base64 -w0 < fixus-key                 # goes into secrets.env
cat fixus-key.pub                      # goes into authorized_keys, below
rm fixus-key
```

**On the remote host**, add one line to `~/.ssh/authorized_keys` of the account it logs in to:

```
restrict,command="/usr/local/sbin/fixus-host" ssh-ed25519 AAAA... fixus
```

**On the controller**, add the host to `fixus.conf`. Connect once with your normal key first, so its host key
is in `known_hosts`.

```bash
HOSTS=([home]=local [vps]=me@vps.example.com:22)
```

`fixus vps help` should now list the actions.

System services, reboots and upgrades need passwordless sudo for that account. Without it, leave
`SYSTEM_UNITS` empty and the `system` and `upgrade` actions off.
