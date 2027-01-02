# Home server guide

This goes further than [Install Browsy](../docs/install.md), for a home server with USB disks: mounting them, disk health, public access, people and backups. Read it in order, or open the step you need.

## 1. Check the machine and disks

```bash
cat /etc/os-release; uname -m
lsblk -o NAME,SIZE,FSTYPE,LABEL,UUID,MOUNTPOINT,MODEL,TRAN
```

## 2. Mount every USB disk under /mnt/disks, by UUID

Each folder in `/mnt/disks` appears as one disk in Browsy. The folder name is the disk's name in the app.

```bash
sudo mkdir -p /mnt/disks/media /mnt/disks/backup
sudoedit /etc/fstab
```

Example lines. `nofail` means a missing disk won't stop the server from booting.

```
UUID=xxxx-xxxx  /mnt/disks/media   ext4   defaults,nofail,x-systemd.device-timeout=5  0 2
UUID=yyyy-yyyy  /mnt/disks/backup  ntfs3  defaults,nofail,x-systemd.device-timeout=5,uid=1000,gid=1000  0 0
```

For NTFS, exFAT and FAT disks, `uid=` and `gid=` are the user Browsy runs as (step 4).

```bash
sudo systemctl daemon-reload && sudo mount -a && ls /mnt/disks
```

This is the recommended way: the disks come back by themselves after every reboot, with nothing to run or click. Choose `ro` instead of `defaults` for a disk that must never be written (a failing disk, a backup you only read); Mac (HFS+) disks should always be `ro`. Adding `nosuid,nodev,noexec` keeps anything on a disk from running as a program on the host.

A disk plugged in **after** boot isn't mounted by itself: run `sudo mount /mnt/disks/<name>` (or `sudo mount -a`), and `sudo umount /mnt/disks/<name>` before unplugging one. Browsy sees both within seconds. To mount, unmount and switch disks between read-only and writable from Browsy instead, see the optional helper in step 11.

**Other folders (not USB disks).** A folder on the server's own disk, a network share or a Docker volume can be a "disk" too: mount it into the container at `/mnt/disks/<name>` in `docker-compose.yml`:

```yaml
    volumes:
      - /home/you/Photos:/mnt/disks/photos     # a folder on the server
      - music:/mnt/disks/music                 # a Docker volume
```

Browsy accepts a folder under `/mnt/disks` only if something is mounted there (a disk, a share or a bind mount like these), so an unplugged disk never makes it write onto the system disk. Browsy tells them apart by itself and shows each kind with its own icon and label: **USB disk**, **Drive** (another disk of its own, such as a SATA or NVMe drive), **Folder** (a bind mount or Docker volume) and **Network share** (NFS or SMB). Folders and shares are listed separately, under *Folders & shares*. Disk health (SMART) doesn't apply to them: a folder shows how much space is free on the host's drive, and a network share shows its space and whether it is connected. Everything else works the same. **Don't** bind-mount a single USB disk's own mount point (`/mnt/disks/media:/mnt/disks/media`): while that disk is unplugged, the bind mount would point at the empty folder underneath. Mount USB disks under `/mnt/disks` on the host as above, and they reach the container through the shared `/mnt/disks` mount.

## 3. Raise the inotify limit (for live search updates)

```bash
echo 'fs.inotify.max_user_watches=1048576' | sudo tee /etc/sysctl.d/90-browsy.conf
sudo sysctl --system
```

## 4. Run Browsy

Browsy runs as an ordinary user, not root. Best is a user of its own, `browsy`, that nobody logs in as: then only Browsy can use the mount helper's socket (step 11), not every program your login user runs.

```bash
sudo useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin browsy
mkdir -p ~/browsy/data && cd ~/browsy
# put docker-compose.yml here (link below)
printf 'BROWSY_UID=%s\nBROWSY_GID=%s\n' "$(id -u browsy)" "$(id -g browsy)" > .env   # read by docker compose
sudo chown -R browsy:browsy data   # the container user must own its data folder
docker compose up -d
curl -s localhost:8080/api/health
```

