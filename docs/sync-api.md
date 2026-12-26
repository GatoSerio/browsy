# Browsy sync API (v1)

This is the server half of desktop sync. A sync client keeps a local copy of the file index, follows a change feed, and reads and writes files with version checks, so two devices never silently overwrite each other.

All endpoints live under `/api/sync/`. Responses are JSON unless noted. `GET /api/sync/info` returns `apiVersion`. Breaking changes will bump it.

## Authentication

Each device gets an **app password** from the Account page (Network drive section). Send it as a bearer token:

```
Authorization: Bearer abcd-efgh-ijkl-mnop-qrst-uvwx
```

- It works only for `/api/sync/*` (and, with HTTP Basic, for `/dav/`). It never opens the web app.
- Revoking it on the Account page locks the device out at once (`401`).
- Failed attempts are throttled per IP address.
- A browser session cookie also works. In that case write requests need the `X-Browsy: 1` header, as everywhere in the API.

## Model

- **Disks** are the top level. `info` lists the ones the user can read, with `access` (`read` or `write`). Disks themselves can't be created, renamed or deleted.
- An **entry** has these fields:
  - `id`: stable, see below.
  - `disk`.
  - `path`: relative to the disk, `/`-separated, no leading slash.
  - `isDir`, `size`.
  - `mtime`: unix seconds.
  - `etag`: files only.
- **IDs** survive:
  - renames and moves made through Browsy (web app, WebDAV, this API), including moves between disks;
  - renames inside one folder seen by the file watcher (for example over Samba), when unambiguous.

  Other outside changes appear as a delete plus a create.
- **ETags** come in two kinds:
  - Strong `"…"`: one exact version on disk. Returned by downloads and writes.
  - Weak `W/"…"`: from the index (size and whole-second mtime). Found in listings and the feed.

  Both are accepted in `If-Match`. A weak tag matches when size and mtime-in-seconds match.

## Endpoints

### `GET /api/sync/info`

```json
{ "apiVersion": 1, "serverVersion": "…", "user": {"id": 1, "username": "mariana"},
  "disks": [{"name": "media", "access": "write"}], "cursor": 1234, "oldestCursor": 1000 }
```

### `GET /api/sync/list?disk=media[&under=Photos][&after=0][&limit=5000]`

Pages through every indexed entry of a disk in ID order, with the next page at `after=<next>`. The first page (`after=0`) also returns:

- `cursor`: follow the feed from here once the listing is done. Changes made while paging are replayed, so apply them idempotently.
- `complete`: false while the disk's first scan is still running.

```json
{ "cursor": 1234, "complete": true, "entries": [ {"id": 7, "disk": "media", "path": "Docs/a.txt", "isDir": false, "size": 5, "mtime": 1700000000, "etag": "W/\"5-6553f100\""} ], "more": true, "next": 7 }
```

### `GET /api/sync/changes?cursor=N[&limit=1000][&wait=30]`

Returns changes after `cursor`, oldest first, only on disks the user can read:

```json
{ "changes": [ {"seq": 1235, "op": "move", "id": 7, "disk": "media", "path": "Docs/b.txt", "oldDisk": "media", "oldPath": "Docs/a.txt", "isDir": false, "size": 5, "mtime": 1700000000, "etag": "W/\"…\""} ],
  "cursor": 1235, "more": false }
```

- The `op` values:
  - `create`: a new entry.
  - `update`: a file's content changed (new size or mtime).
  - `move`: the entry with this `id` now lives at `disk`/`path`. Each entry inside a moved folder gets its own `move`.
  - `delete`: the entry is gone. For a folder, its contents get their own deletes.
- A move onto or off a disk the user can't read arrives as a `create` or a `delete`.
- Parents are always reported before their children.
- Store the returned `cursor` after applying the page. Repeat while `more` is true.
- `wait` (0–60 seconds) holds the request until there is something to return. Use it for near-instant updates without polling hard.
- **`410 Gone`** with `{"reset": true}` means the cursor is older than the retained history. The server keeps 90 days and at most 2 million changes. List everything again.

### `GET /api/sync/file?id=7` or `?disk=media&path=Docs/a.txt`

