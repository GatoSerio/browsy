#!/usr/bin/env bash
# Compares the resources Browsy and Nextcloud use on the same machine: idle,
# and under the same workload (WebDAV folder listings and downloads, as the
# sync and phone apps do). Run it on the NUC with both running in Docker.
#
#   BROWSY_FOLDER=https://browsy.your-tailnet.ts.net/remote.php/dav/files/you/media/Photos/2024 \
#   BROWSY_USER=paulo BROWSY_PASS=<app password from Browsy's Account page> \
#   BROWSY_CONTAINERS="browsy" \
#   NC_FOLDER=https://cloud.example.org/remote.php/dav/files/you/Photos/2024 \
#   NC_USER=paulo NC_PASS=<app password from Nextcloud's Security settings> \
#   NC_CONTAINERS="nextcloud nextcloud-db nextcloud-redis nextcloud-cron" \
#   scripts/compare-nextcloud.sh
#
# Pick a folder with the same files in both (a few hundred is plenty). The
# script only reads: PROPFIND and GET. Container names: `docker ps`.
# IDLE and LOAD set how many seconds each phase lasts (default 300 and 60),
# CLIENTS how many requests run at once (default 4).
set -euo pipefail

IDLE=${IDLE:-300} # covers one run of Nextcloud's background job (every 5 minutes)
LOAD=${LOAD:-60}
CLIENTS=${CLIENTS:-4}
for v in BROWSY_FOLDER BROWSY_USER BROWSY_PASS BROWSY_CONTAINERS NC_FOLDER NC_USER NC_PASS NC_CONTAINERS; do
  [ -n "${!v:-}" ] || { echo "Set $v (see the top of this script)." >&2; exit 2; }
done
command -v docker >/dev/null && command -v curl >/dev/null || { echo "Needs docker and curl." >&2; exit 2; }
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# One sample of a stack: total CPU % (100 = one core) and memory in MB.
sample() {
  docker stats --no-stream --format '{{.CPUPerc}} {{.MemUsage}}' $1 | awk '
    function mb(s,  n, u) { n = s + 0; u = s; sub(/^[0-9.]+/, "", u)
      if (u ~ /^GiB|^GB/) return n * 1024; if (u ~ /^KiB|^kB/) return n / 1024; if (u ~ /^B/) return n / 1048576; return n }
    { cpu += $1 + 0; mem += mb($2) } END { printf "%.2f %.1f\n", cpu, mem }'
}

# Samples a stack every few seconds for $2 seconds; prints average CPU,
# average memory and peak memory.
watch_stack() {
  local end=$(($(date +%s) + $2))
  : >"$WORK/samples"
  while [ "$(date +%s)" -lt "$end" ]; do sample "$1" >>"$WORK/samples"; done
  awk '{ c += $1; m += $2; if ($2 > p) p = $2; n++ } END { printf "%.2f %.0f %.0f\n", c / n, m / n, p }' "$WORK/samples"
}

image_mb() {
  local total=0 img
  for c in $1; do
    img=$(docker inspect --format '{{.Image}}' "$c")
    total=$((total + $(docker image inspect --format '{{.Size}}' "$img") / 1048576))
  done
  echo "$total"
}

# The files in the folder, from one PROPFIND.
files_of() {
  curl -fsS -u "$2:$3" -X PROPFIND -H 'Depth: 1' "$1/" |
    grep -oE '<([a-zA-Z0-9]+:)?href>[^<]+' | sed -E 's/^<[^>]+>//' | grep -v '/$' || true
}

load() { # url user pass files-file
  local origin end n=0 t
  origin=$(echo "$1" | grep -oE '^https?://[^/]+')
  end=$(($(date +%s) + LOAD))
  mapfile -t files <"$4"
  while [ "$(date +%s)" -lt "$end" ]; do
    if [ $((n % 4)) -eq 0 ] || [ ${#files[@]} -eq 0 ]; then
      t=$(curl -s -o /dev/null -w '%{time_total}' -u "$2:$3" -X PROPFIND -H 'Depth: 1' "$1/")
    else
      t=$(curl -s -o /dev/null -w '%{time_total}' -u "$2:$3" "$origin${files[RANDOM % ${#files[@]}]}")
    fi
    echo "$t" >>"$WORK/times.$BASHPID"
    n=$((n + 1))
  done
}

run() { # name folder user pass containers
  local name=$1 idle loadres reqs p50
  echo "== $name ==" >&2
  files_of "$2" "$3" "$4" >"$WORK/files"
  [ -s "$WORK/files" ] || echo "   (no files found in $2: only listings will be measured)" >&2
  echo "   idle for ${IDLE}s…" >&2
  idle=$(watch_stack "$5" "$IDLE")
  echo "   $CLIENTS clients for ${LOAD}s…" >&2
  rm -f "$WORK"/times.*
  for _ in $(seq "$CLIENTS"); do load "$2" "$3" "$4" "$WORK/files" & done
  loadres=$(watch_stack "$5" "$LOAD")
  wait
  reqs=$(cat "$WORK"/times.* | wc -l)
  p50=$(sort -n "$WORK"/times.* | awk '{ a[NR] = $1 } END { printf "%.0f", a[int((NR + 1) / 2)] * 1000 }')
  echo "$name $idle $loadres $reqs $p50 $(image_mb "$5")"
}

b=$(run Browsy "$BROWSY_FOLDER" "$BROWSY_USER" "$BROWSY_PASS" "$BROWSY_CONTAINERS")
n=$(run Nextcloud "$NC_FOLDER" "$NC_USER" "$NC_PASS" "$NC_CONTAINERS")

echo
echo "| | Browsy | Nextcloud |"
echo "|---|---|---|"
paste <(echo "$b" | tr ' ' '\n') <(echo "$n" | tr ' ' '\n') | awk -v load="$LOAD" -v clients="$CLIENTS" '
  BEGIN { split("Name|Idle CPU (% of one core)|Idle memory (MB)|Idle peak memory (MB)|CPU under load (% of one core)|Memory under load (MB)|Peak memory under load (MB)|Requests in " load "s, " clients " at once|Median request time (ms)|Images on disk (MB)", label, "|") }
  NR > 1 { printf "| %s | %s | %s |\n", label[NR], $1, $2 }'