The compose file is [`docker-compose.yml`](docker-compose.yml): every setting is in it, with a comment.

Files Browsy creates then belong to `browsy`. Give it the disks and folders it should write to: on Linux disks (ext4, xfs, btrfs…) `sudo chown -R browsy:browsy /mnt/disks/media`, or make them writable by the `browsy` group. To use those files from your login user too, add yourself to the group: `sudo usermod -aG browsy $USER` (log in again). NTFS, exFAT and FAT disks have no owners: the mount options give their files to Browsy's user (`uid=`/`gid=` in step 2, `owner` in step 11).

Simpler but less separated: run Browsy as your login user. Leave out `.env` (the compose file then uses 1000:1000) or put your own `id -u` and `id -g` in it, and `chown` the data folder to yourself. Files Browsy creates are then yours, but any program you run can also use the mount helper.

To build Browsy yourself instead of pulling the image, set `build:` in the compose file and run it from a git checkout.

## 5. Expose it on your tailnet with HTTPS

```bash
# Tailscale admin console → DNS: enable MagicDNS and HTTPS certificates
sudo tailscale serve --bg 8080
tailscale serve status
```

Open `https://<server>.<tailnet>.ts.net` on your phone or laptop (with Tailscale connected).

`tailscale serve` reaches Browsy from the Docker network's gateway (a private address such as `172.18.0.1`; find it with `docker network inspect browsy_default --format '{{(index .IPAM.Config 0).Gateway}}'`). So that devices on your tailnet count as **home** (for `BROWSY_REQUIRE_2FA: outside`), set `BROWSY_HOME_PROXIES` to that address in `docker-compose.yml`. Without it, everyone who comes through a proxy counts as outside. See "Who counts as at home" in [docs/install.md](../docs/install.md) for other setups.

The **first visit creates the admin account**, so open it yourself right after starting the container, and before you make Browsy public (step 10). Browsy asks for a **setup code** wherever you open it from: it is printed in its log while there is no account (`docker logs browsy 2>&1 | grep "setup code"`), or it is the one you set in `BROWSY_SETUP_TOKEN` (at least 16 letters or digits, or it is ignored). Then:
1. Turn on two-step verification or add a passkey under **Account**. Passkeys work only on the `https://…ts.net` address, and a passkey made for one address does not work on another.
2. Add the other people under **Admin**, and choose which disks each person can read or write.
3. Use **Install app** (desktop Chrome/Edge) or **Add to Home Screen** (phone).

## 6. Disk health (SMART)

Browsy reads each disk's SMART data with `smartctl`, every hour, without waking disks that are spun down.

**a. Check that SMART works through each USB enclosure, on the host:**

```bash
sudo smartctl -a /dev/sdX            # if this fails:
sudo smartctl -a -d sat /dev/sdX
```

Some cheap USB enclosures do not pass SMART through at all; Browsy then shows "No SMART" for that disk, and everything else still works.

**b. Recommended: let the mount helper read it.** With `browsy-mounter` installed (step 11) and `smartmontools` on the host (`sudo apt install smartmontools`), the helper runs `smartctl` on the host for every disk in its config, and the container needs no access to the disks at all. Nothing to add to `docker-compose.yml`. The helper checks the device it mounted, not just any device with the disk's UUID; it starts self-tests only on mounted disks, and reads an unmounted disk only if no other device has the same UUID.

**Without the helper,** pass the disks into the container read-only, by their stable names (`ls -l /dev/disk/by-id/ | grep -v part`), with the `group_add`, `cap_add` and `devices` lines that are commented out in `docker-compose.yml` (and remove `no-new-privileges` there). This gives the container raw access to those disks: SMART through USB needs `CAP_SYS_RAWIO`, which also lets a compromised Browsy send write commands to them, even read-only ones. A disk replugged while Browsy runs then needs `docker compose restart browsy` before SMART works again.

