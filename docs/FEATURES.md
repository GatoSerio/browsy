# Browsy features

Everything Browsy does, by area, how it compares with Nextcloud, and what it doesn't do. This is the source for the public website, the public README and the Docker image description.

**Keep it current:** when a release adds, changes or removes a feature, update this file in the same pull request, together with [CHANGELOG.md](../CHANGELOG.md). The checklist to try each feature by hand is in [TEST-GUIDE.md](TEST-GUIDE.md).

Last checked against version 1.15.0 (December 2026).

## In one paragraph

Browsy is a self-hosted web file manager for a home server and its disks. It is one small program in one Docker container: about 35–70 MB of memory and no CPU when idle. It serves disks, folders and network shares where they already are, with nothing imported or copied. It adds accounts, groups and per-folder access, sharing, search, previews for almost every kind of file, and disk health. The Nextcloud desktop and phone apps connect to it as if it were a Nextcloud server, and it is also a WebDAV network drive.

## Feature log

### Install and run

- One Docker image (`ghcr.io/gatoserio/browsy`) with the web app built in. SQLite database; no other services needed (no database server, Redis or cron).
- Runs as an unprivileged user with a read-only image and no capabilities. SMART needs none with the mount helper; without it, one (`SYS_RAWIO`).
- Installs as an app (PWA) on desktop and phones, with home-screen icons.
- Health check for Docker (`docker ps` shows healthy).
- Settings by environment variables:
  - `BROWSY_ADDR`, `BROWSY_DATA`, `BROWSY_DISKS_ROOT`, `BROWSY_REQUIRE_MOUNT`
  - `BROWSY_BASE_URL`, `BROWSY_SHARE_URL`
  - `BROWSY_HOMES`, `BROWSY_SPACES`
  - `BROWSY_REQUIRE_2FA`, `BROWSY_SETUP_TOKEN`
  - `BROWSY_TRUSTED_PROXIES`, `BROWSY_HOME_PROXIES`, `BROWSY_CLIENT_IP_HEADER`, `BROWSY_CLIENT_IP_HEADER_FROM`
  - `BROWSY_CONTENT_SEARCH`, `BROWSY_RESCAN_HOURS`, `BROWSY_HEALTH_MINUTES`
  - `BROWSY_MOUNTER_SOCKET`
  - `BROWSY_MODULES`: optional parts, off unless listed ([modules.md](modules.md))
- Releases are numbered. **What's new** in the app shows the changelog, and **About** shows the version, commit and build date.
- Light on resources. On our home server it used about a fifth of Nextcloud's idle CPU and a quarter of its memory, and answered nearly three times quicker ([resources.md](resources.md)).

### Disks and storage

- Serves anything mounted under `/mnt/disks/<name>`: USB disks, internal drives, plain folders, network shares and Docker volumes. Each kind has its own icon and label.
- Never writes to an unplugged disk: a folder that isn't a real mount point is refused (`BROWSY_REQUIRE_MOUNT`).
- **Mount helper** (`browsy-mounter`, optional): a small root service on the host. From each disk's page, admins mount a disk read-only or writable, switch between the two, and unmount it so it's safe to unplug.
  - Only the disks and modes listed in its config file are possible.
  - It remembers each disk's state across reboots and replugs.
  - It supports NTFS (ntfs-3g or ntfs3), exFAT, FAT, ext4, Btrfs, XFS and HFS+.
- **Disk health (SMART):** hourly checks through USB enclosures, without waking sleeping disks.
  - A plain verdict (healthy, warning or failing) with the reasons, temperature and age.
  - History charts, and charts of bad sectors over 30 days, 90 days or a year.
  - A warning when bad sectors keep growing.
  - Admins can run a check or a self-test.
- **Space:** a treemap of each disk to click through, what fills it by type (videos, photos, music, documents, archives, backups), the largest items, and when it will be full.
- **Scheduled copies** between disks (backups):
  - copy or mirror, at set times
  - only new and changed files are copied
  - replaced and removed files go to that disk's trash
  - never writes to an unplugged disk
- **Browsy is not a backup:** admins confirm that once, everyone else is told once, and **Admin** has a reminder while no scheduled copy is on or when the last one didn't work.
- **Backup check:** each scheduled copy is checked weekly against its original: every file is looked for, and a sample is compared byte for byte. The report is emailed; **Check now** runs it at once.
- **Alerts** by ntfy, Telegram or email when a disk:
  - starts failing
  - gets new bad sectors
  - runs hot
  - fills up
  - disconnects
  - recovers
- Old folders left by a removed mount ("Not connected") can be removed from the list.

### Accounts and logins

- The first visit creates the admin, with a setup code printed in the server log.
- Passwords, plus optional two-step login:
  - an authenticator app (TOTP; each code works once)
  - passkeys (fingerprint, face or device PIN; needs https)
