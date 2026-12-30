# Browsy

Your files and photos on your own home server, in a web app that also works on your phone. One small container, no separate database.

**Browsy is not a backup.** Disks fail and people make mistakes: keep a second copy of anything you can't lose, on another device.

- **Files:** browse, preview, edit, upload, share by link, and get back what was deleted or replaced.
- **People:** accounts, groups, access per folder, private home folders, two-step login and passkeys.
- **Photos:** by date and on a map, with uploads from the Nextcloud phone apps.
- **Sync:** works with the Nextcloud apps for Windows, Mac, Linux, Android and iPhone, as a network drive (WebDAV), and with calendar apps (CalDAV).
- **Disks:** health warnings, scheduled copies, duplicates, and what fills the space. A disk that is unplugged is never written to.
- **Small extras:** recipes, notes, 3D models, and libraries for books and for music (with your Subsonic apps) that you turn on if you want them.

When idle, it used 67 MB of memory on our home server, with all its real disks and users, and about 35 MB with a single test disk ([how it was measured](docs/resources.md)). Everything it does, and what it doesn't, next to Nextcloud: [docs/FEATURES.md](docs/FEATURES.md).

## Install

Browsy runs in Docker on a Linux machine (x86-64). Follow [docs/install.md](docs/install.md), or [deploy/host-setup.md](deploy/host-setup.md) for a home server with USB disks. Before you open it to the internet, read [docs/security.md](docs/security.md).

## More

- [What's new](CHANGELOG.md)
- [Optional parts: Books, Music and Movies](docs/modules.md)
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

Problems and ideas go in the issues here. For security problems, see [SECURITY.md](SECURITY.md). Before you write a larger change, open an issue to talk about it. For anything private: [ola@gatoserio.com](mailto:ola@gatoserio.com).

## Licence

Browsy is source-available under the [PolyForm Noncommercial License 1.0.0](LICENSE.md): free for home and non-commercial use. A company that wants to use it needs permission, so please ask us.

Required Notice: Copyright 2026 Gato Sério (https://gatoserio.com)

Made in Portugal with 🤖💾🐈 by Gato Sério.