Downloads one file.

- Response headers: `ETag` (strong) and `Accept-Ranges`.
- `If-None-Match` gives `304`.
- `Range` requests work, for resuming.

### `PUT /api/sync/file?disk=media&path=Docs/a.txt`

The body is the whole file.

- **A precondition is required.** Send one of:
  - `If-None-Match: *` to create. Fails with `412` if something already exists.
  - `If-Match: <etag>` to replace exactly that version. Fails with `412` if the file changed since.
  - Neither: `428`.
- `412` responses include the current `etag` (also in the `ETag` header) and `exists`. The usual client reaction is to keep the local file as a conflict copy (`a (conflict from Laptop 2026-12-05).txt`), upload that, and download the server version.
- Optional header `X-Browsy-Mtime: <unix milliseconds>` sets the file's modification time.
- The parent folder must exist (`409` otherwise). Create it with `mkdir`.
- The upload is written to a temporary file and renamed into place only if the whole body arrived, so readers never see half a file.
- Responses:
  - `201` (created) or `200` (replaced).
  - The body is the entry with its `id` and strong `etag`. It is indexed before the response, so it is also in the feed.

### `DELETE /api/sync/file?id=7` or `?disk=…&path=…`

Moves the file or folder to the Browsy trash, where it can be restored.

- For files, `If-Match` is optional. A stale tag gives `412`.

### `POST /api/sync/mkdir` `{"disk": "media", "path": "New/Deep"}`

Creates the folder and any missing parents. An existing folder is fine. Returns the entry.

### `POST /api/sync/move` `{"disk": "media", "path": "Docs/a.txt", "toDisk": "backup", "toPath": "Old/a.txt", "ifMatch": "…"}`

Renames or moves a file or folder and keeps its ID.

- `toDisk` defaults to `disk`.
- The destination's parent must exist.
- If the destination itself exists, the response is `409`. A case-only rename is allowed.
- Between disks, the data is copied and checked, then the original is trashed.
- Returns the entry at its new place.

## Status codes

| Code | Meaning |
|---|---|
| 400 | Bad request (invalid name or path) |
| 401 | Missing, wrong or revoked token |
| 403 | Read-only access to that disk |
| 404 | No such disk (or no access), file or ID |
| 409 | Parent missing, or a name is already taken |
| 410 | Cursor too old: list again |
| 412 | Version check failed: someone else changed it |
| 428 | Write without `If-Match` or `If-None-Match` |
| 503 | Disk not mounted |

## Names that Windows or macOS can't store (client side)

Names on the server can be anything Linux allows. Clients must map names their system can't store, and map them back when uploading. The suggested rules, so all clients agree:

- **Windows:**
  - The characters `< > : " \ | ? *` and control characters become the Unicode look-alikes in U+F000–U+F0FF, the same scheme as Cygwin, WSL and SMB "mapchars": `0xF000 + code` for control characters, and a fixed table for the others.
  - Trailing dots and spaces become U+F02E and U+F020.
  - Reserved names (`CON`, `PRN`, `AUX`, `NUL`, `COM1`–`COM9`, `LPT1`–`LPT9`, with or without an extension) get their last character mapped the same way.
- **Case-only collisions** (`a.txt` and `A.txt` in one folder) on case-insensitive disks: show the first one by ID under its name. Show the others as `A (2).txt` and keep them read-only locally until renamed.
- **Normalization:** macOS may hand back decomposed Unicode (NFD). Compare names in NFC, and upload in the form the server listed.

## Writing a client: the loop

1. `info`, then for each disk run `list` through every page. Store entries by `id` and keep the first page's `cursor`.
2. Loop over `changes?cursor=…&wait=30` and apply each change to local placeholders by `id`.
3. On local edits:
   - Upload with `If-Match: <etag you last saw>`.
   - On `412`, make a conflict copy as above.
   - For a new file, use `If-None-Match: *`.
4. Download on open, with `Range` to resume. Keep the strong `etag` for the next upload.
5. On `410`, go back to step 1. Match the new listing to local items by `id` and keep local edits that weren't uploaded yet.