Open **Health & space** in Browsy, or press **Check now** on a disk's page (admins).

**c. Alerts.** Under **Admin → Alerts**, set up at least one channel and press **Send a test alert**:
- **ntfy** (easiest for phone push): install the ntfy app, subscribe to a long random topic on ntfy.sh, paste its URL.
- **Telegram**: create a bot with @BotFather, message it once, and use your chat ID.
- **Email**: any SMTP server; for Gmail use an app password.

You get one message when a disk starts failing, gets new bad sectors, runs hot, is almost full or disconnects, and one when it recovers. Set `BROWSY_BASE_URL` to your Tailscale URL so alerts link straight to the disk.

## 7. Share links

**Share link…** in a file's menu makes a read-only URL. The person opening it still has to reach Browsy, so by default links only work for devices on your tailnet; to share with anyone, publish Browsy on the internet (step 10) and set `BROWSY_SHARE_URL` to its public address, e.g. `https://files.example.org`. Links then use that address even when you make them over Tailscale, and your passkeys stay on your Tailscale address. Without it, a link uses the address you're on, and Browsy warns you when that address is a private one. Every link can have a password and an expiry date and can be turned off at any time under **Shares**.

## 8. Network drive (WebDAV)

On the **Account** page, under **Network drive**, create an app password for each device (shown once), then connect to `https://<server>.<tailnet>.ts.net/dav/` with your Browsy username and that app password. Use the HTTPS address from step 5: Windows and macOS won't send passwords to plain HTTP.

- **Windows:** File Explorer → This PC → Map network drive → folder `https://…/dav/`. Windows limits single files to about 50 MB by default. To raise it to 4 GB, run in an admin PowerShell, then restart the WebClient service:

  ```powershell
  Set-ItemProperty HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters FileSizeLimitInBytes 4294967295
  Restart-Service WebClient
  ```
- **Mac:** Finder → Go → Connect to Server (⌘K) → `https://…/dav/`.
- **iPhone / iPad:** Files → ⋯ → Connect to Server → `https://…/dav/`.
- **Linux:** Files → Other Locations → `davs://…/dav/`.

Everything opens over the network; there are no offline copies. The top level lists your disks, which can't be created, renamed or deleted from a client. Revoke an app password and that device is disconnected at once.


## 9. Sync app with offline files (Nextcloud desktop)

Browsy speaks enough of the Nextcloud protocol for the free **Nextcloud desktop** app (Windows, macOS, Linux; download from nextcloud.com/install). Your disks then show up in Explorer or Finder like OneDrive: files download when opened ("virtual files"), and folders can be kept offline.

1. Install the app and choose **Log in to your Nextcloud**.
2. Server address: `https://<server>.<tailnet>.ts.net` (or your public address, step 10).
3. A browser window opens on Browsy: log in if asked, check the device name and press **Connect**.
4. In the app, choose which disks or folders to sync, and turn on **virtual files** (Windows: "Use virtual files instead of downloading content immediately"; macOS: the File Provider option).

What works: the top level lists your disks (read-only disks stay read-only: the app restores local edits there), changes on either side sync, renames and moves stay moves, big files upload in chunks straight onto the right disk, a file changed on both sides becomes a "conflicted copy", and deleted files go to the Browsy trash. Changes made outside Browsy (Samba, rsync) reach the app once Browsy's index has seen them, usually within seconds.

**Share links from the app:** right-click a file or folder → **Share** (or the share icon on a phone) → create a link. It's a normal Browsy share link (read-only, optional password, expiry date and name) and shows under **Shares** in Browsy. Set `BROWSY_SHARE_URL` (step 7) so the copied link works for people outside home. You can also share something in your own files with a person or a group from there. People see only the folders they can open, and when an admin changes that, the app picks it up at its next check (about a minute).

