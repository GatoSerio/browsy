#!/usr/bin/env bash
# Measures Browsy's memory and CPU on this machine, with a generated test
# disk: after start-up, while indexing, idle, and under a mixed workload
# (WebDAV listings and downloads, the web app's folder lists and search).
#
#   make build && scripts/measure.sh            # FILES=100000 IDLE=60 LOAD=60
#   BIN=/path/to/browsy FILES=300000 scripts/measure.sh
#
# Needs curl and python3. Nothing outside a temporary folder is touched.
set -euo pipefail

BIN=${BIN:-bin/browsy}
FILES=${FILES:-100000}
IDLE=${IDLE:-60}
LOAD=${LOAD:-60}
PORT=${PORT:-18899}
WORK=$(mktemp -d)
B="http://127.0.0.1:$PORT"
trap 'kill $PID 2>/dev/null || true; rm -rf "$WORK"' EXIT

echo "Making a test disk with $FILES files in $((FILES / 100)) folders…"
python3 - "$WORK/disks/media" "$FILES" <<'PY'
import os, sys
root, n = sys.argv[1], int(sys.argv[2])
for i in range(n):
    d = os.path.join(root, f"year{i // 10000:02d}", f"album{i // 100:04d}")
    if i % 100 == 0:
        os.makedirs(d, exist_ok=True)
    ext = ("jpg", "txt", "pdf", "mp3")[i % 4]
    with open(os.path.join(d, f"file{i:07d}.{ext}"), "wb") as f:
        f.write(os.urandom(1024))
PY
mkdir -p "$WORK/data"

BROWSY_ADDR=127.0.0.1:$PORT BROWSY_DATA=$WORK/data BROWSY_DISKS_ROOT=$WORK/disks BROWSY_REQUIRE_MOUNT=false \
  BROWSY_HEALTH_MINUTES=0 BROWSY_SETUP_TOKEN=measure-setup-token "$BIN" >"$WORK/log" 2>&1 &
PID=$!
for _ in $(seq 50); do curl -sf "$B/api/health" >/dev/null && break; sleep 0.2; done

hz=$(getconf CLK_TCK)
cpu() { awk '{print $14 + $15}' /proc/$PID/stat; }               # user + system ticks
rss() { awk '/^VmRSS/ {print int($2 / 1024)}' /proc/$PID/status; } # MB
peak() { awk '/^VmHWM/ {print int($2 / 1024)}' /proc/$PID/status; }
pct() { awk -v a="$1" -v b="$2" -v s="$3" -v hz="$hz" 'BEGIN {printf "%.1f", (b - a) / hz / s * 100}'; }

echo "After start-up: $(rss) MB"
start=$(date +%s.%N)
until grep -q 'scan done.*disk=media' "$WORK/log"; do sleep 0.5; done
took=$(awk -v s="$start" -v e="$(date +%s.%N)" 'BEGIN {printf "%.1f", e - s}')
echo "Indexing $FILES files: ${took}s, $(awk -v t="$(cpu)" -v hz="$hz" 'BEGIN {printf "%.1f", t / hz}') CPU seconds, peak $(peak) MB"

# Thumbnails and document text are made on demand or in the background for
# real files; the generated files aren't real, so this measures the rest.
sleep 5
c0=$(cpu)
sleep "$IDLE"
echo "Idle ${IDLE}s: $(pct "$c0" "$(cpu)" "$IDLE")% of one core, $(rss) MB"

J="$WORK/jar"
curl -sf -c "$J" -H 'X-Browsy: 1' -H 'Content-Type: application/json' -d '{"username":"admin","password":"measure-password","code":"measure-setup-token"}' "$B/api/setup" >/dev/null
AP=$(curl -sf -b "$J" -H 'X-Browsy: 1' -H 'Content-Type: application/json' -d '{"name":"measure"}' "$B/api/me/app-passwords" | python3 -c 'import json,sys; print(json.load(sys.stdin)["password"])')

worker() {
  local n=0 end=$(($(date +%s) + LOAD)) i a y
  while [ "$(date +%s)" -lt "$end" ]; do
    i=$((RANDOM * 32768 + RANDOM)); i=$((i % FILES)); a=$((i / 100)); y=$((i / 10000))
    dir=$(printf 'year%02d/album%04d' "$y" "$a")
    case $(($1 % 4)) in
      0) curl -s -o /dev/null -u "admin:$AP" -X PROPFIND -H 'Depth: 1' "$B/remote.php/dav/files/admin/media/$dir/" ;;
      1) curl -s -o /dev/null -u "admin:$AP" "$B/remote.php/dav/files/admin/media/$dir/$(printf 'file%07d' "$i").$(echo jpg txt pdf mp3 | cut -d' ' -f$((i % 4 + 1)))" ;;
      2) curl -s -o /dev/null -b "$J" -H 'X-Browsy: 1' "$B/api/fs/list?disk=media&path=$dir" ;;
      3) curl -s -o /dev/null -b "$J" -H 'X-Browsy: 1' "$B/api/search?q=file$((i % 1000))" ;;
    esac
    n=$((n + 1))
  done
  echo "$n" >"$WORK/n$1"
}
c0=$(cpu)
for w in 0 1 2 3 4 5 6 7; do worker "$w" & done
wait $(jobs -p | grep -v "^$PID$") 2>/dev/null || true
reqs=$(awk '{s += $1} END {print s}' "$WORK"/n*)
echo "Load ${LOAD}s, 8 clients: $reqs requests ($((reqs / LOAD))/s), $(pct "$c0" "$(cpu)" "$LOAD")% of one core, $(rss) MB now, peak $(peak) MB"
echo "Database: $(du -sm "$WORK/data" | cut -f1) MB  ·  Program: $(du -m "$BIN" | cut -f1) MB"
