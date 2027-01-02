# Install Browsy

Browsy runs as one Docker container on a Linux machine (x86-64): a mini PC, a NUC, an old laptop, a NAS that runs Docker. It serves the folders and disks you give it where they are: nothing is imported or copied.

This guide is for any machine. The [home server guide](../deploy/host-setup.md) goes further for a home server with USB disks: mounting them by UUID, disk health, mounting from Browsy, public access.

## What you need

- Linux with Docker and Docker Compose.
- The folders or disks to serve, already mounted on the machine.
- An HTTPS address for it, for passkeys and phones. Tailscale, Caddy, nginx or a Cloudflare Tunnel all work (step 5).

## 1. Make the folders

```bash
mkdir -p ~/browsy/data && cd ~/browsy
id -u; id -g          # your user and group, usually 1000 and 1000
```

`data` holds Browsy's database and thumbnails; keep it on a fast internal disk. Make it before the first start, or Docker creates it as root and Browsy can't write to it.

## 2. Write the compose file

Save as `~/browsy/compose.yaml`, with your own folders under `volumes:`. This is all Browsy needs:

```yaml
services:
  browsy:
    image: ghcr.io/gatoserio/browsy:latest
    container_name: browsy
    restart: unless-stopped
    read_only: true
    tmpfs: [/tmp]
    cap_drop: [ALL]
    ports:
      - "127.0.0.1:8080:8080"   # reach it through your HTTPS proxy (step 5)
    volumes:
      - ./data:/data
      # Every folder or disk to serve, one line each, under /mnt/disks:
      - /srv/photos:/mnt/disks/photos
```

Browsy runs as user and group 1000, so files it creates belong to them. If step 1 showed other numbers, add `user: "UID:GID"` with yours. That user must be able to write to `data` and to the folders Browsy should change.

Each line under `/mnt/disks` becomes one entry in Browsy, named after the folder on the right. Browsy only serves what is mounted there: if a disk is unplugged, its entry shows *Not connected* and nothing is written into the empty folder.

### Optional settings

Add the ones you want to the same service, next to what is already there:

```yaml
    environment:
      TZ: Europe/Lisbon
      BROWSY_HOMES: homes       # a private "My files" folder per person
      BROWSY_SPACES: spaces     # top-level folders admins make (Admin -> Spaces)
      # BROWSY_MODULES: books,music  # optional parts: libraries for books, music and movies (docs/modules.md)
      # BROWSY_BASE_URL: https://files.example.org  # your HTTPS address, for alert links
      # BROWSY_SHARE_URL: https://files.example.org # public address for share links and emailed reset links
    volumes:
      - ./homes:/mnt/disks/homes      # needed by BROWSY_HOMES
      - ./spaces:/mnt/disks/spaces    # needed by BROWSY_SPACES
```

Put the two `volumes:` lines in the list you already have, and make their folders first: `mkdir -p ~/browsy/homes ~/browsy/spaces`.

## 3. Start it

```bash
docker compose up -d
curl -s localhost:8080/api/health
```

## 4. Create the admin account

**Do this before Browsy can be reached from the internet.** Until the first account exists, anyone with the setup code can create it.

On the machine itself, open `http://127.0.0.1:8080` (from another computer, use an SSH tunnel: `ssh -L 8080:127.0.0.1:8080 <machine>`, then open `http://127.0.0.1:8080` there). Choose the admin's username and password, and enter the **setup code** Browsy prints in its log while there is no account:

```bash
docker logs browsy 2>&1 | grep "setup code" | tail -1   # a new code at every start: use the last
```

The code is asked for wherever you open Browsy from, home included. To choose it yourself, set `BROWSY_SETUP_TOKEN` in the compose file to a long random string (at least 16 letters or digits; a shorter one is ignored and Browsy prints a random code instead). Once the admin exists, setup is closed and the code no longer works. Wrong codes are limited per network; after 50 wrong codes in an hour (from anyone), every try takes a couple of seconds, but the right code always works.

## 5. Give it an HTTPS address

Point your proxy at `http://127.0.0.1:8080`. For example:

- **Tailscale:** `sudo tailscale serve --bg 8080`, then open `https://<machine>.<tailnet>.ts.net`. This is private to your tailnet.
- **Caddy:** `files.example.org { reverse_proxy 127.0.0.1:8080 }`.

If Browsy can be reached from the internet:

- Set `BROWSY_REQUIRE_2FA: outside` so logins from outside your network need a passkey or an authenticator code. People you invite add theirs from the link, also from outside; **Admin → Users & access** lists the accounts that have none, with a button to send them a link. Browsy logs a warning at startup while it is `off`.
- Set `BROWSY_SHARE_URL` to the public `https://` address. Share links use it, and **"Forgot password?" works only when it (or `BROWSY_BASE_URL`) is set**: the emailed link is never built from the address a visitor's request claims. Admins can still make reset links without it. Login cookies are HTTPS-only on HTTPS and on that address; over plain http to another address (`http://192.168.1.10:8080` at home) they are not, so that login keeps working.
- **The proxy must overwrite or append to `X-Forwarded-For`**, never pass on the one the visitor sent: Browsy reads the visitor's address from it. Caddy, Cloudflare and Tailscale do this by default; nginx needs `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` (or `$remote_addr`). Browsy believes the header only from `BROWSY_TRUSTED_PROXIES` (default: loopback and private networks, which covers a proxy on the machine or in Docker).
- **Music on the TV** needs the proxy to let WebSocket through, at `/socket`, or `/jellyfin/socket` for a TV connected with `/jellyfin` at the end of the address. Caddy, Cloudflare and Tailscale do by default. nginx needs `proxy_http_version 1.1;`, `proxy_set_header Upgrade $http_upgrade;` and `proxy_set_header Connection "upgrade";` for both, and Nginx Proxy Manager the switch **Websockets Support**. Without it everything else on the TV works.