Not available: notifications, end-to-end encryption and file locking. Each app shows up under **Account → app passwords** and can be disconnected there. Removing the account in the app revokes its password too.

The app shows the Nextcloud name and logo; that's expected.

**Phones (Nextcloud for Android and iOS).** Log in the same way, with the Browsy address and approval in the browser. Browsing, opening, offline files, uploads and camera-roll auto-upload use the same protocol as the desktop app. Thumbnails come from Browsy's thumbnail cache (photos, HEIC, RAW, videos, PDFs), and the **Media** tab lists every photo and video on the disks you can read, newest first. The top level is the same as in the web app: your own files (with home folders), the disks you can open, and the folders shared with you. Deleting a shared folder there only takes it off your top level, and renaming it renames it for you only. Favorites are the web app's. The phone apps are less tested than the desktop app: tell us what breaks.

## 10. Public access (without Tailscale)

By default Browsy is reachable only on your tailnet. To reach it from any browser, put a tunnel or reverse proxy with HTTPS in front of it. **Create the admin account first (step 5).** Easiest first:

- **Tailscale Funnel:** `sudo tailscale funnel --bg 8080`. You get a public `https://<server>.<tailnet>.ts.net` address, with no router changes. Keep `BROWSY_HOME_PROXIES` from step 5: Funnel visitors always count as outside, tailnet devices as home.
- **Cloudflare Tunnel** (`cloudflared`): no open ports, and **Cloudflare Access** can require a second login (email code, Google…) in front of Browsy. Exclude `/s/*` and `/api/s/*` (share links) from Access, plus `/remote.php/*`, `/ocs/*`, `/status.php`, `/index.php/login/*`, `/dav/*`, `/caldav/*`, `/carddav/*`, `/.well-known/caldav` and `/.well-known/carddav` if devices sync from outside, and `/cal/*` for calendar subscription links. Of the [modules](../docs/modules.md), `/rest/*` for music apps, `/kobosync/*` and `/m/books/*` for e-readers, and `/jellyfin/*` for a TV. Browsy asks for its own login or app password there. Any other proxy with a login of its own needs the same. Set `BROWSY_CLIENT_IP_HEADER: CF-Connecting-IP` and `BROWSY_CLIENT_IP_HEADER_FROM` to the address `cloudflared` connects from (the Docker gateway when it runs on the server, or a fixed IP on its Docker network): the header is ignored until both are set, and believed only from there.
- **Caddy** on the server with a port forward on the router: `reverse_proxy 127.0.0.1:8080`, with automatic Let's Encrypt certificates. Nothing to set: everyone through Caddy counts as outside.

Before you turn it on:

1. **Require two-step login from outside:** `BROWSY_REQUIRE_2FA: outside` in `docker-compose.yml`. A password-only login from a public address is then refused; a passkey or an authenticator code is needed. First see who has none: **Admin → Users & access** lists them, and makes an **activation link** for each, which works from anywhere. New people add theirs when they open their invite. `all` requires it everywhere. App passwords (WebDAV and the sync app) are not affected: they're long random passwords, made from a logged-in session.
2. **Check that Browsy sees real visitor addresses.** Browsy believes the `X-Forwarded-For` header only from the proxies listed in `BROWSY_TRUSTED_PROXIES` (default: loopback and private networks, which covers a proxy on the server or in Docker). The proxy must overwrite it or add the visitor's address to the end, never pass on the one the visitor sent (Caddy, Cloudflare and Tailscale do this; nginx needs `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`). Only a proxy listed in `BROWSY_HOME_PROXIES` (step 5) can make a visitor count as home; through any other proxy, and through any proxy that sends no address, everyone counts as outside. After logging in from your phone over mobile data, the **Activity log** should show `"outside":true` and your phone's public address. If it shows `127.0.0.1` or `172.x`, the proxy isn't passing the address: "outside" checks still hold, but per-address limits lump every visitor together. Fix the proxy.
3. Set `BROWSY_SHARE_URL` to the public address so share links work for anyone (step 7). It is also needed for **Forgot password?** on the login page: reset emails link only to the configured address, never to one taken from the request. Set `BROWSY_BASE_URL` to it as well only if passkeys and alert links should use the public address too: a passkey works only on the address it was made on.

