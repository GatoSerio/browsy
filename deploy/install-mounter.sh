#!/usr/bin/env bash
# Installs or updates browsy-mounter on this host, copied out of the Browsy
# image (it never runs inside the container). Run as root:
#   sudo bash install-mounter.sh [image]      (default ghcr.io/gatoserio/browsy:latest)
# Re-run after pulling a new image to update the helper.
#
# The helper runs as root, so the image it comes from matters. Pin it with
# a digest, e.g. the one printed by an earlier run:
#   sudo BROWSY_IMAGE=ghcr.io/gatoserio/browsy@sha256:… bash install-mounter.sh
# An image that only exists locally (built with `docker compose build`) must
# be allowed explicitly:
#   sudo ALLOW_LOCAL_IMAGE=1 bash install-mounter.sh browsy-local:latest
set -euo pipefail
image=${1:-${BROWSY_IMAGE:-ghcr.io/gatoserio/browsy:latest}}
[ "$(id -u)" = 0 ] || { echo "run as root: sudo bash $0" >&2; exit 1; }
for c in docker mount umount blkid systemctl; do
  command -v "$c" >/dev/null || { echo "missing: $c" >&2; exit 1; }
done

tmp=$(mktemp -d)
new=/usr/local/bin/browsy-mounter.new   # not in $tmp: /tmp may be noexec
trap 'rm -rf "$tmp" "$new"; docker rm -f browsy-mounter-extract >/dev/null 2>&1 || true' EXIT

echo "== copying browsy-mounter out of $image"
if ! docker pull -q "$image" >/dev/null; then
  if [ "${ALLOW_LOCAL_IMAGE:-}" = 1 ] && docker image inspect "$image" >/dev/null 2>&1; then
    echo "   (pull failed; using the local image, as ALLOW_LOCAL_IMAGE=1 says)"
  else
    echo "Could not pull $image. Not installing a root program from an image that may be stale or not the one you meant." >&2
    echo "Check the name and your network, or set ALLOW_LOCAL_IMAGE=1 to use a local image on purpose." >&2
    exit 1
  fi
fi
# Use exactly the image just pulled, by digest, even if the tag moves meanwhile.
ref=$(docker image inspect --format '{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}' "$image")
[ -n "$ref" ] || ref=$(docker image inspect --format '{{.Id}}' "$image")
echo "   image: $ref"
echo "   (to install this exact one again: BROWSY_IMAGE=$ref)"
docker create --name browsy-mounter-extract "$ref" >/dev/null
docker cp browsy-mounter-extract:/usr/local/share/browsy/browsy-mounter "$tmp/browsy-mounter"
install -m 0755 -o root -g root "$tmp/browsy-mounter" "$new"
echo "   $("$new" -version)"

share=/usr/local/share/browsy
docker cp browsy-mounter-extract:$share/browsy-mounter.service "$tmp/browsy-mounter.service"

if [ ! -f /etc/browsy-mounter.conf ]; then
  mv -f "$new" /usr/local/bin/browsy-mounter
  install -m 0644 "$tmp/browsy-mounter.service" /etc/systemd/system/browsy-mounter.service
  docker cp browsy-mounter-extract:$share/browsy-mounter.conf.example "$tmp/conf"
  # Browsy's own user (host-setup.md, step 4), if there is one: only it
  # may use the socket, and it owns files on NTFS/exFAT/FAT disks.
  user=${BROWSY_USER:-browsy}
  if uid=$(id -u "$user" 2>/dev/null) && gid=$(id -g "$user" 2>/dev/null); then
    sed -i -e "s/^allow-uid .*/allow-uid $uid/" -e "s/^socket-group .*/socket-group $gid/" \
      -e "s/^owner .*/owner $uid:$gid/" "$tmp/conf"
    echo "   socket for user $user ($uid:$gid)"
  else
    echo "   no user \"$user\": the config says 1000:1000; set allow-uid, socket-group and owner to the user Browsy runs as"
  fi
  install -m 0644 "$tmp/conf" /etc/browsy-mounter.conf
  echo
  echo "== created /etc/browsy-mounter.conf"
  /usr/local/bin/browsy-mounter -config /etc/browsy-mounter.conf check || true
  echo
  echo "Add your disks to /etc/browsy-mounter.conf (the lines above are a start), then run this script again."
  exit 0
fi

# Check the config with the new version before installing it, so an update
# that needs a config change doesn't leave a helper that won't start.
echo "== checking the config"
if ! "$new" -config /etc/browsy-mounter.conf check; then
  echo >&2
  echo "Nothing was changed. Fix /etc/browsy-mounter.conf (every disk line now needs fs=, e.g. fs=ext4;" >&2
  echo "\`lsblk -f\` shows each disk's filesystem), then run this script again." >&2
  exit 1
fi
mv -f "$new" /usr/local/bin/browsy-mounter
install -m 0644 "$tmp/browsy-mounter.service" /etc/systemd/system/browsy-mounter.service

if ! grep -Eq '^[[:space:]]*socket-group[[:space:]]' /etc/browsy-mounter.conf; then
  echo
  echo "Note: /etc/browsy-mounter.conf has no socket-group line, so the socket still belongs"
  echo "to the allow-uid user (as before). Better: run Browsy as its own user and give the"
  echo "socket to its group (deploy/host-setup.md, step 11, \"Browsy's own user\")."
fi

command -v smartctl >/dev/null || echo "Note: disk health (SMART) is read by the helper; install smartmontools on this host for it: apt install smartmontools"

systemctl daemon-reload
systemctl enable browsy-mounter >/dev/null 2>&1
systemctl restart browsy-mounter
sleep 1
systemctl --no-pager --lines=5 status browsy-mounter || true
echo
echo "Done. Browsy needs the socket folder mounted (docker-compose.yml):"
echo "  - /run/browsy-mounter:/run/browsy-mounter"