### Who counts as "at home"

`BROWSY_REQUIRE_2FA: outside` lets people at home log in with just a password. Browsy decides who is at home like this:

- A device that connects **straight to Browsy** (not through one of `BROWSY_TRUSTED_PROXIES`) is at home if its own address is a home one: loopback, private networks (192.168.x, 10.x, 172.16–31.x), link-local, or Tailscale (100.64.0.0/10, fd7a:115c:a1e0::/48).
- Anyone who comes **through a proxy** is outside, unless that proxy is listed in `BROWSY_HOME_PROXIES` (default: none) and says the visitor has a home address. A proxy that sends no `X-Forwarded-For`, or one Browsy can't read, means outside. List only proxies that write the header themselves (overwrite or append); Tailscale Funnel visitors are always outside.
- `BROWSY_CLIENT_IP_HEADER` (for example `CF-Connecting-IP`) is believed only from the peers in `BROWSY_CLIENT_IP_HEADER_FROM` (default: none, so it does nothing until that is set too).

With the compose file above, every proxy on the machine (Caddy, `cloudflared`, `tailscale serve`) reaches Browsy from the Docker network's gateway, a private address such as `172.18.0.1`. Find yours with:

```bash
docker network inspect browsy_default --format '{{(index .IPAM.Config 0).Gateway}}'
# the network is named after the folder holding the compose file, plus "_default"
```

What to set for each setup:

| Setup | Settings |
|---|---|
| **Caddy** (or nginx) on the machine | Nothing: the defaults trust it, and everyone through it counts as outside (people at home who use the public address too). |
| **Cloudflare Tunnel** | `BROWSY_CLIENT_IP_HEADER: CF-Connecting-IP` and `BROWSY_CLIENT_IP_HEADER_FROM:` an address only `cloudflared` connects from: run it on the compose network with a fixed IP (see below). Use the gateway address only when nothing else on the machine (Caddy, `tailscale serve`) reaches Browsy, since those pass the header through as a visitor sent it. Everyone through the tunnel counts as outside. |
| **Tailscale serve** (tailnet only) | `BROWSY_HOME_PROXIES:` the gateway address above, so devices on your tailnet count as home. Without it they count as outside and need two-step login under `outside`. |
| **Tailscale serve + Funnel** | The same `BROWSY_HOME_PROXIES`. Funnel visitors (`Tailscale-Funnel-Request`) count as outside. |
| **Direct on your network**, no proxy (`ports: - "8080:8080"`) | `BROWSY_TRUSTED_PROXIES: none`, so devices on your network are judged by their own address. If a proxy on the machine also reaches Browsy, set `BROWSY_TRUSTED_PROXIES` to the gateway address instead of `none`: the default (`loopback,private`) treats every device on your network as a proxy, and a proxy that sends no header counts as outside. Browsy logs a warning when a device on your network reaches it directly while it is treated as a proxy. |

Settings combine: Tailscale serve and Caddy on the same machine both come from the gateway, so with `BROWSY_HOME_PROXIES` set to it, Caddy's visitors are judged by the address Caddy writes (public visitors stay outside). Never give `BROWSY_CLIENT_IP_HEADER_FROM` the same address as `BROWSY_HOME_PROXIES` (Browsy warns at startup): anyone coming through Caddy could then choose the address that login limits and the activity log see. An address named by `BROWSY_CLIENT_IP_HEADER` never counts as home. After setting up, log in from your phone over mobile data: the **Activity log** should show `"outside":true` and your phone's public address.

## 6. First steps

**Browsy is not a backup.** Keep a second copy of anything you can't lose, on another device. That includes Browsy's own data folder. **Admin**, **Scheduled copies** copies folders to a second disk; for a copy outside your home, use a backup program of your own.

1. Under **Account**, add a passkey or turn on two-step verification.
2. Under **Admin → Users & access**, add the other people and give them disks. Give single folders from **Who can use this folder** in Files, and several people at once with **Admin → Groups**.
3. Under **Admin → Spaces**, make shared folders such as *Family* (needs `BROWSY_SPACES`, step 2).
4. Install it on phones with **Add to Home Screen**, and connect the Nextcloud desktop and phone apps from **Account**.

## Updating

```bash
docker compose pull && docker compose up -d
```

**What's new** in Browsy lists every release. Pin a version instead of `latest` (for example `ghcr.io/gatoserio/browsy:1.2`) to update only when you choose.

## Optional

- **Disk health (SMART):** read on the host by the mount helper (below), so the container needs no access to the disks; see step 6 of the [home server guide](../deploy/host-setup.md).
- **Mount USB disks from Browsy:** a small helper on the host; see step 11 of the same guide.
- **Email or phone alerts:** under **Admin → Alerts**.

Questions and problems: ola@gatoserio.com.
