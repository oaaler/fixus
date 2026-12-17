# More machines

```sh
fixus host add vps me@vps.example.com      # or user@host:port, or a name from your SSH config
```

It logs in with your own SSH access, installs `fixus-host` there (owned by root; sudo asks for your password),
makes a key that can run only that program, adds it to `authorized_keys`, saves the private key in your
encrypted secrets file, and tries it. The host starts in watch mode.

Then edit `/etc/fixus/host.conf` on that host. System services, reboots and upgrades need passwordless sudo for
that account. Without it, leave `SYSTEM_UNITS` empty and the `system` and `upgrade` actions off.

**Docker:** the account must be in the `docker` group, or set `SERVICE_USER=root` with passwordless sudo.

**To remove a host:** delete its line in `fixus.conf`, and the `fixus-vps` line in `authorized_keys` there.

## A standby

A second controller can take over when the first one is silent. Set up fixus there too, with the same monitor
and hosts, and let both reach at least one common host:

```bash
BEAT_TO=(vps) CONTROLLER=home       # fixus.conf on the main controller: tells vps every round that it is alive
STANDBY_FOR=home                    # fixus.conf on the standby: works when nothing was heard for 20 minutes
```

If both are active for a moment, that's fine: each host allows one change at a time and one restart per problem.
`fixus <host> controllers` shows who was heard from, and when.

## By hand

What `host add` does, if you'd rather do it yourself.
**On the remote host:**

```sh
git clone https://github.com/oaaler/fixus && cd fixus
sudo ./install.sh host
sudoedit /etc/fixus/host.conf          # what may be restarted there
```

**On the controller**, make a key and put it in the [secrets file](secrets.md) as `FIXUS_SSH_KEY_VPS_B64`:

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
