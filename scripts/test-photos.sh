#!/usr/bin/env bash
# Downloads free test photos into a folder, for trying Browsy or comparing it
# with Nextcloud. The photos come from Lorem Picsum (https://picsum.photos):
# about 1,000 Unsplash photographs, free to use under the Unsplash license,
# no account needed. Each is the full-size original (mostly 2-10 MB), as a
# phone would upload it.
#
#   scripts/test-photos.sh DIR [COUNT]      # COUNT defaults to 300
#
# Photos go in sub-folders of 100 (DIR/photos-01, photos-02, …) named
# picsum-<id>.jpg. Running it again skips photos already there, so it can
# be stopped and resumed. Needs curl.
set -euo pipefail

DIR=${1:?usage: $0 DIR [COUNT]}
COUNT=${2:-300}
PARALLEL=${PARALLEL:-4}
API=${PICSUM_API:-https://picsum.photos/v2/list}
command -v curl >/dev/null || { echo "Needs curl." >&2; exit 2; }
mkdir -p "$DIR"

# The list of photos: one "id url" line each, in pages of 100.
list=$(mktemp)
trap 'rm -f "$list"' EXIT
page=1
while [ "$(wc -l <"$list")" -lt "$COUNT" ]; do
  json=$(curl -fsS --retry 3 "$API?page=$page&limit=100")
  # Each download link holds the photo's id: https://picsum.photos/id/<id>/<w>/<h>
  items=$(printf '%s' "$json" | grep -oE '"download_url": *"[^"]+/id/[0-9]+/[^"]*"' |
    sed -E 's#^"download_url": *"(.*/id/([0-9]+)/[^"]*)"$#\2 \1#' || true)
  [ -n "$items" ] || break # past the last page
  printf '%s\n' "$items" >>"$list"
  page=$((page + 1))
done
head -n "$COUNT" "$list" >"$list.n" && mv "$list.n" "$list"
total=$(wc -l <"$list")
[ "$total" -gt 0 ] || { echo "No photos listed by $API." >&2; exit 1; }
[ "$total" -lt "$COUNT" ] && echo "Only $total photos are available." >&2

# One line per photo to fetch: "url destination".
jobs=$(mktemp)
trap 'rm -f "$list" "$jobs"' EXIT
n=0
while read -r id url; do
  sub=$(printf '%s/photos-%02d' "$DIR" $((n / 100 + 1)))
  n=$((n + 1))
  [ -s "$sub/picsum-$id.jpg" ] && continue
  mkdir -p "$sub"
  echo "$url $sub/picsum-$id.jpg"
done <"$list" >"$jobs"

todo=$(wc -l <"$jobs")
echo "$total photos in $DIR, $((total - todo)) already there, fetching $todo…" >&2
# Each download goes to a .part file first, so a stopped run leaves no half photos.
xargs -P "$PARALLEL" -L 1 sh -c 'curl -fsSL --retry 3 -o "$2.part" "$1" && mv "$2.part" "$2" || { rm -f "$2.part"; echo "failed: $1" >&2; }' _ <"$jobs"
echo "Done: $(find "$DIR" -name 'picsum-*.jpg' | wc -l) photos, $(du -sh "$DIR" | cut -f1)." >&2