What protects a public Browsy: passwords hashed with Argon2id; failed logins limited per address, per account and address, and per account. When an account is under attack from many addresses, only browsers that have logged in to it before may keep trying, so attackers can't lock you out. Also: HTTPS-only cookies that scripts can't read, protection against cross-site requests, a strict Content-Security-Policy and HSTS, and a read-only, unprivileged container. Every login (and refused login) is in the Activity log with its address.

**Quantum-safe connections.** Someone who records your traffic today could decrypt it years from now with a quantum computer ("harvest now, decrypt later"). What Browsy itself does to protect passwords, sessions, links and cookies isn't open to that: it uses hashes (Argon2id, SHA-256), random values and AES-256. The risk is in the HTTPS connection, which the tunnel or proxy in front of Browsy sets up, not Browsy. Current browsers, Cloudflare, and Caddy and Tailscale built with Go 1.24 or later all agree on a post-quantum key exchange (X25519MLKEM768) by themselves, so:

- Keep Caddy, `cloudflared` and Tailscale up to date. Updates are what bring this protection.
- Use the `https://` address on the tailnet too (step 5), not `http://<server>:8080`. WireGuard, which carries tailnet traffic, is not post-quantum, but HTTPS inside it is.
- Don't set your own list of TLS curves in a proxy without X25519MLKEM768 in it, or `GODEBUG=tlsmlkem=0`: either turns the post-quantum exchange off.
- Browsy's own encrypted connections to other servers (email, ntfy, Telegram) use it whenever the other server supports it.
- Passkeys use signatures that a quantum computer could forge one day, but only at the time of the attack, not from recorded traffic.

## 11. Mount and unmount disks from Browsy (optional)

Most setups don't need this: disks in `/etc/fstab` (step 2) are mounted at every boot by the system. Use the helper only if you often plug disks in and out, or want to switch them between read-only and writable from the app.

Instead of mounting disks in `/etc/fstab` (step 2) or by hand, a small helper on the server can do it when you ask in Browsy: mount a disk read-only or writable, switch between the two, and unmount it so it's safe to unplug. Admins see these buttons on each disk's page (**Health & space** → the disk), and confirm each action with their password. Every action is in the Activity log.

**How it stays safe.** Mounting needs root, and Browsy stays an unprivileged container. The helper, `browsy-mounter`, is a separate root service on the host (systemd, not Docker). Browsy talks to it over a local socket that only Browsy's group and root can open, and the helper answers only Browsy's user and root (it checks who is on the other end of the socket). It does only what `/etc/browsy-mounter.conf` allows: Browsy can name a disk from that file and ask for read-only, writable or unmount. Devices, folders and mount options all come from the file, so even a hacked Browsy can't mount anything else or anywhere else. Disks are always mounted without setuid programs, device files or executables. Mac (HFS+) disks are only ever read-only, because Linux can't write to them safely. A disk you list as `modes=ro` can't be made writable from Browsy at all.

**Install** (once; re-run to update the helper after pulling a new Browsy image):

```bash
docker run --rm --entrypoint cat ghcr.io/gatoserio/browsy:latest /usr/local/share/browsy/install-mounter.sh > install-mounter.sh
sudo bash install-mounter.sh ghcr.io/gatoserio/browsy:latest
```

The first run creates `/etc/browsy-mounter.conf` and lists the USB disks that are plugged in, each with a line ready to paste:

