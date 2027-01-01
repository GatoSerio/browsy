# Browsy

Your files and photos on your own home server, in a web app that also works on your phone. One small container, no separate database.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/browsy-dark.webp">
  <img alt="Browsy at work: a folder of photos, an album playing, a film to go on with, and a shelf of books" src="docs/images/browsy-light.webp">
</picture>

**Browsy is not a backup.** Disks fail and people make mistakes: keep a second copy of anything you can't lose, on another device.

**[browsy.gatoserio.com](https://browsy.gatoserio.com)** has screenshots, the docs and a comparison with Nextcloud.

- **Files:** browse, preview, edit, upload, share by link, and get back what was deleted or replaced.
- **People:** accounts, groups, access per folder, private home folders, two-step login and passkeys.
- **Photos:** by date and on a map, with uploads from the Nextcloud phone apps.
- **Sync:** works with the Nextcloud apps for Windows, Mac, Linux, Android and iPhone, as a network drive (WebDAV), and with the calendar, tasks and contacts of phones and computers (CalDAV, CardDAV).
- **Disks:** health warnings, scheduled copies, duplicates, and what fills the space. A disk that is unplugged is never written to.
- **Calendar, tasks and contacts:** shared at home, with reminders also when Browsy is closed.
- **Small extras:** recipes, notes and 3D models.
- **Optional parts:** libraries for books, music, and films and series, that you turn on if you want them.

When idle, it used 67 MB of memory on our home server, with all its real disks and users, and about 35 MB with a single test disk ([how it was measured](docs/resources.md)). Everything it does, and what it doesn't, next to Nextcloud: [docs/FEATURES.md](docs/FEATURES.md).

## Optional parts

Each is off until you turn it on, works on the folders you already have, and never moves your files ([how](docs/modules.md)).

### Movies

Your films and series in the browser and in Jellyfin's apps on the TV and the phone. Go on where you were, subtitles, what to watch tonight, and the episodes that are missing.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/movies-dark.webp">
  <img alt="Movies: a film to go on with, and what is being watched" src="docs/images/movies-light.webp">
</picture>

### Music

An album goes on playing while you look at other pages, and Subsonic apps can connect to it. Playlists, lyrics, radio, songs kept on the phone, and links for people without an account.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/music-dark.webp">
  <img alt="Music: an album playing, with the wave of the song" src="docs/images/music-light.webp">
</picture>

### Books

E-books, comics and audiobooks, to read or listen to in the browser, or on a Kobo and other e-readers, going on where you stopped.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/books-dark.webp">
  <img alt="Books: a shelf of covers" src="docs/images/books-light.webp">
</picture>

### AI agents

Let Claude, or another agent you use, look through your music, books, films and files and suggest what to put right. If you tick them for it, it can also help with your calendar, tasks, contacts, notes and recipes, and tell you what you share and how your disks and copies are. You see each change before it is made, and can listen, read or watch first. It can also play music on a device of yours, or a film on your TV, when you ask. Browsy itself has no AI and sends nothing anywhere ([how](docs/agents.md)).

### On a phone

Open it in the browser and add it to the home screen.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/phone-dark.webp">
  <img alt="Four phones: films to go on with, the page of a film, a song playing, and a folder of photos" src="docs/images/phone-light.webp">
</picture>

## Install

Browsy runs in Docker on a Linux machine (x86-64). Follow [docs/install.md](docs/install.md), or [deploy/host-setup.md](deploy/host-setup.md) for a home server with USB disks. Before you open it to the internet, read [docs/security.md](docs/security.md).

## More

- [What's new](CHANGELOG.md)
- [Optional parts: Books, Music and Movies](docs/modules.md)
- [AI agents](docs/agents.md)
- [Sync API](docs/sync-api.md)
- [Steps to test each feature](docs/TEST-GUIDE.md)
- [Languages: correct or add a translation](docs/languages.md)

## Development

You need Go 1.26 or newer and Node 22 or newer.

```bash
make dev-server   # API on :8080, disks taken from ./dev-disks (create folders there)
make dev-web      # web app on :5173 with hot reload, using the API on :8080
make test         # Go tests, including an end-to-end API test
make build        # the program in bin/, with the web app inside
```

`make dev-server` sets `BROWSY_REQUIRE_MOUNT=false`, which lets plain folders act as disks.

To release, add a section with the next version at the top of [CHANGELOG.md](CHANGELOG.md) and merge it to `main`.

Browsy is built with AI help, and reviewed and tested.

## Help

Problems and ideas go in the issues here. For security problems, see [SECURITY.md](SECURITY.md). To send a change, see [CONTRIBUTING.md](CONTRIBUTING.md). For anything private: [ola@gatoserio.com](mailto:ola@gatoserio.com).

## Licence

Browsy is open source, under the [GNU Affero General Public License](LICENSE.md), version 3 or any later version (`AGPL-3.0-or-later`). You may use it, at home or at work, change it and share it. If you share a changed version, or let others use one over a network, offer them its source code under the same licence.

**The name and the logo** are not part of that licence: the names Browsy and Gato Sério, their logos, and Browsy's icons (`icon.svg`, `icon-192.png`, `icon-512.png` and `apple-touch-icon.png` in `web/public`) stay Gato Sério's. You may pass Browsy on with them as it is, and change it for yourself. A changed version that you share, or that you offer to others as a service, needs a name and icons of its own. You may say that it is based on Browsy.

Versions up to 1.61.0 came out under the PolyForm Noncommercial License 1.0.0.

Copyright 2026 Gato Sério (https://gatoserio.com) and contributors. Browsy comes without any warranty.

The bands and the covers of the books and albums in the pictures are made up. The films are open films by the Blender Foundation, and the photos are by NASA and others ([credits](docs/images/CREDITS.md)).

Made in Portugal with 🤖💾🐈 by Gato Sério.