- `BROWSY_REQUIRE_2FA` can require two-step login for everyone (`all`), or only from outside the home network (`outside`).
- **App passwords** for each device (network drive, sync apps). They work alongside two-step login.
- **Confirm it's you:** adding a passkey, app password, authenticator or app asks for the password again after 10 minutes.
- **Logged-in browsers:** a list of where you're logged in; log out any one of them, or all the others. A login lasts at most 90 days.
- Throttles failed logins per person and per network, in a way that can't be used to lock the owner out.
- **Invite links:** add a person without choosing their password. The link works once, for 48 hours, and can be copied, shown as a QR code or emailed. Opening it changes nothing until the person starts.
  - They choose a password, add a passkey or an authenticator app, and save recovery codes, all in one go and from anywhere. With `BROWSY_REQUIRE_2FA` on, the second step can't be skipped.
  - Nothing is saved until the end. The admins are told when it is done, and from which address.
- **Activation links** do the same for an account already in use, such as after losing a phone. The old passkeys, codes and logins end.
- **Recovery codes:** ten, each works once in place of the second step.
- **Without a second step:** **Admin → Users & access** lists the accounts that have none, to put right before requiring it.
- **Password reset links** made by an admin, and **Forgot password?** by email (the page never reveals whether an account exists). They change the password only, never the second step.
- Profile pictures, cropped round in the browser. They are also shown in the Nextcloud apps.
- An email address per person.
- **Account end date:** after it, the person can't log in and their apps and links stop; their files stay.
- **Web app, apps or both,** chosen per person by admins.

### People, groups and access

- Roles: admin and user. **Groups** (such as "Family") have members, access and default limits.
- **Access per disk or per folder:** none, read, or read & write, for a person or a group. A folder's setting covers everything inside it until a folder inside says otherwise.
- People see only what they can open, and the way to it.
- Copying, moving, renaming, zipping, extracting, uploading, sharing and deleting all check everything inside a folder. A closed folder can't be reached around.
- **Who can use this folder:** shows who has access to a folder and why, and what to change.
- **Home folders** (`BROWSY_HOMES`): a private **My files** for each person, made at first login.
- **Spaces** (`BROWSY_SPACES`): top-level folders for a family or a project, made by admins. Renaming one keeps its access and links; a deleted space is kept for 30 days.
- **Top level as in Nextcloud:** My files, the disks and spaces you can open, and the folders shared with you.
- **Limits per person or as group defaults:**
  - space, counting trash, old versions and what others add to your shared folders
  - largest file
  - download and upload speed
  - sharing with people on or off
  - share links on or off
  - links must have a password
  - a maximum link lifetime

### Browsing and file management

- Disks with free space, breadcrumbs, sort by name, date or size, a filter box, list and grid views, and smooth scrolling through thousands of files.
- Folder sizes in the list, kept current from the index.
- **Upload** files or whole folders (drag and drop on desktop) in resumable 8 MB chunks.
- **Download** files, or folders as a zip.
- New folder, new text file, rename, duplicate, and copy or move within and between disks:
  - when a name exists, you choose keep both, replace or skip
  - moves between disks are checked with a hash before the original is deleted
- **Trash** on each disk: undo right after deleting, restore later, or delete for good. Admins can have old items deleted automatically.
- **One bar at the bottom** for what goes on: what plays, uploads and copies, timers, what you selected and what to do with it, and messages with **Undo**.
- **Keyboard:** arrows, Home and End to move, Shift+arrows and Space to select, Enter to open, Shift+F10 for the menu, F2 to rename, Delete, Backspace for the folder above, Ctrl+A and `/` to search.
- **File versions:** when a save replaces a file, the old one is kept for 30 days (the last 20). Open, download, restore or compare them. Versions are hard links, so they take no space until the file changes.
- **Properties:** size, folder size and an on-demand SHA-256.
- **Archives:** look inside zip, tar, tar.gz/bz2/xz/zst, .gz and others; preview or download one file; extract all or a selection; compress into zip or tar.gz.
- **Favorites, recent files, Shared with me** on the home page and in the sidebar.
- **On a phone**, a bar with Home, Files, Books, Music and Movies; search at the top of every page, and Trash, Activity, Shares, Calendar, Tasks, Contacts and Account behind your picture.
- **Tags and colours:** your own tags and one of seven colours on any file or folder, one at a time or several at once. Only you see yours.
- **Smart folders:** save any search, with its filters, in the sidebar.
- **Live progress** for uploads and copy or move jobs, with cancel. Failed uploads can be tried again, one by one or all at once.
- Keyboard: Ctrl/Cmd and Shift-click, Ctrl+A, Delete, F2, Backspace, Esc and `/` for search. Long-press selects on phones.
- **Share into Browsy:** on Android (and Chrome on Windows), Browsy is in other apps' Share menu. Pick a folder, then Save.

### Search

