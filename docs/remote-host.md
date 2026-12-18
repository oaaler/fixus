# More machines

```sh
fixus host add vps me@vps.example.com      # or user@host:port, or a name from your SSH config
```

It logs in with your own SSH access, installs the same program there as `fixctl` (owned by root; sudo asks
for your password), makes a key that can run only that, adds it to `authorized_keys`, saves the private key in
your encrypted secrets file, and tries it. The host starts in watch mode. Nothing else is needed there.

Then edit `/etc/fixus/host.toml` on that host. System services, reboots and upgrades need passwordless sudo for
that account. Without it, leave `system_units` empty and the `system` and `upgrade` actions off.

**Docker:** the account must be in the `docker` group, or set `service_user = "root"` with passwordless sudo.

### An account with little power

The account needs sudo only for what you allow, so it doesn't have to be yours. Make one, here `svc-fixus`, without a
password, and let it read the system log (group `systemd-journal`). In `/etc/sudoers.d/fixus`, check it with
`visudo -cf` first:

```
svc-fixus ALL=(apps) NOPASSWD: ALL
svc-fixus ALL=(root) NOPASSWD: /usr/bin/systemctl restart --no-block nginx.service
svc-fixus ALL=(root) NOPASSWD: /usr/bin/systemctl start --no-block nginx.service
svc-fixus ALL=(root) NOPASSWD: /usr/bin/systemd-run --unit=fixus-reboot --collect --quiet --on-active=60 systemctl reboot
svc-fixus ALL=(root) NOPASSWD: /usr/bin/timeout 90 du -x -B1 --max-depth=2 /
svc-fixus ALL=(root) NOPASSWD: /usr/bin/systemctl reset-failed fixus-upgrade-app
svc-fixus ALL=(root) NOPASSWD: /usr/bin/systemd-run --unit=fixus-upgrade-app --collect --quiet /usr/local/lib/fixctl/fixctl __upgrade app *
```

The first line is for `service_user = "apps"`, the owner of your containers. Then the two lines per system unit, the
reboot, `disk-usage`, and two lines per upgrade recipe. Leave out what you don't use.

**To remove a host:** delete its line in `fixus.toml`, and the `fixus-vps` line in `authorized_keys` there.

## A standby

A second controller can take over when the first one is silent. Set up fixus there too, with the same monitor
and hosts, and let both reach at least one common host. In `fixus.toml` on the main controller, which then tells
that host every round that it is alive:

```toml
[standby]
name = "home"
beat_to = ["vps"]
```

On the standby, which works when nothing was heard for that long:

```toml
[standby]
for = "home"
after = "20m"
```

The standby's `heartbeat` runs while it waits too, so you notice when it stops working. Give it a check of its own.

A good pair is a machine that is sometimes off, with the standby on a server that is always on. The standby can
only fix the hosts it reaches itself. Leave out the failures that just mean the other one is off with
`skip_checks`, which matches on "name: error".

If both are active for a moment, that's fine: each host allows one change at a time and one restart per problem.
`fixus <host> controllers` shows who was heard from, and when.

## By hand

What `host add` does, if you'd rather do it yourself.

**On the remote host**, with the program from the [releases](https://github.com/oaaler/fixus/releases):

```sh
sudo ./fixus-linux-amd64 install-host
sudoedit /etc/fixus/host.toml          # what may be restarted there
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
from="100.81.200.31",restrict,command="/usr/local/sbin/fixctl" ssh-ed25519 AAAA... fixus
```

`from=` is the address the controller connects from, so a copy of the key is no use anywhere else. `fixus host add`
adds it with `--from 100.81.200.31`. Check in `journalctl -u ssh` on the host which address your controller shows up
as before you set it: behind a container's NAT it is the machine's address, not the container's.

**On the controller**, add the host to `fixus.toml`. Connect once with your normal key first, so its host key
is in `known_hosts`.

```toml
[hosts]
home = "local"
vps = "me@vps.example.com:22"
```

`fixus vps help` should now list the actions.
