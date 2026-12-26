# Resource use, and a comparison with Nextcloud

Browsy is a lighter choice than Nextcloud for a small home server: it
uses much less of it. This page has Browsy's own measurements, how Browsy keeps
them low, and a script to compare it with Nextcloud on your own machine.

## Browsy, measured

[`scripts/measure.sh`](../scripts/measure.sh) makes a test disk, starts
Browsy on it, and measures memory and CPU at each stage. Measured on a
4-core cloud machine (Xeon at 2.3 GHz), Browsy 1.0 built from this
repository, content search off (it reads document text in the background
once, see below):

| | 100,000 files | 300,000 files |
|---|---|---|
| Indexing a new disk | 5 s, 7 CPU seconds | 18 s, 25 CPU seconds |
| Peak memory while indexing | 152 MB | 152 MB |
| Idle CPU | 0.1% of one core | 0.1% of one core |
| Idle memory | 32 MB | 37 MB |
| Under load (8 clients: WebDAV listings and downloads, folder lists, search) | 317 requests/s, 1.2 cores | 288 requests/s, 1.2 cores |
| Peak memory under load | 161 MB | 161 MB |
| Database | 51 MB | 133 MB |
| Program | 28 MB | 28 MB |

Memory doesn't grow with the number of files: the scan streams through the
disk in batches, and the peak is the same at 100,000 and 300,000 files.
After a scan, Go hands the memory back to the system within a few minutes.

With content search on, Browsy reads the text of documents (text files,
PDFs, Office files) in the background, at an unhurried pace: a few percent
of one core until the backlog is done, then nothing. It runs again only for
new and changed documents. `BROWSY_CONTENT_SEARCH=false` turns it off.

Run it yourself (it needs curl and python3, and touches nothing outside a
temporary folder):

```sh
make build && scripts/measure.sh                 # FILES=100000 IDLE=60 LOAD=60
FILES=300000 BIN=/path/to/browsy scripts/measure.sh
```

## Why it stays small

- **One process, no helpers.** One Go program serves the web app, WebDAV,
  the Nextcloud apps and the sync API. No web server, no PHP workers, no
  database server, no Redis, no cron container.
- **SQLite** for everything Browsy keeps (users, the file index, shares,
  versions), in one file under `data/`.
- **No polling.** Changes are noticed through inotify, and the
  apps' long polls wait without work. Nothing runs on a timer except the
  hourly disk health check (which doesn't wake sleeping disks), the daily
  re-index (`BROWSY_RESCAN_HOURS`), scheduled copies you set up, and an
  hourly cleanup of old file versions.
- **Work on demand.** Thumbnails are made when a folder is first viewed and
  cached on disk. The Office and PDF previews too.
- **Cheap file versions.** A version is a hard link to the replaced file, so
  keeping it copies no bytes.
- **The web app loads in parts.** The code editor, PDF viewer, Markdown
  preview and admin pages download only when opened.

## Browsy and Nextcloud on the same machine

Measured with [`scripts/compare-nextcloud.sh`](../scripts/compare-nextcloud.sh)
on our home server, a NUC, in December 2026: an Intel Celeron J3455
(4 cores, 1.5 GHz, up to 2.3 GHz) with 4 GB of memory, on Debian 13.
Browsy 1.1 is the live
install, serving all of its real disks and users. Nextcloud is a fresh
install set up like a production one: the linuxserver image, MariaDB, Redis
for file locking, and the usual tuning (APCu cache, background jobs through
cron, preview limits). It counts all three containers. Both are behind the same
Caddy proxy and serve the same 300 full-size photos (about 1 GB). Each sat
idle for 5 minutes, then got the same workload: 4 clients listing a folder of
100 photos and downloading them, for a minute.

| | Browsy | Nextcloud |
|---|---|---|
| Idle CPU (% of one core) | 0.45 | 2.35 |
| Idle memory | 67 MB | 276 MB |
| Idle peak memory | 67 MB | 299 MB |
| CPU under load (% of one core) | 142 | 214 |
| Memory under load | 72 MB | 282 MB |
| Peak memory under load | 75 MB | 292 MB |
| Requests in 60 s, 4 at once | 1,121 | 850 |
| Median request time | 88 ms | 240 ms |
| Images on disk | 868 MB | 2,125 MB |

- **Idle:** Browsy uses a fifth of the CPU and a quarter of the memory.
  Nextcloud's idle CPU is mostly its background job, every 5 minutes.
- **Under load:** Browsy answered 32% more requests and was nearly three
  times quicker per request. Each request cost it about half the CPU: 76 ms
  against 151 ms. Its memory barely moved.
- **On disk:** most of Browsy's image is ffmpeg and libvips, for thumbnails
  of videos and photos. Nextcloud also keeps a second copy of every file in
  its data folder, because files uploaded to it live there. Browsy serves the
  disks in place.

Browsy's idle memory here (67 MB) is higher than in the test above (32 MB)
because it holds the index of every disk on the server, not one test disk.

## Comparing with your Nextcloud

The fair comparison is on your own server, with your data and the same hardware.
[`scripts/compare-nextcloud.sh`](../scripts/compare-nextcloud.sh) does it
with both running in Docker:

1. Pick a folder that is in both, with a few hundred files (photos are good).
   [`scripts/test-photos.sh`](../scripts/test-photos.sh) fills one with free
   photos from [Lorem Picsum](https://picsum.photos) (Unsplash license):
   `scripts/test-photos.sh /path/to/folder 300` (about 1 GB).
2. Make an app password in each: Browsy's **Account** page, and Nextcloud's
   **Settings → Security → Devices & sessions**.
3. Find the container names with `docker ps`. For Nextcloud, list all of
   its containers: the app, the database, Redis, cron, any others.
4. Run it (it only reads: PROPFIND and GET):

```sh
BROWSY_FOLDER=https://browsy.your-tailnet.ts.net/remote.php/dav/files/you/media/Photos/2024 \
BROWSY_USER=you BROWSY_PASS=xxxxx BROWSY_CONTAINERS="browsy" \
NC_FOLDER=https://cloud.example.org/remote.php/dav/files/you/Photos/2024 \
NC_USER=you NC_PASS=xxxxx NC_CONTAINERS="nextcloud nextcloud-db nextcloud-redis nextcloud-cron" \
scripts/compare-nextcloud.sh
```

It watches each one idle for 5 minutes (long enough to include one run of
Nextcloud's background job), then sends both the same workload in turn: 4
clients listing the folder and downloading its files for a minute, as the
sync and phone apps do. It prints a table:

| | Browsy | Nextcloud |
|---|---|---|
| Idle CPU (% of one core) | | |
| Idle memory (MB) | | |
| Idle peak memory (MB) | | |
| CPU under load (% of one core) | | |
| Memory under load (MB) | | |
| Peak memory under load (MB) | | |
| Requests in 60s, 4 at once | | |
| Median request time (ms) | | |
| Images on disk (MB) | | |

Run it at a quiet time, when no sync app is busy with either. Busy
background work (Nextcloud's preview generation or a Browsy re-index) shows
up in the idle numbers: run it again a little later if one stands out. For
the whole picture, also compare what each keeps on disk: Nextcloud's data
folder holds every file uploaded to it (unless it's on external storage),
plus its previews and database. Browsy
serves the disks in place, so its `data/` folder holds only the index,
thumbnails and settings (`du -sh` on each).