- One box across every disk you can open, as you type. Each word matches the start of a word, and accents are ignored.
- Filters:
  - type, disk and size
  - a year, or between two dates
  - tag and colour (`tag:x`, `#x`, `label:red`, `tag:"with spaces"`)

  Sort by relevance, newest, oldest, largest or name.
- **Contents:** the text inside text files, PDFs, Office documents, recipes, contacts and calendars, read in the background (`BROWSY_CONTENT_SEARCH`).
- The index follows changes made outside Browsy (Samba, rsync, a shell) within seconds, and open browsers show them without a refresh. Every disk is rescanned daily.

### Previews and viewers

- **Images:** thumbnails and previews, including HEIC, TIFF and camera RAW; swipe or use the arrow keys between files.
- **Photo details:**
  - date
  - camera and lens
  - exposure
  - size in pixels
  - caption
  - author and copyright
  - location, with links to OpenStreetMap and Google Maps
- **Photos by date:** grouped into events and days. **Photos on a map**, drawn without fetching anything from map sites.
- **Similar images:** resized, re-saved or lightly edited copies, at three levels of strictness. Those you choose go to the trash in the background.
- **Video:**
  - seeking
  - subtitles next to the file (`.srt`, `.vtt`, `.ass`)
  - chapters
  - frames on hover in the grid
  - carry on where you stopped
- **Music:**
  - cover, tags and lyrics (synced `.lrc` too)
  - a folder plays as a playlist, with shuffle and repeat
  - goes on playing on other pages, in the bar at the bottom: queue, lyrics, volume, sleep timer
  - songs that blend into each other, the same volume for all (ReplayGain), a ten-band equaliser with presets and your own, and five moving pictures of the sound (not on iPhone and iPad)
  - on a poor connection: the next songs of Music loaded ahead (as many as you choose), a wait instead of stutters, going on where it broke off, what is loaded shown, and a list of the interruptions
  - full screen with large synced lyrics, in the colours of the cover
  - a small player in its own window, over the others in Chrome and Edge, with moving pictures or only the cover; a notification with each new song; keys for everything
  - next up: put in order by dragging, saved as a playlist
  - on another device: songs of Music go on, from the same second, on any computer, phone or tablet of yours with Browsy open, and you control them from here
  - on the TV: the same, with Jellyfin's app for Android TV open
  - lock-screen and media keys
  - audio quality details
- **Audiobooks** (`.m4b`): chapters, speed from 0.75× to 2×, a sleep timer, and carry on where you stopped.
- **PDF** viewer.
- **Office** (Word, Excel, PowerPoint, OpenDocument): a readable, simplified preview. Viewing only, no editing.
- **E-books (EPUB):** a reader that scrolls or turns pages, with contents, your choice of colours, letters, size and spacing, remembering your place.
- **Comics (.cbz):** two pages, fit width, right to left, remembering your page.
- **Full screen** for books, comics and PDFs: only the page, with the buttons a tap away.
- **CSV and TSV** as sortable, filterable tables.
- **Text and code** in colour for more than 50 languages, with line numbers and search; logs and diffs are coloured too.
- **Fonts:** samples, every character, and the font's details.
- **Contacts** (`.vcf`) as a list, which can go into yours; **calendars** (`.ics`) as an agenda.
- **GPS tracks** (`.gpx`, `.kml`, `.geojson`): distance, time, speed, climb and a height chart.
- **Patches and diffs**, and **Jupyter notebooks** (shown only; nothing runs).
- **3D models** (`.stl`, `.obj`, `.ply`, `.gltf`, `.glb`, `.3mf`): turn, zoom, measure, wireframe and animations.
- **Markdown** preview.

### Editing and tools

- **Text, code and Markdown editor:**
  - search and replace
  - **Format** for JavaScript, TypeScript, JSON, CSS, HTML, YAML, Markdown, GraphQL and more
  - a formatting toolbar and side-by-side preview for Markdown
  - Ctrl+S to save
- **Live editing together:** several people edit one text file at once, with cursors and names. It saves on its own and keeps versions.
- **Edit links:** someone with only a link can edit a text file as a named guest.
- **Linked notes:**
  - `[[Note]]` links, also to a note in a folder, at a heading or with other words
  - backlinks under each note
  - Ctrl+K to find a note
  - note names offered as you type
  - missing notes created with a tap
- **PDF tools in the browser:** merge, split, turn, remove and reorder pages, and fill in forms (optionally flattened). Pages move by dragging or by number. The result is always a new file.
- **Compare:**
  - two folders, with copy-what's-missing and update-the-older-side
  - two text files, as a line diff
  - two images, side by side or with a slider
  - any two files: the first differing byte
  - two versions of a file