```
disk media   uuid=0123456789ABCDEF fs=ntfs modes=ro,rw
disk old     uuid=FEDCBA9876543210 fs=ntfs              # failing: read-only only
```

Edit the names (they become the disk names in Browsy), keep `modes=ro` for any disk that must never be written (`modes=rw` alone is refused: after a reboot or a replug disks come back read-only, so every disk needs `ro`), then run the same `sudo bash install-mounter.sh …` line again. Every disk needs its filesystem (`fs=`, as `lsblk -f` shows it): a disk or USB stick that copies the UUID but has another filesystem is not mounted. The script refuses to install from an image it couldn't pull, and prints the image's digest; to install exactly that one again, run it with `BROWSY_IMAGE=<digest>`. For disk health, also install `smartmontools` on the host (step 6). It checks the file and starts the service. Later changes: edit the file, then `sudo browsy-mounter check && sudo systemctl restart browsy-mounter`.

If the `browsy` user from step 4 exists, the new file's `allow-uid`, `socket-group` and `owner` lines are already set to it (`BROWSY_USER=<name>` picks another user); otherwise set them to the user Browsy runs as.

**Connect Browsy:** add `- /run/browsy-mounter:/run/browsy-mounter` to the volumes in `docker-compose.yml` (it's in the example), then `docker compose up -d`.

**Browsy's own user** (updating from 1.12 or earlier, where Browsy ran as your login user and the socket belonged to it). Old files keep working as they are; the helper and `browsy-mounter check` only warn `no socket-group line` and, if `allow-uid` is a login user, that every program it runs can use the helper. To move Browsy to its own user:

1. Create the `browsy` user and `.env` as in step 4, and `sudo chown -R browsy:browsy ~/browsy/data`. Give it the folders it writes to (homes, spaces, Linux disks), as there.
2. In `/etc/browsy-mounter.conf`, set `allow-uid`, `owner` and a new `socket-group` line to its ids (`id -u browsy`, `id -g browsy`), and change `uid=`/`gid=` in any fstab lines for NTFS/exFAT/FAT disks.
3. `sudo browsy-mounter check && sudo systemctl restart browsy-mounter`, unmount and mount NTFS/exFAT/FAT disks again (Browsy, or a reboot) so their files get the new owner, then `docker compose up -d`.

**Good to know:**
- A disk that is in `/etc/fstab` too is mounted by the system at boot; take its line out of fstab and let the helper manage it, or leave it out of the helper's file.
- The helper remembers how you left each disk. After a reboot, or when you plug a disk back in, it mounts it again **read-only** if it was mounted (writable or not), or leaves it unmounted. Make it writable again in Browsy: anyone can plug in a stick posing as one of your disks, so writing needs your click.
- The helper only works under folders that only root can change: `/mnt/disks`, `/run/browsy-mounter` and every folder above them must belong to root and not be writable by others. It refuses to start otherwise and says how to fix it.
- **Updating from 1.12 or earlier:** nothing has to change, but see "Browsy's own user" above.
- **Updating from 1.11 or earlier:** add `fs=` to every disk line before re-running the script (it checks first and changes nothing until the file is valid).
- **Unmount** is refused while files on the disk are open, and Browsy shows what holds them (a copy, a sync, a shell sitting in a folder on it). Browsy itself lets go of the disk first.
- Plugged in but not in the file: **Health & space** lists such disks for admins, with the line to add. Browsy never edits the file itself.
- NTFS disks that Windows didn't shut down cleanly (or with Fast Startup on) only mount read-only until Windows checks them (`chkdsk`).
- Uninstall: `sudo systemctl disable --now browsy-mounter && sudo rm /usr/local/bin/browsy-mounter /etc/systemd/system/browsy-mounter.service`.
- **Going back to fstab:** `sudo systemctl disable --now browsy-mounter`, unmount its disks (`sudo umount /mnt/disks/<name>`), add a line per disk to `/etc/fstab` as in step 2 (the UUIDs are in `/etc/browsy-mounter.conf`), `sudo systemctl daemon-reload && sudo mount -a`, and remove the `/run/browsy-mounter` volume from `docker-compose.yml`.

## 12. People, groups and home folders

**Access.** Under **Admin → Users & access**, give each person whole disks. For single folders, open the folder in **Files** and press **Who can use this folder** (the shield; also in a folder's menu). It lists everyone who can use the folder and why, and sets access there for groups and people:

- A setting covers the folder and everything inside it, until a folder inside has its own.
- A person's own setting wins over their groups'. Between groups, the most access wins.
- **None** closes a folder, even inside one they can use. For example: group *Family* has read & write on `media/Family`, and *kid* has none on `media/Family/Finance`.
- People see only the folders they can open and the way to them. Copy, move, zip, share and delete need access to everything inside what they pick.
- Admins can always use everything.

**Groups** (**Admin → Groups**) give the same access to several people at once: add members, give the group whole disks, and give it folders from **Who can use this folder**. Leaving or deleting a group takes its access away at once.

**Home folders.** Each person gets a private folder, shown as **My files**. Put the homes on the server's internal disk, as a folder disk. For example, with the folder `/home/you/browsy-homes` on the host:

```yaml
    environment:
      BROWSY_HOMES: homes
    volumes:
      - /home/you/browsy-homes:/mnt/disks/homes
```

Create the host folder first, owned by the user Browsy runs as (`mkdir /home/you/browsy-homes`). Each person's folder (`homes/<username>`) is made on their first login. Only they and the admins can open it. Don't give anyone access to the whole `homes` disk: they would see everyone's folder.

**Spaces.** Folders at the top level, beside the disks, for a family or a project. Admins make, rename and delete them under **Admin → Spaces**, and give access from **Who can use this folder**. They live in one folder that the compose file mounts, wherever you want them, for example on the server's internal disk:

```yaml
    environment:
      BROWSY_SPACES: spaces
    volumes:
      - /home/you/browsy-spaces:/mnt/disks/spaces
```

Create the host folder first, owned by the user Browsy runs as (`mkdir /home/you/browsy-spaces`). The `spaces` folder itself isn't listed: each folder inside it is, as a space. A space can't take the name of a disk. Renaming one keeps its access and share links; deleting one keeps its files for 30 days in `.browsy-deleted` inside the spaces folder on the host.

**Old folders.** Removing a mount from the compose file leaves an empty folder under `/mnt/disks` that Browsy shows as *Not connected*. Open it from **Health & space** and press **Remove from list**. Browsy deletes it if it may, otherwise hides it until something is mounted there again.

Good to know: renaming or moving a folder in Browsy keeps its access settings. Done outside Browsy (a shell, Samba), the settings stay on the old name. Folders that were given access and later deleted keep their settings until removed under **Admin**.

## 13. Scheduled copies (backups between disks)

Under **Admin → Scheduled copies**, keep a folder copied to another disk at set times, for example `media/Family` to the backup disk every night at 3:00.

- **Copy** adds new files and updates changed ones. Files deleted from the original stay in the copy.
- **Mirror** also removes from the copy what was deleted from the original.
- Nothing is lost on the copy: the old version of a changed file, and anything a mirror removes, goes to that disk's trash (**Trash** in Browsy), where it can be restored.
- Only new and changed files are copied (same size and modification time counts as unchanged), so a nightly run reads little and finishes quickly. **Check every copied file by reading it back** is safer on old disks but takes about twice as long.
- A copy never writes to a disk that isn't plugged in. A mirror refuses to remove anything when the original folder is empty (an unplugged or failed disk), and the run is marked failed.
- Each run shows what it did and the files it couldn't copy, and appears under **Activity**. A run that fails or has errors sends an alert, if alerts are set up.
- Press ▶ to run one now. A run missed while the server was off happens a minute after Browsy starts again.
