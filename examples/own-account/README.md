# The container with an account of its own

1. `sudo useradd -m -s /usr/sbin/nologin fixus`, give it subuid/subgid ranges, and `sudo loginctl enable-linger fixus`.
2. Run the container's quadlet as that account (`/home/fixus/.config/containers/systemd/`), with `Volume=/run/fixctl:/host`.
3. Install the two units here in `/etc/systemd/system/`, `sudo systemctl enable --now fixctl.socket`.
4. In `host.toml`: `[socket]` with `user = "fixus"` and `unit = "fixus.service"`. The unit is the one of the container's
   own account, so use the name that `systemd-cgls` shows for it.
5. Move the container's secrets (`secrets.env`, the SSH keys) to that account. Your own account then can't read them.

Only `fixus` can open the socket, and only as the container. Other programs, even yours, can't.