- **Duplicates:** the same content on any disks (size, partial hash, then SHA-256). Keep copies by hand or by a rule; Browsy never lets the last copy go. After one scan, new and changed files are checked by themselves. Copies go to the trash in the background, however many.
- **Recipes (Cooklang `.cook`):**
  - servings, units and a shopping list
  - timers that keep running (and ring) anywhere in Browsy, and cook mode
  - ticked ingredients and steps stay until the tab closes
  - print
  - a library of recipe cards
  - import from a link
  - baker's percentages
  - a meal plan with one shopping list for the week
  - a pantry
  - a schedule with reminders
  - a recipe editor with insert buttons

### Calendar

- Calendars belong to each person; everyone starts with one, and can make up to 50.
- **Calendar page:** month (dots on phones), week and day views with the hours down the side (events at the same time side by side, a line for now; click an empty hour to add an event there), and a list of the month; calendars shown or hidden with a tick, each with its colour.
- **Events:** title, all day or with times, repeats (every day, week, month or year, every N, until a day), place and notes. Times are kept in your time zone, so summer time is right. A repeat set in another app that the form can't show is kept as it is.
- **Reminders:** one or more for each event, kept in the event so that phones and calendar apps ring too. **Remind me on this device** tells you of events, tasks and birthdays also with Browsy closed, in the browsers and phones where you tick it; in a browser that can't, while Browsy is open.
- **Birthdays** of your contacts, in a calendar of their own that can be hidden.
- **Drag to move** an event to another day (month) or day and hour (week and day), with Undo; on touch screens after a short press.
- **Repeats:** change or delete one repeat of an event, or all of them. Rules made in other apps (the last Friday, every second week) and other time zones show on the right days.
- **Sharing:** with people and groups, to see or to change; they see it in Browsy and in their calendar apps. Follows the account's "share with people" limit.
- **Subscription link:** a secret, read-only `.ics` address for any calendar app (Outlook, Google Calendar), that can be replaced or turned off. Follows the "share links" limit.
- **Connect your apps:** the page gives the server address and username, makes an app password, and says what to tap on each kind of device.
- Light on the server: calendars are rows in Browsy's database. It works in the background only for reminders, and only for devices that asked for them.

### Tasks

- **Lists** of things to do and to buy. Each is a calendar that holds tasks, so it syncs and is shared as calendars are.
- **Tasks page:** write and press Enter to add one, or paste several lines. What is late comes first, then today, the next days and the rest. What is done goes to the end, and can be taken out.
- **Each task:** a day and time, a repeat, a priority, notes and reminders. A task that repeats goes to its next day when you tick it.
- **From a recipe or a meal plan:** **To a list** puts what you don't have yet in a list, and nothing twice.
- **In apps:** Reminders on iPhone, iPad and Mac, Tasks.org and jtx Board on Android (with DAVx⁵), eM Client and Thunderbird.

### Contacts

- **Contacts page:** search by name, number, company or place; names, numbers, addresses, links, birthday, notes, groups and a picture.
- **Nothing is lost:** what other apps write in a contact, and Browsy doesn't show, stays when you edit it.
- **Address books:** everyone starts with one, and can make up to 50. Share them with people and groups, to see or to change.
- **Groups:** the same as in the apps, also those of an iPhone.
- **Files:** bring contacts from a `.vcf` file (also old ones, 2.1), and save one or all.
- **The same person twice:** Browsy shows who seems to be there more than once. Merging keeps what all of them have, and only happens when you say so.

### Books (optional module)

Off by default; `BROWSY_MODULES: books` turns it on ([modules.md](modules.md)).

