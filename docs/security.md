# Security

What protects your files in Browsy, what doesn't, and how to report a problem.

## What Browsy does

- **Logins:** passwords are hashed with Argon2id. You can add a passkey or an authenticator app, and require one for everyone or only from outside your home. Failed logins are limited in a way that can't lock you out of your own account.
- **Access:** every copy, move, zip, share and delete checks everything inside the folder. People see only what they can open.
- **Links:** share links can have a password and an end date. They stop working as soon as their owner loses access.
- **Container:** Browsy runs as an ordinary user, with a read-only image and no special rights. Mounting disks is done by a separate small helper that only accepts the disks in its own config file.
- **Files from other people:** previews have limits on size, time and depth, so a harmful archive or document can't fill the memory or the disk.
- **AI agents:** off until an admin lets them in. Each has a key of its own that opens nothing else, sees only what its person sees, and can be revoked. They can only suggest changes to details, and to the name and folder of files, and a person who may make that change accepts them. They don't get what is in files, but for what a camera wrote in a photo, and for calendars, tasks, contacts, notes (`.md`) and recipes, which a new key can't read until the person ticks them, as for the passages they highlighted in books. Changes to those are suggested too: what is made at once is new, and never replaces anything. A person can let a key see small pictures and first pages, and where a photo was taken, which then go to the company that runs the agent: off unless they turn it on. A key can also be let see what its person shares, without the addresses of links, and an admin's how the disks and copies are: only to look, and off until ticked. At once they add events, tasks, contacts, notes and recipes, tick tasks off, and change the person's own playlists, shelves, tags, stars, favourites, diaries and lists of what to read and watch, and play on that person's own devices and TV ([AI agents](agents.md)).
- **Devices that play:** only the person's own other devices, and their agent, can tell a device or a TV what to play. A TV's line closes when its app password is taken out.
- **Browser:** a strict Content-Security-Policy, HTTPS-only cookies on HTTPS, and protection against requests from other sites.

## What it doesn't do

- **Files aren't encrypted on the disk.** Anyone who takes the disk can read it. Use disk encryption such as LUKS if that matters to you.
- **Admins can open everything,** private folders included.
- **The proxy in front matters.** If it passes on an address the visitor made up, someone outside can look like they're at home. [Install Browsy](install.md) says how to set it.
- **Saving from another app:** a website can fill in the **Save to Browsy** page with its own files. Nothing is saved until you press Save, so check what's there first.

## How it was checked

Browsy had six security reviews in December 2026, the last one of Books and Music. They were done with AI tools, by attacking a copy of the program and writing a test for each problem found. The serious and medium problems were fixed, and those tests run on every change. No outside security company has reviewed it.

## Before you put it on the internet

1. Create the admin account first.
2. Set `BROWSY_REQUIRE_2FA: outside`, and have everyone add a passkey or an authenticator app. **Admin → Users & access** lists who has none.
3. Log in from your phone over mobile data and look at the **Activity log**. It should show your phone's public address and `"outside":true`.
4. Keep Browsy up to date.

## Report a problem

Write to [ola@gatoserio.com](mailto:ola@gatoserio.com), not in a public issue. Say what you did, what happened and which version you run (it's under **About**).