- A library of the e-books (EPUB, AZW3, MOBI, PDF), comics (CBZ, CBR) and audiobooks (M4B, and folders of MP3s) in the folders an admin chooses. The files stay where they are.
- Title, authors, series, year, publisher, language, ISBN and description from the files (or Calibre's `metadata.opf`), corrected by hand or found online for everyone.
- Details missing in many books looked up at once, in the background: leave the page, and what is found waits for you. They can be written next to each book (`.opf`) or inside the EPUBs, with the old file kept as a version.
- Duplicates side by side: identical files, other editions, and an e-book and audiobook to join. What you don't keep goes to the trash, for all identical files in one go if you like.
- A folder to drop new books in, and files put in order by a pattern (author, series, number), always listed before anything moves.
- Your place in each book, PDF, comic and audiobook, kept on the server for all your devices. Browsy's first page starts with what you are reading or listening to, and shows the newest books.
- Details and covers from Open Library and Google Books, by title, author or ISBN, when you ask for them, set beside the book so you take only the fields you want. Admins can add Goodreads, Apple Books and Audible. Corrected details go into the EPUBs that e-readers download.
- Covers in a grid; by author and series; search by title, author, series or ISBN; filter by format; sort.
- In e-books: passages highlighted in four colours, with notes, all kept as a text file when you want; search in the whole book; and about how long is left to read of the chapter and the book.
- E-books read aloud with the voices of the device, following the text.
- A page with each person's year of reading: books finished, time, days in a row and a goal.
- Bookmarks with notes in e-books, PDFs, comics and audiobooks, each person's own. The meaning of a word you select, from Wiktionary, in English or Portuguese.
- An audiobook that is a folder of MP3s plays as one recording, each file a chapter. Audiobooks go on in the bar as you move about, with 30 seconds back and on, and the time left.
- Books to read, being read and read, with stars from 1 to 5, each person's own.
- In a series: the next book to read, how many you have read, and the numbers that are missing.
- An e-book and its audiobook are one book, to read, listen to or download.
- Everyone sees only the books they can open, and has shelves of their own. Admins can make shelves for everyone.
- E-books and PDFs sent to a Kindle by e-mail, with one button.
- AZW3 and MOBI books (not copy-protected) open in Browsy's reader, and download as EPUBs on e-readers.
- E-readers with a browser, such as Kobo: connected with a code, they list the books to download, converted to Kobo's format (KEPUB).
- A Kobo's own Sync button brings the books of the shelves you choose, each shelf a collection, and your place in a book goes both ways. The Kobo shop goes on working.
- An OPDS catalog for KOReader and other reading apps.
- E-readers and reading apps get a password that opens only the books, and can be revoked.
- Books keep their shelves and corrected details when their files are moved or renamed, also outside Browsy.

### Music (optional module)

Off by default; `BROWSY_MODULES: music` turns it on ([modules.md](modules.md)).

- A library of the songs (MP3, FLAC, M4A, AAC, OGG, Opus, WAV) in the folders an admin chooses. The files are never changed or moved.
- Details, covers and lyrics put right by hand, or found on MusicBrainz, the Cover Art Archive, Deezer and LRCLIB, beside what you have. For a song, an album or several songs; kept in Browsy, not in the files (lyrics in a file beside the song).
- **Tidy up:** what has no cover, year, genre or lyrics, albums in pieces, and names written in two ways. Covers, years, genres and lyrics can be looked up for all at once, in the background: leave the page, and what is found waits for you.
- **Save inside the files** (admins): corrections and covers written in the MP3, FLAC and M4A themselves. The sound and the other tags stay the same, and the old file is kept as a version.
- **Songs you have twice** (admins): an MP3 beside a FLAC, or a song on two albums. What people had in the one that goes passes to the one that stays. The best of each can be kept in one go, in the background.
- By album, artist, song and genre; search; newest, played lately and most played; favourites.
- Filters by decade, genre, BPM, quality, and played or never played, for albums and songs.
- An artist's page: what you play most, albums, singles, compilations, albums of others they are on, and similar artists you have. With a biography and a photo from Wikipedia, if an admin turns it on.
- All a song's file says: every tag, the pictures inside, format, quality and place.
- **Shuffle all**, or an album, an artist, a genre or a playlist.
- Playlists, each person's own or shown to everyone.
- Smart playlists, which choose their songs by genre, year, BPM, quality, favourites, stars and when they were last heard, and keep themselves up to date in music apps too.
- Radio: songs that go with a song, an album or an artist, for as long as you listen, without asking the internet.
- A server for Subsonic and OpenSubsonic apps, with stars, ratings, play counts, playlists, lyrics, similar songs and smaller streams (MP3, Opus or AAC).
- What plays, and where in the song, kept on the server for all your devices.
- Albums, playlists and songs kept on the device, as MP3 at 192 kbps or as they are, to hear without a connection. Plays and favourites are sent later.
- Links to a song, an album, an artist or a playlist, for people without an account to listen and download. Made in Browsy or in a music app.
- Apps get a password that opens only the music, and can be revoked.
- What each person plays now, what they played and when, and what they played most, shown to others only if they choose so. A page adds up each year. Sent to ListenBrainz with their token, with favourites if they want, and the playlists it makes for them come here.
- Plays, favourites, ratings and playlists brought from Navidrome or another Subsonic server, and playlists from Spotify by file, seen before they are saved.
- The wave of the song along the player's bar, which can be turned off.
- Everyone hears only the songs they can open, and can leave folders out of their own library.
- Changes by taggers and downloaders show within seconds on local disks. A song that is moved, renamed or replaced keeps its favourites, plays and playlists.

### Movies (optional module)

Off by default; `BROWSY_MODULES: movies` turns it on ([modules.md](modules.md#movies)).

- The films and series in the folders an admin chooses, in the browser and in Jellyfin's apps: for Android TV, Swiftfin (iPhone, iPad, Apple TV), and the ones for Windows, Android and iPhone, which show Browsy's own pages. They can keep a Jellyfin server beside it.
- A player with sound tracks, subtitles, speed, going on where you were, and the next episode by itself.
- Titles, stories and posters from the files beside them, and, if an admin gives a free key, what is missing from The Movie Database (TMDB), in your language.
- Each person has their own list, favourites and what they have seen, and sees only what they can open in Files. What they had in a Jellyfin can come along.
- A page for each film and series with cast and makers, trailer, collection, sound and subtitles; a page for each person with what is here of theirs; missing and coming episodes of a series; **To watch**.
- Films and episodes kept on a device, to watch without a connection.
- What to watch tonight, by the time there is and the mood, and films like the ones you liked.
- Subtitles from a file or from OpenSubtitles, added beside the film.
- Your own stars, the days you watched each film, and your year added up. To and from Trakt, and Letterboxd by file.
- Links to a film or a series, for people without an account.
- Names and folders put in order after a pattern, with every move shown first.
- The episodes of the series you follow in the calendar, in one that can be turned off.
- Notices of new episodes and films, and of series that are renewed or end, on the devices each person chooses (also with Browsy closed) or by e-mail.
- **Tidy up** for admins: not found at TMDB, missing episodes, here more than once, without subtitles and more. **Make room** offers what was seen and nobody holds on to; **Lock** keeps something for good.
- Hours: an admin says when each person may watch. And accounts that have only Movies, and nothing else of Browsy.
- A TV is connected by typing the code it shows, or with a password that opens only the movies. Both can be revoked.
- The picture is never converted, so it stays light on a small server: a device that can't play a film says so.

### Sharing

- **Share with people and groups:** share a file or folder in My files to look at or to change.
  - It appears at their top level, where they can rename or hide it (for themselves only).
  - It works from the Nextcloud apps too.
- **Share links:**
  - read-only, for a file or folder
  - optional password and end date
  - visitors browse, preview and download (folders as zip)
  - a photo's location is hidden on the page (it stays in the file)
- **Request files (upload links):**
  - visitors send files without seeing the folder
  - nothing they send replaces anything
  - the uploader's name becomes a folder or a prefix
  - optional password, end date, largest file and total size
  - files count toward the owner's space
- **Shares page:**
  - every link and share you made
  - how often each was opened and downloaded
  - change a link's end date
  - optional email when a link is used (at most hourly)
- Links and shares stop working as soon as their owner loses access, their account ends, or sharing is turned off for them.

### Apps and devices

- **Nextcloud desktop app** (Windows, Mac, Linux):
  - login by browser approval
  - files on demand and offline folders
  - conflicted copies
  - limits respected
  - tested with the real client
- **Nextcloud phone apps** (Android, iPhone):
  - browse, with thumbnails
  - auto upload
  - Media, Recent and Favorites
  - share links and shares with people
  - Deleted files and Versions
- **Network drive (WebDAV)** at `/dav/` for Windows Explorer, the Mac Finder, the iPhone Files app and Linux:
  - same access as the web app
  - deletes go to the trash
  - uploads land only when complete
  - locks
- **Calendars (CalDAV)** at `/caldav/`, found by apps from the server's address alone (`/.well-known/caldav`):
  - iPhone, iPad and Mac Calendar, DAVx⁵ on Android, eM Client, Thunderbird; Outlook through a subscription link (read only) or the CalDav Synchronizer add-in
  - events and tasks, repeats, alarms and anything else apps store are kept as the app wrote them
  - quick sync (only what changed since the last sync)
  - tested with a real CalDAV client
- **Contacts (CardDAV)** at `/carddav/`, found by apps in the same way (`/.well-known/carddav`):
  - iPhone, iPad and Mac Contacts, DAVx⁵ on Android, eM Client, Thunderbird; Outlook and Google through a `.vcf` file
  - contacts are kept as the app wrote them, with quick sync
- **Sync API** for desktop sync apps: stable file IDs, a change feed with long polling, and version-checked uploads ([sync-api.md](sync-api.md)). Browsy's own sync apps are not built.

### AI agents

- **An AI agent can help with your library** ([how](agents.md)). An agent such as Claude comes in with a key each person makes in **Account**, over MCP, and sees only what they see. Off until an admin turns it on. Browsy has no AI of its own and sends nothing by itself.
- **Music where you want it:** ask the agent to play something on one of your devices with Browsy open, or to pause, skip or change the volume.
- **What to read next:** ask which numbers of a series are missing, what you read this year and how far you are from your goal. It puts books on your list, and asks the catalogues you chose before it suggests details.
- **Films on your TV:** ask it to choose something for tonight by length, genre, language or who is in it, to put it on your list, or to play it on the TV from where you stopped.
- **Files in order:** ask where something is or what fills the disk, have files tagged, and get suggestions for better names and folders.
- **Pictures, if you let it:** a few moments of a film, a small photo, a cover or the first pages of a book or document, so that it can tell what a file is without getting all of it. Off for each key until you turn it on.
- **Suggestions:** the agent suggests better details for songs and books, and one name for artists, genres, authors, series and publishers written in several ways. For films, it suggests which one a file is, and a better name or folder for it. Nothing changes until you accept it. You see what it says now, what it would say and why, and can listen to the song, or open the book or the film, first. Undo what you accepted.
- **What you highlighted in books:** let an agent read your highlights, bookmarks and notes, to find a passage in any book, bring together what you marked about a subject, or write a note on one. Off for every key until you tick it, apart from Books.
- **Photos by when they were taken:** ask for those of a summer or for the trips in a folder, and have them named, put in folders, tagged as an album or added to your favourites. Where they were taken is told only to an agent you let see pictures.
- **Calendar, tasks, contacts, notes and recipes, if you let it:** ask what you have next week, add events and tasks, tick tasks off, find someone's number, find who is in your contacts twice, find and write notes, or plan the week's meals from what is in the pantry. New things are there at once; changes to what you wrote are suggested. Off for each key until you turn them on.
- **Shares, disks and copies, if you let it:** ask which links are open and which are worth closing. An admin can also ask how the disks are, how fast they fill, and whether the copies went well. It only looks.
- **Everything at once:** ask for a name or a title and it looks in files, music, books and films together, or ask what is new and what you used last.
- **Playlists, shelves, tags, stars, favourites, what you read or saw, and what to read or watch** it changes at once.
- **It can't** delete or share anything, move a file by itself, or touch accounts and settings.

### Administration

- **Admin** tabs:
  - Users & access
  - Groups
  - Spaces
  - Scheduled copies
  - Indexing (with live updates and search inside files)
  - Alerts (ntfy, Telegram, email, thresholds)
  - Activity log
- **Activity log:** who did what and when. Filter by person, action, disk, date and path; export to CSV.
- **About** (for admins): the machine, Browsy's process, its storage, and records kept across restarts (fastest transfers, busiest second, highest memory, totals).
- **Network test** for everyone: latency, jitter, download and upload, with what both sides see. Results can be saved with a label; admins see everyone's.

### Security

- Strict Content-Security-Policy, HSTS, `__Host-` cookies over https, and CSRF checks.
- Visitor addresses are read only from trusted proxies. Who counts as "home" is decided carefully (`BROWSY_HOME_PROXIES`).
- Limits on what one visitor or person can make the server do: logins, uploads, archives, indexing, previews, WebDAV, searches and app logins.
- Safe XML and archive handling: no entity expansion, zip-bomb limits and path checks.
- The recipe import fetches only from the public internet, never from addresses on your own network.
- Five security reviews in December 2026, with a test for each finding ([Security](security.md)).

## Browsy and Nextcloud

Browsy aims at what people use Nextcloud for at home: files, photos from phones, sharing and sync. Of its groupware, Browsy has calendars, tasks and contacts only.

Key: ✅ yes · 🟡 partly or differently · ❌ no

| Feature | Browsy | Nextcloud | Notes |
| --- | --- | --- | --- |
| **Files and disks** |  |  |  |
| Web file manager | ✅ | ✅ |  |
| Serves existing disks and folders in place | ✅ | 🟡 | Nextcloud keeps files in its own data folder. Existing folders go in as external storage, which it rescans to find outside changes. Browsy follows them within seconds. |
| Mount and unmount USB disks, SMART disk health | ✅ | ❌ | In Browsy through a small helper on the server. |
| Trash and versions | ✅ | ✅ |  |
| Duplicates, map of what fills a disk | ✅ | 🟡 | In Nextcloud through community apps. |
| Compare two folders | ✅ | ❌ |  |
| Scheduled copies between disks | ✅ | ❌ | Nextcloud has a separate backup app for the whole server. |
| Zip files: look inside, extract, compress | ✅ | 🟡 | In Nextcloud through apps. |
| Space limits per person | ✅ | ✅ |  |
| Speed limits per person | ✅ | ❌ |  |
| S3, FTP or cloud storage | 🟡 | ✅ | Browsy serves only what you mount into the container. |
| **Apps and sync** |  |  |  |
| Desktop sync with files on demand | ✅ | ✅ | Browsy uses the Nextcloud desktop app. |
| Phone apps, photo backup | ✅ | ✅ | Browsy uses the Nextcloud phone apps. |
| Network drive (WebDAV) | ✅ | ✅ |  |
| Notifications and activity in the apps | ❌ | ✅ |  |
| **Sharing** |  |  |  |
| Links with a password and end date | ✅ | ✅ |  |
| Links for others to send you files | ✅ | ✅ |  |
| Share with people and groups | ✅ | ✅ |  |
| Different access for a folder inside a shared one | ✅ | 🟡 | In Nextcloud through the Team folders app and its advanced permissions. |
| Share with people on other servers | ❌ | ✅ |  |
| Comments on files | ❌ | ✅ |  |
| **Finding and viewing** |  |  |  |
| Search by name | ✅ | ✅ |  |
| Search inside files | ✅ | 🟡 | Nextcloud needs extra apps and a search server such as Elasticsearch. |
| Tags and favourites | ✅ | ✅ | Browsy's tags are yours alone; Nextcloud's are shared. |
| Photos by date and on a map | ✅ | ✅ | In Nextcloud with Photos or Memories. |
| Faces and objects in photos | ❌ | 🟡 | In Nextcloud with the Recognize app. |
| Video | 🟡 | 🟡 | Both play what your browser can play. |
| 3D models, GPS tracks | ✅ | 🟡 | Some in Nextcloud, through apps. |
| **Books and music** |  |  |  |
| Read e-books and comics in the browser | ✅ | 🟡 | In Nextcloud through apps such as EPUB Viewer. |
| Book library with covers, series and shelves | ✅ | 🟡 | Browsy's Books module, off until you turn it on. In Nextcloud through apps such as Library or E-Book Reader. |
| Audiobooks that go on where you stopped | ✅ | 🟡 | In Nextcloud through apps such as AudioCheck. |
| Catalog for reading apps (OPDS) | ✅ | 🟡 | In Nextcloud through the OPDS+ app. |
| Books that arrive with a Kobo's own Sync button | ✅ | ❌ | Your place in a book goes both ways. For Nextcloud there are tools to install on the Kobo itself, such as KoboCloud. |
| Send a book to a Kindle with one button | ✅ | ❌ | By e-mail. |
| Music library with playlists | ✅ | 🟡 | Browsy's Music module, off until you turn it on. In Nextcloud through the Music app. |
| Music in Subsonic apps | ✅ | 🟡 | In Nextcloud through the Music app. |
| Podcasts and internet radio | ❌ | 🟡 | In Nextcloud through the Music app. |
| **Documents and planning** |  |  |  |
| Edit text and Markdown together | ✅ | ✅ |  |
| Edit Word, Excel and PowerPoint files | ❌ | ✅ | Browsy shows them. Nextcloud edits them with Collabora or OnlyOffice. |
| Merge and split PDFs, fill in forms | ✅ | 🟡 | Nextcloud can fill in forms through an office app. |
| Linked notes | ✅ | 🟡 | In Nextcloud with Notes or Collectives. |
| Recipes | ✅ | 🟡 | In Nextcloud with Cookbook, in a different format. |
| Calendars that sync | ✅ | ✅ | Browsy's is simpler: no invitations, free/busy or room booking. |
| Contacts that sync | ✅ | ✅ |  |
| Lists of tasks that sync | ✅ | 🟡 | In Nextcloud with Tasks. |
| Chat, video calls, mail, boards, forms, polls | ❌ | ✅ |  |
| **Accounts and security** |  |  |  |
| Two-step login, passkeys | ✅ | ✅ |  |
| Two-step login only from outside home | ✅ | ❌ |  |
| Login with LDAP, SAML or OpenID Connect | ❌ | ✅ |  |
| Encrypted files on the server, end-to-end encryption | ❌ | ✅ | With Browsy, encrypt the disk itself (LUKS). |
| Activity log for admins | ✅ | ✅ |  |
| Antivirus, workflow rules | ❌ | ✅ |  |
| **Running it** |  |  |  |
| Containers to run | 1 | 3 or more | Nextcloud: the app, a database, Redis, and cron for background jobs. |
| Licence | Open source (AGPL) | Open source (AGPL) |  |
| App store, plugins | ❌ | ✅ | Browsy has a few optional parts built in: Books, Music and Movies. |
| Languages | English, Portuguese | Many |  |
| Your own logo and colours | ❌ | ✅ |  |
| Several servers working as one | ❌ | ✅ |  |

The Nextcloud column was checked against its documentation and app store by web search on 15 December 2026, and for books and music in the app store on 26 December 2026, not on a running server; "no" means we found neither a built-in feature nor a maintained app.

## What Browsy doesn't do

Know these before you install it.

- **Little groupware:** calendars, tasks and contacts sync, but there's no chat, video calls, mail, or forms. Calendar invitations aren't sent by email.
- **No office editing:** Word, Excel and PowerPoint files are previewed, not edited.
- **No encryption at rest:** files are stored as they are on your disks. Use disk encryption (LUKS, BitLocker) if you need it.
- **No single sign-on:** no LDAP, Active Directory, SAML or OpenID Connect. Accounts are Browsy's own.
- **No federation:** you can't share with people on another server; use a share link.
- **No own sync or phone apps:** Browsy uses the Nextcloud apps, and the Nextcloud apps' notifications and activity screens stay empty.
- **No sharing into Browsy on iPhone:** iPhones don't offer this to web apps; use the Nextcloud app or the Files app there.
- **No video transcoding:** a video plays if the browser can play it.
- **No face or object recognition** in photos.
- **No comments on files.**
- **No cloud or remote storage connectors** (S3, Google Drive, FTP): mount them into the container yourself.
- **Two languages,** English and Portuguese ([more can be added](languages.md)). Emails, alerts and these pages are in English.
- **No branding options:** nine colour themes (one light), but not your own logo or colours.
- **No plugins to install.** Optional parts ([modules](modules.md)) come with Browsy and are turned on in the compose file.
- **Not for many servers:** one container, one SQLite database.
