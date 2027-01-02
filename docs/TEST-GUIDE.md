# Browsy test guide

Steps to try every feature by hand, before a release or before going public. Each step says what to do and what you should see. Tick the box when it works; when it doesn't, note the step number, what you saw, and the browser or app.

The list of features is in [FEATURES.md](FEATURES.md). Keep the two in step: a new feature gets a test here.

Last checked against version 1.13.1 (December 2026).

## 0. Set up a test install

Never test on the real install with family files. Use a separate test install.

- [ ] **0.1 Test install.** Install from [install.md](install.md) on a spare machine or a second compose project, on another port and data folder.
  - Set `BROWSY_HOMES: homes` and `BROWSY_SPACES: spaces`.
  - Mount two test disks or folders, `media` and `backup`.
- [ ] **0.2 Test files.** Run `scripts/test-photos.sh` to fill `media` with photos. Also add at least one of each:
  - a video (with an `.srt` next to it), a song with tags, an `.m4b`
  - a PDF and a PDF form
  - `.docx`, `.xlsx`, `.pptx`, `.epub`, `.cbz`
  - `.csv`, `.ttf`, `.vcf`, `.ics`, `.gpx`, `.stl`, `.ipynb`, `.patch`, `.cook`
  - a zip and a `.tar.gz`
  - two copies of one photo, and a folder of Markdown notes
- [ ] **0.3 Devices.** Have ready:
  - a desktop browser (Chrome and Firefox; Safari if you can)
  - an Android phone and an iPhone with the Nextcloud app
  - a computer with the Nextcloud desktop app
  - a phone on mobile data (for "outside" tests)
- [ ] **0.4 Accounts made in section 2:**
  - `admin`
  - `ana` (a user)
  - `kid` (a user in group `Family`)
  - `apponly` (apps only)

## 1. Install and first visit

- [ ] **1.1 Health.** `docker ps` shows Browsy as `healthy` within a minute.
- [ ] **1.2 Setup code.** Open Browsy. Setup asks for a code. `docker logs browsy 2>&1 | grep "setup code"` shows it.
- [ ] **1.3 Wrong code.** A wrong code is refused. Many wrong codes are slowed down, but the right code still works afterwards.
- [ ] **1.4 Create the admin.** Enter the right code and create the admin. It asks you to tick that backups are up to you: without the tick it doesn't go on. You land on the home page, and are not asked again. The activity log has it.
- [ ] **1.4b Not a backup, after an update.** An admin from before 1.37.0 is asked once, in a window. **Later** closes it until Browsy is opened again; after **Continue** it stays away, on every device. Someone who isn't an admin sees one line on the first page instead, until they close it.
- [ ] **1.5 Setup closed.** Opening `/setup` again just says Browsy is set up.
- [ ] **1.6 Install as an app.** Install Browsy as an app from the browser and from a phone's home screen. The icon looks right and the app opens without the browser bar.
- [ ] **1.7 About.** **About** shows the version, commit and build date; as admin, also the machine and records. **What's new** shows the changelog.
- [ ] **1.8 Restart.** `docker restart browsy`. You are still logged in, and nothing is lost.

## 2. Accounts and logins

- [ ] **2.1 Add a person.** In **Admin → Users & access**, add `ana` with a password. Log in as ana in a private window.
- [ ] **2.2 Invite link.** Add `kid` with an **invite link**: copy it, show the QR code, and email it if email is set up.
  - Open it, and choose **Start**. Choose a password, add a passkey or an authenticator app, and save the recovery codes. You end up logged in.
  - Stop halfway and open the link again: it starts over.
  - The link doesn't work a second time.
  - With `BROWSY_REQUIRE_2FA: outside`, do it from the phone on mobile data. There is no **Not now** for the second step.
  - The admin sees when and from where under **Users & access**, and gets an alert if alerts are set up.
- [ ] **2.2b Lost phone.** Log in with a recovery code; it works once. Then make an **activation link** for the account: after it is used, the old passkey, codes and logins no longer work.
- [ ] **2.3 Reset link.** An admin makes a **password reset link** for ana. Ana's old password still works until she uses it; using it logs her out elsewhere.
- [ ] **2.4 Forgot password.** With email and `BROWSY_SHARE_URL` set: **Forgot password?** on the login page emails a link that works for an hour.
  - An unknown username gets the same answer.
- [ ] **2.5 Wrong passwords.** Several wrong passwords for ana slow her logins down. The right password from your own browser still works.
- [ ] **2.6 Authenticator.** In **Account**, add an authenticator app. With a password manager that keeps the codes (Bitwarden), its extension fills or pastes the code too.
  - Log out and log in: the code is asked.
  - The same code doesn't work twice.
- [ ] **2.7 Passkey** (over https). Add a passkey and log in with it, with no password.
- [ ] **2.8 Confirm it's you.** More than 10 minutes after logging in, adding a passkey or app password asks for the password again.
- [ ] **2.9 Logged-in browsers.** **Account** lists where you're logged in.
  - Log out another browser: it is logged out at its next click.
  - **Log out all others** does the same for every other browser.
- [ ] **2.10 Profile picture.** Choose one, drag and zoom it, and save. It shows in the menu, on shares and in the Nextcloud app. An admin can change or remove anyone's.
- [ ] **2.11 Email.** Set an email address in Account; an admin can also set it.
- [ ] **2.12 Account end date.** Give ana an end date in the past.
  - She can't log in, her app passwords and share links stop, and her files stay.
  - Move the date forward: everything works again.
- [ ] **2.13 Web app, apps or both.** Set `apponly` to **Apps only**.
  - In the browser they can only manage their account and approve an app login.
  - The Nextcloud app works.
- [ ] **2.14 Two-step login from outside.** Set `BROWSY_REQUIRE_2FA: outside`. From the phone on mobile data, a password alone is refused; with a code or passkey it works.
  - From home, a password alone works.
  - The **Activity log** shows `"outside":true` for the phone, with its public address.
- [ ] **2.15 Logout.** Log out; the back button doesn't show your files.

## 3. People, groups and access

- [ ] **3.1 Group.** In **Admin → Groups**, make `Family` and add kid. Give Family **read & write** on `media/Family`.
- [ ] **3.2 Closed folder.** Give kid **no access** on `media/Family/Finance`. As kid:
  - Family is there; Finance is not listed.
  - Typing its address gives an error.
- [ ] **3.3 Read only.** Give ana **read** on `media/Photos`. As ana:
  - She can open and download.
  - Upload, rename, delete and new folder are refused (also over WebDAV, step 10).
- [ ] **3.4 Only the way in.** As ana, only `Photos` shows in `media`, not its other folders.
- [ ] **3.5 Can't get around it.** As kid, try to reach Finance by each of these; each is refused:
  - copy, move, rename, zip or delete `Family`
  - share it (not allowed outside My files anyway)
  - extract an archive into Finance
  - upload a folder into it
- [ ] **3.6 Who can use this folder.** As admin, open it on `Family/Finance`: it shows kid has no access, and why.
- [ ] **3.7 My files.** Each person has **My files**, made at first login. Others don't see it.
- [ ] **3.8 Admins and home folders.** The folder with everyone's homes is hidden from admins until **Account → Show the folder with everyone's home folders** is on.
- [ ] **3.9 Spaces.** In **Admin → Spaces**, make `Projects`. It appears beside the disks.
  - Give access to it like a folder.
  - Rename it: access and links stay.
  - Delete it: it is kept for 30 days.
- [ ] **3.10 Limits.** Set ana's space to 100 MB and largest file to 20 MB. Uploading past either is refused with a clear message. Ana's home page shows the space used.
- [ ] **3.11 Speed limits.** Set ana's download speed to 1 MB/s. A large download runs at about that.
- [ ] **3.12 Sharing switches.** Turn ana's share links off: her links stop, and she can't make new ones. Turn them back on.
- [ ] **3.13 Link rules.** Turn on "links must have a password" and a maximum of 7 days. Ana can't make a link without a password or longer than 7 days, in the web app or the Nextcloud app.
- [ ] **3.14 Group defaults.** Set a limit on Family. Kid gets it. A limit set on kid wins over the group's.

## 4. Browsing and file management

- [ ] **4.1 Folders.** Open a folder with thousands of files: it scrolls smoothly.
  - Sort by name, date and size, and use the filter box.
  - Switch between list and grid.
- [ ] **4.2 Folder sizes.** Folders show their sizes after the first scan, and update within seconds of a change.
- [ ] **4.3 Upload files.** Upload several files with the button and by drag and drop. The bar at the bottom shows how far they are; press it for **Activity**.
- [ ] **4.4 Upload a folder.** Upload a whole folder; its structure is kept.
- [ ] **4.5 Resume.** Upload a 1 GB file, turn wifi off for 30 seconds, and turn it back on. The upload carries on and the file is complete (compare SHA-256 in **Properties**).
- [ ] **4.6 Same name.** Upload or copy a file whose name exists: **Keep both**, **Replace** and **Skip** each do what they say.
- [ ] **4.7 Downloads.** Download a file, and a folder as zip. The zip opens.
- [ ] **4.8 Everyday actions.** New folder, new text file, rename (F2), duplicate and delete (the Delete key) all work.
- [ ] **4.9 Copy and move within a disk.** Both work, with progress and cancel.
- [ ] **4.10 Move between disks.** Move a folder from `media` to `backup`. It arrives whole before the original is removed.
- [ ] **4.11 Trash.**
  - Deleted items are in **Trash**.
  - **Undo** in the message after deleting puts the item back.
  - Restore one: it is back where it was.
  - Delete one for good, then empty the trash.
  - As an admin, set **Empty by itself** to 7 days: it asks first, and newly deleted files stay. Set it back to **never**.
- [ ] **4.12 Versions.**
  - Edit a text file three times; **Versions…** lists the old ones.
  - Open, download and restore one; the current file becomes a version too.
  - **Compare** two versions.
- [ ] **4.13 Properties.** Shows the size, folder size and a SHA-256 on request.
- [ ] **4.14 Archives.**
  - Open a zip and a `.tar.gz`, preview one file inside, and download one.
  - Extract all, and extract a selection.
  - Compress a selection into zip and into tar.gz.
- [ ] **4.15 Favorites and recent.**
  - Star a folder: it shows in the sidebar and on the home page.
  - Recent files list what you opened, uploaded or edited; clear them.
- [ ] **4.16 Tags and colours.** Tag a file `holidays` and colour it red. Tag several files at once. Ana doesn't see your tags.
- [ ] **4.17 Keyboard and touch.**
  - With the arrows, Shift+arrows, Space and Enter alone, select three files and open a folder, in the list and the grid.
  - Ctrl/Cmd-click and Shift-click select, and so do Ctrl+A, Delete, F2, Backspace (up) and Esc.
  - On a phone, long-press selects.
- [ ] **4.18 Share into Browsy.** On Android, share a photo from the gallery to Browsy. **Save to Browsy** opens; pick a folder and save. The folder is remembered.

## 5. Search

- [ ] **5.1 Search box.** Press `/` and type part of a name: results appear as you type.
- [ ] **5.2 Accents and word starts.** `relatorio 2023` finds `Relatório_2023.pdf`.
- [ ] **5.3 Filters.** Try type, disk, size, a year, between two dates, tag and colour. Sort by newest, oldest, largest and name.
- [ ] **5.4 Tags.** `tag:holidays`, `#holidays`, `label:red` and `tag:"summer trip"` each find the tagged files.
- [ ] **5.5 Contents.** Turn on search inside files in **Admin → Indexing**. Search **Contents** for a word that is only inside a PDF and a `.docx`: both are found.
- [ ] **5.6 Outside changes.** Make a file on the disk from a shell or Samba: search finds it within seconds, and a browser with that folder open shows it without a refresh.
- [ ] **5.7 Smart folders.** **Save search** shows it in the sidebar, and it lists new matches.
- [ ] **5.8 Only what you can open.** As kid, search finds nothing inside `Family/Finance`.

## 6. Previews and viewers

Open each test file from section 0.2. Swipe or use the arrow keys to go to the next file.

- [ ] **6.1 Photos.** JPEG, HEIC, a camera RAW and a TIFF show, with thumbnails.
  - **Details** (ⓘ) shows the camera, exposure and location, with map links.
- [ ] **6.1b Two fingers.** On a phone, spread two fingers on a list, a menu and the first page: nothing gets larger. On a photo, a comic and a PDF only the picture or page does; one finger moves it, without going to the next one, and two fingers together make it small again. Two taps on a photo do the same. In an e-book, spread them on a picture: it opens by itself.
- [ ] **6.2 Photos by date.** Photos are grouped into events and days. **Map** shows markers; clicking one zooms in.
- [ ] **6.3 Similar images.** It finds a resized copy of a photo. Choose it and move it to the trash: it leaves the list.
- [ ] **6.4 Video.**
  - It plays and seeks, and the subtitles are in its menu.
  - Chapters show under the player.
  - In the grid, moving the mouse across a video shows frames.
  - A long video carries on where you stopped.
- [ ] **6.5 Music.**
  - Cover, tags and lyrics show, and synced `.lrc` lyrics follow the song.
  - The next song in the folder plays; shuffle and repeat work.
  - The phone's lock screen controls it.
  - Go to another page while it plays: it goes on, with a bar at the bottom. Pause, next and **×** work there; pressing the song opens the queue and the lyrics.
  - On a computer, **Sound** (in that view): blend songs over 4 seconds, and the next one starts as the first goes quiet. The equaliser and the moving pictures of the sound work.
  - On a computer, **Small player**: the window stays over the others in Chrome and Edge, goes on with the next song, and closes with Browsy. Its buttons on the cover change the moving picture, which goes on moving with Browsy's tab hidden, and leave only the cover, with play and pause under the mouse.
  - **Sound**, **Tell me when the song changes**: go to another window, and the next song shows a notification. None shows while you are in Browsy.
  - **Full screen** shows the words large. Drag a song in **Next up**: it plays in its new place.
- [ ] **6.6 Audiobook.** An `.m4b` shows its chapters. Speed and the sleep timer work.
- [ ] **6.7 PDF.** It opens and scrolls.
- [ ] **6.8 Office.** `.docx`, `.xlsx`, `.pptx` and an `.odt` show a readable preview.
- [ ] **6.9 E-book.** An EPUB opens with its contents. Theme and text size work, and it opens again at the page you left.
- [ ] **6.10 Comic.** A `.cbz` opens. Two pages, fit width and right to left work, and it remembers the page.
- [ ] **6.11 CSV.** It is a table: sort a column and filter the rows.
- [ ] **6.12 Code.** It shows in colour with line numbers, and Ctrl+F searches. A log shows errors in red.
- [ ] **6.13 Font, contacts, calendar, GPS track.** Each has its own view, with **Text** beside it.
- [ ] **6.14 Patch and notebook.** A patch shows its changes. A notebook shows its code and outputs; nothing runs.
- [ ] **6.15 3D model.** An STL turns, zooms and shows its size. Wireframe, Floor and Z up work.

## 7. Editing and tools

- [ ] **7.1 Editor.**
  - Edit a Markdown file with the toolbar and preview; Ctrl+S saves.
  - Search and replace work.
  - **Format** tidies a JSON file.
- [ ] **7.2 Changed elsewhere.** Change the file over WebDAV while it is open in a non-live editor: you are offered keep both, replace or reload.
- [ ] **7.3 Live editing.** Open one text file as admin and as ana (with write access) in two browsers.
  - Each sees the other's typing, cursor and name.
  - "Saved" appears.
  - Pull one browser's network: it shows Reconnecting… and catches up when back.
- [ ] **7.4 Edit link.** Share a text file with **Let them edit it**. In a private window, open the link, press **Edit** and type a name: you see "Name (guest)".
- [ ] **7.5 Notes.**
  - Type `[[` in a note: names are offered.
  - A link to a missing note is dimmer; tap it to create the note.
  - **Linked from** lists the notes that link here.
  - **Ctrl+K** finds a note.
- [ ] **7.6 PDF tools.**
  - Turn, remove and reorder pages.
  - Split a PDF, and merge two.
  - Fill in a form, flattened and not flattened.
  - Each result is a new file, and the original is unchanged.
  - Click a page's number to move it. Close without saving: it asks first.
- [ ] **7.7 Compare.**
  - Two folders: **Copy what is missing** and **Update the older side** work.
  - Two text files show a diff, and two images a slider.
- [ ] **7.8 Duplicates.** Both copies of a photo are found. Choose many by a rule and move them to the trash: the list gets shorter as they go, and it goes on if you leave the page.
  - Keep one with a rule; the other goes to the trash.
  - Browsy won't remove the last copy.
- [ ] **7.9 Recipes.** Open a `.cook` file.
  - Change the servings and units, tick the shopping list, start a timer, use cook mode, and print.
  - With a timer running, go to another page: it is in the bar at the bottom, over a window or a photo too, and rings until dismissed. Back in the recipe, the ticks are still there.
- [ ] **7.10 Recipe library.**
  - **Import from a link** saves a recipe.
  - **Baker's** shows percentages.
  - **Meal plan** adds up one shopping list.
  - The pantry ticks off what you have.
  - **Schedule** shows start times and reminds you.
- [ ] **7.11 Network test.** It runs, and shows latency, download and upload. Save a result with a label; admins see everyone's.

## 8. Sharing

- [ ] **8.1 Share with a person.** In ana's My files, share a folder with kid to look at.
  - Kid sees it at the top level and in **Shared with me**.
  - Kid can't change anything in it.
  - Change the share to "change": kid can now edit.
- [ ] **8.2 Arrange shared folders.** Kid renames the shared folder and hides it. Ana's folder is unchanged.
- [ ] **8.3 Share with a group.** Share with Family: all its members get it.
- [ ] **8.4 Share link.** Make a link to a folder, with a password and an end date. In a private window:
  - The password is asked.
  - You can browse, preview and download, and the folder downloads as a zip.
  - Photo details don't show a location.
  - Nothing outside the folder can be reached by changing the address.
- [ ] **8.5 Link to one file.** A link to a single file shows a preview and a download.
- [ ] **8.6 Link ends.** After its end date, or when deleted on **Shares**, the link says it's gone.
- [ ] **8.7 Link follows access.** Remove ana's access to a folder she shared: her link stops at once.
- [ ] **8.8 Request files.** Make an upload link with a password, a 10 MB largest file and a total of 50 MB. In a private window:
  - The folder's contents aren't shown.
  - Upload a file with your name: it lands in a folder by that name.
  - A file with an existing name gets a number; nothing is replaced.
  - Files over the limits are refused.
- [ ] **8.9 Big file through an upload link.** Upload a 500 MB file. It arrives whole (compare SHA-256), and counts toward the owner's space.
- [ ] **8.10 Shares page.** It lists every link and share with open and download counts, and lets you change an end date.
- [ ] **8.11 Link emails.** With "Email me when someone opens this link" ticked, opening the link sends one email, and no more for an hour.

## 9. Nextcloud apps

- [ ] **9.1 Desktop login.** Point the Nextcloud desktop app at Browsy's address. It opens a browser to approve; after approving, the app connects.
- [ ] **9.2 Files on demand.** Files show in Explorer or Finder and download when opened. A folder set to "always keep" stays offline.
- [ ] **9.3 Two-way sync.** A file changed on the computer shows in the web app, and the other way round.
- [ ] **9.4 Conflict.** Change one file on both sides while offline: a "conflicted copy" is made and nothing is lost.
- [ ] **9.5 Read-only folders.** Ana's read-only `Photos` stays read-only in the app.
- [ ] **9.6 Space limit.** Over ana's space limit, the app says the folder exceeds its quota and waits.
- [ ] **9.7 Phone login.** On Android and iPhone, logging in finishes, and the app returns from the browser.
- [ ] **9.8 Phone browsing.** Folders, thumbnails, **Media**, **Recent** and **Favorites** show. A star set in the app shows in the web app.
- [ ] **9.9 Auto upload.** New phone photos land in My files.
- [ ] **9.10 Sharing from the phone.** Make a share link and a share with a person from the app: both show in Browsy's **Shares**.
- [ ] **9.11 Deleted files and versions** in the app: restore a deleted file, and a version.
- [ ] **9.12 Remove an app.** In **Account**, remove the app's app password: the app is logged out.

## 10. Network drive (WebDAV)

- [ ] **10.1 Connect.** Make an app password in **Account**. Connect from:
  - Windows Explorer (`https://…/dav/`)
  - the Mac Finder
  - the iPhone Files app
  - a Linux file manager
- [ ] **10.2 Everyday work.** Browse, open, copy a large file in and out, rename and delete. Deleted files are in Browsy's trash.
- [ ] **10.3 Same access.** As ana, read-only folders refuse writes, and Finance is not listed for kid.
- [ ] **10.4 Locks.** Open a Word file over the network drive in Office; another person can't save over it at the same time.
- [ ] **10.5 Outside changes.** A file saved over WebDAV shows in search and in an open browser within seconds.

## 11. Disks and health

These steps need a real USB disk and the mount helper ([host-setup.md](../deploy/host-setup.md), step 11).

- [ ] **11.1 Mount helper.** `sudo browsy-mounter check` reports the config is fine, and `systemctl status browsy-mounter` shows it running.
- [ ] **11.2 Mount and switch.** On the disk's page, as admin:
  - Mount read-only; nobody can write to it.
  - Switch to writable, then unmount.
  - The disk shows "Not connected", and nothing is written to the empty folder.
- [ ] **11.3 NTFS and exFAT.** An NTFS disk and an exFAT disk each mount, can be made writable, and keep their files.
- [ ] **11.4 Unplug while mounted.** Browsy shows the disk as not connected, and writes nothing to the system disk.
- [ ] **11.5 SMART.** **Health** shows a verdict, temperature and age. **Check now** and a short self-test work. A sleeping disk isn't woken by the hourly check.
- [ ] **11.6 Space.** The treemap opens and drills down. The type bar, largest items and forecast show.
- [ ] **11.7 Scheduled copy.** In **Admin → Scheduled copies**, copy `media/Photos` to `backup`.
  - It runs at its time.
  - A changed file is copied again; a removed file (mirror) goes to backup's trash.
- [ ] **11.7b Reminder.** Without a scheduled copy that is on, every tab of **Admin** says so. With one it is gone, and it is back when a copy fails (unplug the disk and run it).
- [ ] **11.8 Backup check.** **Check now** reports no differences. Change a byte in a file on the copy: the next check reports it.
- [ ] **11.9 Remove an old folder.** An old empty mount folder can be removed from the list.

## 12. Alerts and admin

- [ ] **12.1 Alert channels.** In **Admin → Alerts**, set up ntfy, Telegram and email, and send a test for each.
- [ ] **12.2 Disk alerts.** A disk over its space or temperature threshold sends one alert, and another when it recovers.
- [ ] **12.3 Activity log.**
  - Logins, uploads, shares and deletes are listed.
  - Filter by person, action, disk, date and path.
  - Export to CSV.
- [ ] **12.4 Indexing.** **Admin → Indexing** shows each disk's scan. A rescan runs.

## 13. Security checks

Do these from outside the home network as well as from home.

- [ ] **13.1 Not logged in.** Opening `/api/fs/list?disk=media&path=` gives 401.
- [ ] **13.2 Other people's files.** As ana, change the address to open kid's My files: refused.
- [ ] **13.3 Path tricks.** Paths with `../`, `%2e%2e` or a symlink pointing outside a disk are refused, in the web app, share links and WebDAV.
- [ ] **13.4 Cookie and headers.** Over https:
  - The login cookie is `__Host-browsy_session`, Secure and HttpOnly.
  - Responses carry `Strict-Transport-Security` and a `Content-Security-Policy`.
- [ ] **13.5 Scripts in files.** Upload an `.html` and an `.svg` with a script in them, and open them: the script doesn't run in Browsy's page.
- [ ] **13.6 Address check.** After logging in from the phone on mobile data, the **Activity log** shows the phone's public address, not `172.x` or `127.0.0.1`.
- [ ] **13.7 Limits on visitors.** Many fast wrong logins, or many fast upload-link uploads, are slowed down or refused. Your own logins from home keep working.
- [ ] **13.8 Ports.** From another machine, scan the server: only your proxy's ports are open, not Browsy's 8080 or 8094.
- [ ] **13.9 Image.** `docker inspect browsy` shows:
  - a non-root user
  - a read-only root filesystem
  - capabilities dropped (except `SYS_RAWIO` where SMART is used)

## 14. Upgrades and backups

- [ ] **14.1 Upgrade.** Install the previous release, use it, then upgrade to the new image.
  - Accounts, shares, tags, favorites and versions are all there.
  - Read **Before you upgrade** in the changelog first.
- [ ] **14.2 Restore.** Stop Browsy, copy its data folder away, start it, and change some things. Stop it, put the copy back, and start it: it is as it was.
- [ ] **14.3 Two browsers.** Run sections 4 and 6 in Firefox and Safari, as well as Chrome.

## 15. Calendar

- [ ] **15.1 First visit.** Open **Calendar**: a calendar called "Calendar" is there, and today is marked.
- [ ] **15.2 New event.** Press **+ Event**, give a title, a time, a place, and save. It shows on its day and in the day's list.
- [ ] **15.2b Week and day.** Switch to **Week**: events sit at their hours, two at the same time side by side, and a red line marks now. Click an empty hour: a new event starts then. Click a day's name: that day opens in **Day**. The arrows move a week, or a day.
- [ ] **15.3 All day and several days.** An all-day event from Friday to Sunday shows on all three days, and in the list as "All day".
- [ ] **15.4 Repeats.** An event every 2 weeks until the end of next month shows every other week and stops there. Edit it: the change shows on every repeat. Delete it: every repeat goes.
- [ ] **15.5 Calendars.** Make a second calendar with another colour. Untick it: its events hide. Rename it and change the colour.
- [ ] **15.6 Phone (iPhone).** **Connect your apps** (phone icon), **Make an app password**, then add a CalDAV account on the phone with the server, username and that password. Both calendars appear in the phone's Calendar app. An event made on the phone shows in Browsy after a refresh, and one made in Browsy shows on the phone (pull down to refresh).
- [ ] **15.7 Android.** The same with DAVx⁵: events show in the phone's calendar app both ways. A reminder set on the phone is still there after editing the event in Browsy.
- [ ] **15.8 Desktop.** The same with eM Client or Thunderbird, and the Mac Calendar app.
- [ ] **15.9 Sharing.** Share a calendar with ana to see only: she sees it under **Shared with me**, can't edit its events, and her phone shows it read-only. Change her access to change: she can add an event, and you see it.
- [ ] **15.10 Subscription link.** In the calendar's settings, **Make a link**, and add it to Outlook (Add calendar, From the internet) or Google Calendar: the events show. **Turn off** the link: the app stops updating it (apps can take hours to notice).
- [ ] **15.11 Limits.** Turn off "share with people" for an account (Admin): calendars shared by it disappear for the others. Turn off "share links": its subscription links stop working.
- [ ] **15.12 Other people's calendars.** As kid, the address of ana's calendar (`/caldav/calendars/ana/…`) is refused.
- [ ] **15.13 Delete a calendar.** Delete the second calendar: its events go, and the phone loses it at the next sync.
- [ ] **15.14 One repeat.** Make a weekly event. Open its second week, **Only this one**, and rename it: the others keep their name. Delete the third week's the same way. The phone shows both changes. Move **Every repeat** an hour later: the deleted one doesn't come back.
- [ ] **15.15 Repeats from other apps.** On the phone, make an event on the last Friday of each month: Browsy shows it on the same days.
- [ ] **15.16 Reminders.** Give an event a reminder 5 minutes before: the synced phone rings. Tick **Remind me on this device** and close Browsy: a notification shows, once, and opens that day. The same for a task, and for a birthday at nine in the morning. Hide the calendar on that device: its events say nothing there. On an iPhone, add Browsy to the Home Screen first. A reminder set on the phone shows in the event here.
- [ ] **15.17 Drag to move.** Drag an event to another day in the month, and to another hour in the week. **Undo** puts it back; Escape while dragging cancels. On a phone, press and drag in the day view; a quick swipe still scrolls. A repeating event asks whether to move one or all.

## 15b. Tasks and contacts

- [ ] **15b.1 Tasks.** Open **Tasks**, write one and press Enter. Paste three lines: three tasks. Open one, give it yesterday as its day: it goes under **Late**. Tick one: it goes to **Done**, and **Undo** brings it back.
- [ ] **15b.2 A task that repeats.** Give one a day and **Every week**. Tick it: it is there again for next week.
- [ ] **15b.3 Lists.** Make a list and share it with ana, to change. She adds a task and ticks another, and you see both. It isn't among the calendars in **Calendar**.
- [ ] **15b.4 Shopping.** Open a recipe, tick what you have, and press **To a list**: the rest is in the list. Do it again: nothing is there twice.
- [ ] **15b.5 Tasks on a phone.** With the CalDAV account of 15.6, turn on **Reminders**: the lists are in the iPhone's Reminders app. Tick one there, and it is done in Browsy. On Android, the same with DAVx⁵ and Tasks.org. A list made in Reminders shows in **Tasks**.
- [ ] **15b.6 Contacts from a file.** Export your contacts from a phone, Google or Outlook as `.vcf`, and bring them in the settings of an address book. Accents, pictures and birthdays are right. Bring the same file again: it says they were there already.
- [ ] **15b.7 Contacts on a phone.** In **Contacts**, **Connect your apps**, then add a CardDAV account on the iPhone (or tick the address book in DAVx⁵). A contact made on each side shows on the other. Change a number in Browsy: the rest of the contact stays as it was on the phone, also its ringtone and its own fields.
- [ ] **15b.8 Groups.** Put two people in a group, and choose it at the side. A group made on a Mac or iPhone shows here with its people.
- [ ] **15b.9 The same person twice.** Make the same person twice, with another number. **Look for the same person twice** shows them: merge, and both numbers are there. Two others that aren't the same: **Not the same**, and they don't come again.
- [ ] **15b.10 Sharing an address book.** Share it with ana to see only: she finds the contacts, can't edit them, and her phone shows them. The birthdays show in her calendar too.
- [ ] **15b.11 Birthdays.** A contact with a birthday this month is in **Calendar**, with the age. Untick **Birthdays**: it hides.

## 16. Colours

- [ ] **16.1 Themes.** In **Account**, **Appearance**, try each theme: the whole app changes at once (menus, dialogs, the code editor, charts in Health & space, the calendar), text stays easy to read, and the phone's status bar follows in the installed app. In **Light**, check the red, amber and green messages and badges are readable, and that the photo and video viewer stays dark.
- [ ] **16.1b Language.** With the browser in Portuguese, Browsy is in Portuguese from the login page on, with dates and numbers written that way. In **Account**, **Language**, choose English: it changes at once and stays after a reload, on this device only. Open Files, Books, Music, Calendar and Admin in Portuguese on a phone: nothing is cut.
- [ ] **16.2 Per device.** The choice stays after a reload, and another device keeps its own.
- [ ] **16.3 Small movements.** Open a book, an album and the player, and go back: the cover travels there and back again. Open and close a window, a menu and the player, in Files and in Music: they come and go softly, and nothing flickers. On a phone, go from one page of the bar at the bottom to another: the mark slides there. Ask the system for less movement (Reduce motion): they appear at once. In **Account**, **Appearance**, **Animations**: **On** moves them all the same, and **Off** stops them whatever the system says.
- [ ] **16.3b Lists slide.** Sort a folder, delete a file, and change between rows and cards: what stays slides to its new place. Opening another folder doesn't slide. The same in Trash, and when sorting books and albums.
- [ ] **16.3c Keyboard in the month.** In **Calendar**, press Tab until a day is marked: the arrows go from day to day and on to the next month, Tab goes to that day's events, Enter opens one.
- [ ] **16.4 Two columns.** On a computer, open **New event**, **Add user**, and in Music **Music folders**: two columns, without anything cut. On a phone, one.
- [ ] **16.5 The bar at the bottom.** Play a song and upload some large files: the song stays, with a ring that shows how far the uploads are. Select files: what to do with them is in the bar, and the song is a small cover beside it. Move one to the trash: **Undo** is there, and waits while the mouse is on it.
- [ ] **16.5b Long names.** On a phone, with a series, an author, an album and a folder that have very long names: no page moves sideways, and the names end with "…".
- [ ] **16.6 On a phone.** Home, Files, Books, Music and Movies are in the bar. From any page, search is at the top and Trash, Activity and Account are behind your picture. Someone without Books, Music and Movies sees only Home and Files.

## 17. Books (optional module)

- [ ] **17.1 Off by default.** Without `BROWSY_MODULES`, there is no **Books** in the menu.
- [ ] **17.2 Set up.** Set `BROWSY_MODULES: books` and restart. As admin, open **Books**, **Choose folders**, and add a folder with EPUB, M4B and PDF files. The books appear while it reads them, with covers, titles and authors.
- [ ] **17.3 One book, two formats.** An EPUB and an M4B with the same title and author show as one book, with **Read** and **Listen**.
- [ ] **17.4 Find.** Search without accents ("eca" finds "Eça"), filter by format, sort, and open an author and a series.
- [ ] **17.5 Access.** `ana` sees only the books in folders she can open. Close one book's folder to her: the book goes.
- [ ] **17.6 Shelves.** Make a shelf from a book's window. Another person doesn't see it.
- [ ] **17.7 Correct details.** Change a title: everyone sees it. With read-only access there is no **Edit details**. **Use the files' details** undoes it.
- [ ] **17.8 Move files.** Rename a book's file in Files, and another one from a shell: both stay on their shelves.
- [ ] **17.9 Phone.** The grid and a book's window fit the screen.
- [ ] **17.10 Kobo.** On the Kobo's browser open `/kobo`; type its code under **Books**, **E-readers**. The books show on the Kobo. Download one: it opens in the Kobo's own reader, with chapter progress. Close the browser and open `/kobo` again: no new code is asked.
- [ ] **17.11 Reading app.** Add the OPDS address in KOReader with the password made there: browse, search and download.
- [ ] **17.12 Only the books.** That password is refused by the network drive. Revoke the Kobo in **Account**: it shows a code again.
- [ ] **17.13 Find online.** **Edit details**, **Find online**: search by title, then by ISBN. **Compare** sets a result beside the book. Take only the cover with its arrow: nothing else changes. Pressing it again puts it back; **Use all** and **Put all back** do it for every field. **Other results** keeps what you took. Save: the grid shows the new cover. **Use the file's cover** brings the old one back.
- [ ] **17.14 On the e-reader.** Download that book on the Kobo: it has the new title and cover. The file on the disk is unchanged.
- [ ] **17.15 More sources.** **Library folders**, **What Browsy asks online**: turn on Goodreads, and Apple Books with your country. Search for a Portuguese book: results from both appear, and **Compare** on a Goodreads one brings its description. Turned off, they are no longer named under the search.
- [ ] **17.16 Go on where you were.** From **Books**, read some pages of an EPUB and listen to a minute of an audiobook. The first page starts with both, under **Carry on**, with how far you are; on another device each opens at the same place. **Mark as finished** takes it out. Another person sees nothing of this.
- [ ] **17.17 New books.** **Books**, **Tidy up**, **Put in order**: choose a folder for new books and copy two into it from another computer. Within a minute or two they are listed, with where they would go. Correct one's title: its new name follows. **Move**, and go to another page: both reach the library, and the folder is empty but still there.
- [ ] **17.18 The whole library.** In a test folder, **The whole library** lists what would move. Change the pattern: the list follows; a wrong one says what is wrong. Untick one and press **Move**: that one stays. A second copy of a book says the name is taken. The place where you were reading is kept.
- [ ] **17.19 Duplicates.** Copy a book you are reading to another folder of the library. **Books**, **Tidy up**, **Books you have twice** shows both, one marked for the trash. Mark both: it says one has to stay. Move one to the trash: the other keeps your place and shelves. Restore it from the trash: it is on the list again. With several identical ones, **Keep one of each identical** does them all, also if you leave the page.
- [ ] **17.20 Many books' details.** **Books**, **Tidy up**, **Details**, **Look them up**: books are filled in one by one, with what they lack ticked. A book you corrected by hand is never offered a replacement. Close the browser: later there are more. Untick one and **Save**: the others are saved, and leave the list. **Discard** takes away the rest.
- [ ] **17.21 Details on the disk.** Correct a book, then **Save beside**: an `.opf` with its name appears in **Files**. Then **Save inside**, with the `.opf` going to the trash: the book opens as before, another program shows the new details, and **Versions** in **Files** has the old file.
- [ ] **17.22 How a book looks.** Open an EPUB from **Books** and press **T**: change the size, letters, colours and spacing, and switch between **Scroll** and **Pages**. You stay at the same words each time. In **Pages**, turn with the arrow keys, the wheel, and on a phone with a swipe and a tap at each side. No line is cut at the bottom. A tap outside the settings closes them. **Full screen** leaves only the page; on a phone a tap in the middle hides the buttons and brings them back, and in a short chapter **Next** is still at the bottom.
- [ ] **17.23 Bookmarks.** Mark a page, and a passage you select. Write a note on one. They are in the list by the contents, and open the right place, also on another device. Try them in a PDF and an audiobook. Another person doesn't see them.
- [ ] **17.24 A word.** Double-click a word (hold it on a phone) and press **Meaning of**: its meanings appear, in English or Portuguese. In **What Browsy asks online**, turn off Wiktionary: asking says so. Turned on again, it takes a contact and **Remove** clears it.
- [ ] **17.25 Shelves for everyone.** As an admin, **Books**, **Shelves**: make a shelf for everyone and put two books on it, one that another person can't open. That person sees the shelf with the other book, and can't change it.
- [ ] **17.26 To a Kindle.** Set up e-mail in **Admin**, **Alerts**. In **Books**, **E-readers**, save your Kindle's address, and approve the sender on Amazon's site. Open a book and press the send button: it arrives on the Kindle in a few minutes.
- [ ] **17.27 Comics.** Put a `.cbz` and a `.cbr` in the library: both show with their first page as cover. Open each from **Books**, turn some pages and bookmark one. On another device it opens at the same page. The Kobo lists them, and opens what it downloads.
- [ ] **17.28 Audiobook in MP3.** Put a folder of MP3s in the library, better one with `CD1` and `CD2` inside: it is one book. **Listen**: at the end of a file the next starts by itself, and the chapters are in order. Jump 30 seconds over the end of one, bookmark a moment, and set the sleep timer to the end of the chapter. Close and **Continue**: the same place, also on another device. On a phone it goes on with the screen locked.
- [ ] **17.29 That folder, put in order.** In **Put in order** it is one line, and moves whole with its cover. Your place stays. Copy the folder: **Books you have twice** shows it as the same, and only one goes to the trash.
- [ ] **17.30 Kindle's formats.** Put an `.azw3` and a `.mobi` in the library: both show with their cover, title and author. **Read** each: the contents lead to the right chapters, pictures show, and it opens again where you were. Send one to your Kindle, and download one on the Kobo: both arrive as EPUBs. A book bought from Amazon says it is copy-protected, and has no **Read**.
- [ ] **17.31 Kobo sync.** In **Books**, **E-readers**, tick a shelf, press **Set up a Kobo** and put the line in the Kobo's file as it says. Press **Sync** on the Kobo: the shelf's books arrive with their covers, and open. The shelf is a collection. Take a book off the shelf and sync: it goes. Add another: it comes. A book bought in the Kobo shop still opens, and the shop still works.
- [ ] **17.32 Reading on a Kobo.** Read some pages of a synced book on the Kobo, close it and press **Sync**. In Browsy the book shows how much is read, and **Read** opens it near that page. **E-readers** lists the Kobo, with the time of that sync.
- [ ] **17.33 To read, read, stars.** In a book's window press **To read** and give it stars. It shows under **Read or not**, **To read**; open it and read a little, and it is under **Reading** instead. Another person sees none of it.
- [ ] **17.34 Series.** With books 1, 2 and 5 of a series, mark 1 as finished: the series says 1 of 3 read and that 3 and 4 aren't here, and **Next to read** opens 2. Browsy's first page shows 2 too.
- [ ] **17.35 Listening in the bar.** Play an audiobook that is a folder of MP3s, and go to another page: it goes on in the bar, also into the next file. 30 seconds back from the start of a file goes to the one before. Pause, and open the book on another device: it goes on from there.
- [ ] **17.36 Highlights.** In an EPUB opened from **Books**, select a passage and choose a colour. Press it, write a note and change the colour. It is there on another device and after changing the size of the letters, and another person doesn't see it. **Save them as a text file** has the passage and the note.
- [ ] **17.37 Search in a book.** Press the magnifier and look for a word with an accent, typed without it: the places show by chapter, and pressing one goes there with the word marked.
- [ ] **17.38 Time left.** The bottom of the page says how long the chapter still takes. Read some pages at your own pace: it comes closer to it.
- [ ] **17.39 Read aloud.** In an e-book press the loudspeaker: the sentence read is marked and the page follows. Try another voice and speed, space to pause, and **Read aloud from here** on a selected passage. On a phone too.
- [ ] **17.40 My reading.** Set a goal in **Books**, **My reading**, and mark a book as finished: it counts. Change its day to last year: it moves there. Add a paper book. Another person's page has none of it.
- [ ] **17.41 From Browsy to the Kobo.** Read some pages on the Kobo, close the book and sync. In Browsy, **Read** opens it there. Read a chapter further, close it, sync the Kobo and open the book: it is where you stopped in Browsy. Turn some pages back on the Kobo and sync: Browsy goes back too.

## 18. Music (optional module)

- [ ] **18.1 Set up.** Set `BROWSY_MODULES: music` and restart. As admin, open **Music**, **Choose folders**, and add a folder with songs. The albums appear while it reads, with their covers.
- [ ] **18.2 Look around.** Albums (each sort), artists, songs, genres and search work. Accents don't matter in the search.
- [ ] **18.3 Play.** Play an album, then **Shuffle** an artist, then **Shuffle all**. From a song's menu: **Play next**, **Add to a playlist**, **Go to the artist**, **Download**.
- [ ] **18.4 Playlists and favourites.** Make a playlist, rename it, take a song out, show it to everyone: another person sees it, with only the songs they can open. Hearts show in **Favourites**.
- [ ] **18.5 Access.** `ana` sees only songs in folders she can open, here and in an app.
- [ ] **18.6 An app.** **Music**, **Apps**: make a password, and connect a Subsonic app with the address, your username and that password. Albums, covers, search, stars and playlists work. On mobile data with a lower quality set, songs still play and seek.
- [ ] **18.7 The same queue.** Play some songs, pause, and open Browsy on another device: the bar shows the same song, stopped at the same place.
- [ ] **18.8 Other programs.** Change a song's tags with a tagger, and add an album from another program: both show within seconds (on a network disk, within minutes, or after the app's **Scan**). A renamed song keeps its heart.
- [ ] **18.9 From Navidrome.** **Music**, the button beside **Apps**: give its address, and your username and password there. The numbers look right, and the songs listed as missing really aren't in Browsy. **Bring them**: plays, hearts and playlists are here. Do it again: nothing doubles.
- [ ] **18.10 Only the music.** The app's password is refused by the network drive. Revoke it in **Account**: the app is refused.
- [ ] **18.11 What you listened to.** Hear half of a song in Browsy, and one in a music app: **Music**, **My listening** shows both, with the time and the app. Another person doesn't see it, an admin neither, until you tick it in **Sharing and ListenBrainz**; then they see only the songs they can open.
- [ ] **18.12 ListenBrainz.** Give your token there. A song shows on your ListenBrainz page as playing, and as played after half of it. Take the server off the internet, play two songs, and connect it again: they arrive within some minutes. A song tagged with Picard links there to the right recording. In a song without those tags, **Edit details**, **Find online**, **Compare** a result from MusicBrainz with the same title: a line says its number is saved too, and **Save** works with nothing else changed. In **Sharing and ListenBrainz**, tick **Send my favourite songs**: that song's heart shows there, and goes when you take it out. As an admin turn on **Playlists from ListenBrainz** in the settings of Music, then tick **Bring the playlists made for me**: if ListenBrainz has made you some, they show in **Playlists** with the songs you have.
- [ ] **18.13 Names that lead somewhere.** Press the artist of a song in a list, in the bar and in the player: their page opens. On a phone, a press on a row plays it, and the names in the player lead to the pages.
- [ ] **18.14 All about a file.** In a song's menu, **All about this file**: its tags are those a tagger shows, and its place opens the folder in Files.
- [ ] **18.15 Filter.** In **Albums** and **Songs**, filter by decade, genre and never played: only those show. Open one and go back: the filter is still there. **Shuffle these** plays only them.
- [ ] **18.16 Wikipedia.** As admin, **Music folders**, **Get them from Wikipedia**: open an artist, and a biography and a photo appear. For an artist with a common name, **Not them?** changes it. A music app shows the photo. Turn it off: they go.
- [ ] **18.17 Edit an album.** On an album, **Edit the album**, **Find online**, **Search**, **Compare**: what was found is beside what you have. Take the year and the cover, save: they show, also in a music app after it refreshes. Edit it again: each field says it was changed, and can go back.
- [ ] **18.18 Edit several.** **Select** in a song's menu, choose more, and write a genre: only the genre changes.
- [ ] **18.19 Lyrics.** In a song's menu, **Lyrics**, find them and save: they show in the player, and an `.lrc` file is beside the song.
- [ ] **18.20 Tidy up.** The numbers fit your library, and each opens its list. Press one way of writing an artist: the others become it. **Without lyrics** and **Without a cover**, **Look them all up**: they come one by one. Go to another page and close the browser: later there are more. **Stop**, untick one, **Save**: only the others are saved. **Songs you have twice** has a green check if there are none.
- [ ] **18.21 Save inside the files.** Correct a song, then **Tidy up**, **Save inside the files**. Write it: another program shows the correction, the song sounds the same, its other tags are there, and **Versions**, in Files, has the old one.
- [ ] **18.22 Save at once.** In **Edit**, tick **Save inside the file too**: the song doesn't show in **Save inside the files** afterwards.
- [ ] **18.23 Songs you have twice.** Put an MP3 beside the FLAC of a song with a heart on the MP3. The FLAC is chosen to stay. Move the other to the trash: the FLAC has the heart, and the MP3 is in the trash. With several, **Keep the best of each**: the list gets shorter as it goes, the bar at the bottom says how far it is, and it goes on if you leave the page.
- [ ] **18.24 Who only looks.** Someone who can't change the files sees no **Edit** and no **Tidy up**.
- [ ] **18.25 Smart playlist.** **Playlists**, **New smart playlist**, **Never heard**, **Create**. Hear one of its songs to the half: some minutes later it is gone from the list, also in a music app.
- [ ] **18.26 From a filter.** In **Songs**, filter by genre, then **Keep as a smart playlist**. Add an album of that genre: its songs come to the playlist.
- [ ] **18.27 Radio.** In a song's menu, **Start a radio**: it plays that song, then others that go with it, and doesn't stop at the end of the list.
- [ ] **18.28 A year in music.** In **My listening**, **A year in music**: the numbers fit what you heard, and the songs can be kept as a playlist.
- [ ] **18.29 On this device.** Over HTTPS, press the round arrow on an album with FLAC files, on a phone: the ring fills, then shows a tick. Turn on airplane mode, close Browsy and open it: **On this device** shows the album with its cover. Play it, lock the screen, and it goes on to the next song. Give a song a heart. Turn airplane mode off: Browsy is whole again and the music doesn't stop; **My listening** has the plays with their time, and the heart is there.
- [ ] **18.30 Kept music goes.** Log out: it asks, and says how many songs are deleted. Keep an album as another person, then take their access to its folder away: an hour later at most, with Browsy opened again, it is gone from the device.
- [ ] **18.31 Share music.** Share an album with the link button, and open the link in a private window: it plays, goes on to the next song, and **Download all** gives a zip with the songs in order. Do it with a song, an artist and a playlist; add a song to the playlist and open its link again: the song is there. Turn a link off in **Shares**: it no longer opens.
- [ ] **18.32 Share from an app.** In a music app that can share, share an album: its link opens, and is in **Shares**.
- [ ] **18.33 A poor connection.** Play an album for half a minute, then turn the network off: the song goes on, and so do the next three. Skip to one that isn't loaded, or play long enough: it says **Loading…**, and with the network back it goes on from the same moment. **Sound**, **Interruptions** lists it. With **Load ahead** at **Nothing**, no next song is loaded.
- [ ] **18.34 The bar.** While a song plays, **Sound** opens from the bar at the bottom. There, take out some buttons and put them back: the bar follows at once, and keeps it after loading the page again. With **A press on the song opens** at **Full screen**, pressing the song goes there.
- [ ] **18.35 Spotify.** Get a `.zip` of your playlists from Exportify and choose it in **Bring from Spotify or another server**: the playlists show with how many songs are here, and those that aren't are listed. Bring them: they are in **Playlists**, in the same order, and the songs you like are favourites.
- [ ] **18.36 On another device.** Open Browsy on a computer and a phone, as the same person. On the computer, **Music**, **Play on another device**, name it with the pencil. On the phone, play a song, press the same button in the player and choose the computer: the song goes on there from the same second, and stops on the phone. Choose another song on the phone: it plays on the computer. Pause, next, position and volume work from the phone. If the computer’s browser wants a press first, both say so. Choose this device again: it comes back. Close Browsy on the computer and choose a song: the phone says that it isn’t there, and **Play here** plays it. Another person doesn’t see your devices.
- [ ] **18.36 The wave.** Play a song: its wave is where the line was, in the bar, the player and full screen, also on a phone. Press and drag in it, and use the arrow keys: the song goes there. In **Sound**, turn it off: the line is back.

## 19. Movies (optional module)

- [ ] **19.1 Set up.** Set `BROWSY_MODULES: movies` and restart. As admin, open **Movies**, **Choose folders**, and add a folder with films and one with series. They appear with title, year and poster, and episodes under their series and season.
- [ ] **19.2 Connect a TV.** In the Jellyfin app on Android TV, add the server that **Connect a TV** shows and choose **Use Quick Connect**. A wrong code in Browsy is refused; the right one says which TV asks, and after **Yes, connect it** the TV goes on by itself. The Jellyfin server you had is still there.
- [ ] **19.3 Look around.** On the TV: the library, its posters, sorting, genres and search. A movie's page has its story, length, sound and subtitles.
- [ ] **19.4 Watch.** Play, jump ahead and back, change sound and subtitles (also a `.srt` with accents). Stop halfway: it is in **Continue watching** and goes on from there, and **Movies** in Browsy shows how far you are. At the end it counts as seen.
- [ ] **19.5 Each their own.** Someone who can't open the folder in Files doesn't see its movies on the TV.
- [ ] **19.6 Disconnect.** Take the TV's app password out in **Account**: the TV has to log in again, and pictures and movies stop loading.
- [ ] **19.7 Posters.** In **Settings**, **Posters**, turn on TMDB with a key. Films without a poster get one, and a description in the language chosen. A wrong key is refused. On a film's page, choose another one, and it changes.
- [ ] **19.8 In the browser.** Play a film in Chrome or Edge, in Firefox, and in Safari on an iPhone: jump ahead, change sound and subtitles, full screen. Close it and open it again: it goes on where it was. At the end of an episode the next one follows.
- [ ] **19.9 Hours.** Give someone hours that are over now: they see the films, and none plays, in the browser or on the TV. While one plays, let the hours end: it stops.
- [ ] **19.10 Only Movies.** Make a user with **Only Movies** and read access to the folder. They see Movies and their account, and the address of any other page leads back there.
- [ ] **19.11 Jellyfin's own apps.** In Jellyfin for Windows, Android or iPhone, add the server with Browsy's address, and once more with `/jellyfin` at the end. Each way, Browsy's login shows, then Movies. On Android and iPhone there is nothing else of Browsy but the account, also for an admin. A film plays, and Android's back button goes back a page.
- [ ] **19.12 From Jellyfin.** **Bring what you have seen from Jellyfin** shows how many would come, and then they are marked here. Doing it again finds nothing new.
- [ ] **19.13 A film's page.** With TMDB on, a film shows its cast, director, trailer and collection, and all its subtitles. Choose an actor: what is here with them shows, and the rest when you open it. A series shows a missing episode dimmed, and one still to come with its date.
- [ ] **19.14 Tidy up.** As admin, the list at the top of **Movies**. A film that wasn't found is in **Not found**: choose the right one, and it leaves the list. Put a film twice: **Here more than once** shows both; keep one, and the other is in the trash with its subtitles, and still counts as seen if it was.
- [ ] **19.15 Make room.** See a film to the end, and choose **at any time**: it is offered. Lock it, or have someone else like it or put it in **To watch**: it isn't. Move one to the trash, and restore it from there.
- [ ] **19.16 Notices.** With the bell, turn on new episodes and this device. Close Browsy, add an episode of a series you watch, and within a quarter of an hour the notice comes; it opens the series. Do it on a computer, an Android phone, and an iPhone with Browsy on the Home Screen. After logging out, none comes.
- [ ] **19.17 Hide what I have seen**, in **Films** and in **Series**, is still on after closing Browsy.
- [ ] **19.18 On this device.** Keep a film, and one the browser can't play as it is. Both arrive under **On this device**. Turn the network off, open Browsy: they play, with subtitles, and move forward and back. Turn it on again: the film goes on from there on another device. Logging out asks, and deletes them.
- [ ] **19.19 What to watch.** With 1 h 30, only films that fit show, and none you have seen. **Others** changes them.
- [ ] **19.20 Subtitles.** Add an `.srt` from a file: it plays, and the TV has it. With a key for OpenSubtitles, look for one in your language and add it. Someone who can't change the folder can't add any.
- [ ] **19.21 Stars and year.** Give stars, see a film to the end, and add another day by hand: **My year** has it all, and nobody else sees it.
- [ ] **19.22 Filters and small posters**, on a phone and a computer. The filters stay after going back from a film.
- [ ] **19.23 By link.** Share a film and a series. In a private window they play and download, and nothing else of the library can be opened. Turn the link off: it stops.
- [ ] **19.24 Put in order.** Try it with a copy of a few films: the files get the names listed, with their subtitles, and are still seen and with their stars. Try a series too, and leave the page meanwhile: it is one series still, with its poster and its favourites.
- [ ] **19.25 Calendar.** Follow a series with episodes to come: they show in **Calendar**, open its page, and go away when **Episodes** is unticked.
- [ ] **19.26 Trakt and Letterboxd.** Connect Trakt with the code, see a film to the end, and it is in your history there within minutes. Bring your `.zip` from Letterboxd: films here are marked, and the others listed.

- [ ] **19.27 On a phone**, in the browser and in Jellyfin's app. **For you** opens with a large picture under the tabs, and a finger moves to the next. **⋯** has the rest. In **Films**, only the search and one button are above the posters; the filters open over the page, and the button says how many are on. On the page of a film the buttons are a line of icons that moves sideways, and the page itself doesn't.
- [ ] **19.28 Music on the TV.** With Music on too, open Jellyfin on Android TV, connected as you. On the phone, **Music**, **Play on another device** lists the TV by its name. Choose it and an album: it plays there with its cover. Pause, next, position and volume work from the phone, and what you heard shows in **My listening**. Choose this device again: the song goes on here, and stops on the TV. Start a film on the TV: its title shows on the phone. Leave the app: the TV is no longer in the list.

## 20. AI agents

- [ ] **20.1 Off at first.** `https://your-address/mcp` answers with an error, and only admins see **AI agents** in **Account**. Tick **Let AI agents in**: everyone who may use apps sees it.
- [ ] **20.2 Connect.** Make a key for Claude with Music and Books, and add it as a custom connector. Ask "what is in my music?": it answers with your genres and what is missing. In **Account**, the key says when it was last used.
- [ ] **20.3 A playlist.** Ask for a playlist of an hour: it is in **Music**, **Playlists**, at once.
- [ ] **20.4 Suggestions.** Ask for years for a few albums. **Suggestions** shows in the menu with how many wait, without loading the page again. Nothing has changed in Music.
- [ ] **20.5 Decide.** Play a song from the list, and open a book. Untick one, accept the others, and leave the page: they are done. Undo them: the songs say what they did before.
- [ ] **20.6 Refuse** one, and ask the agent for the same: it says that you said no.
- [ ] **20.7 Only what you see.** Someone with read access asks their agent for changes: it says that they can't change the files, and nothing waits in **Suggestions**.
- [ ] **20.8 Revoke** the key: the agent can't come in any more.
- [ ] **20.9 Play.** With Browsy open on a computer, ask the agent what plays there, then to play a playlist on it, quietly, and to pause it. With Browsy closed there, it says that it has to be open.
- [ ] **20.10 Films.** Make a key with Movies. Ask what you could watch tonight in under two hours, and to put two on your list: they are in **Movies**, **To watch**, at once.
- [ ] **20.11 Which film it is.** As an admin with a key for The Movie Database, ask it to work out the films that weren't found. In **Suggestions**, open the film and its page there, and accept: it gets its picture and plot. Undo it: they go away.
- [ ] **20.12 Names.** With a copy of a film with subtitles, ask for a better name and folder. Accept: the file and its subtitles moved, and it is still seen or not as before. Undo it: they are back.
- [ ] **20.13 On the TV.** With Jellyfin open on Android TV, ask it to go on with a series there: the next episode plays, from where you stopped. Ask it to pause.
- [ ] **20.14 Series and reading.** Ask which books are missing from your series, what you read this year, and to put two books on your list: **Books**, **Want to read** has them at once.
- [ ] **20.15 One author.** With an author written in two ways, ask for one name. In **Suggestions** it says on how many books, and the button shows them. Accept, and all have the one name. Undo it: each has its own again.
- [ ] **20.16 Catalogues.** Ask for the year of a book without one: it looks in the catalogues chosen in **Books**, says what it found, and suggests it.
- [ ] **20.17 What it may see.** Press the pencil beside a key, tick **Files** and save. The agent finds a file by its name without a new key. With an account that opens only one folder, it finds nothing outside it.
- [ ] **20.18 Names and folders.** Ask it to rename three files and put them in a new folder. In **Suggestions**, the picture beside each opens it. Accept: they are there, and a tag you had on one still is. Undo it: they are back, and the new folder is gone.
- [ ] **20.19 Pictures.** Ask what is in a scan named `scan1.pdf`: it can't see it. Tick **Pictures and first pages too** for its key and ask again: it reads the page. Ask it about a film, a photo, a book and an album.
- [ ] **20.20 Everywhere.** Ask the agent for a word that is in a song and in a file: it finds both. Ask what is new, and what its key may see: it names the parts it isn't let into.
- [ ] **20.21 Marks.** Ask it to give a song four stars, to say that you saw a film last Sunday, and that you finished a book. Each shows in its page, and the film and the book are in your diary on the right day. Ask it to take them back.
- [ ] **20.22 Check and take back.** Ask it to check a suggestion without sending it: **Suggestions** stays empty. Have it send the suggestion and then take it back: it goes from the page.
- [ ] **20.23 Photos.** Ask which occasions are in a folder of photos: the days are those in **Photos by date**. Ask for the photos of one month, and where one was taken: without **Pictures and first pages too** it can't say.
- [ ] **20.24 Albums and favourites.** Ask it to make an album of three photos from different folders, and to add one to your favourites. A search for the tag finds the three, and the other is under **Favorites**.
- [ ] **20.25 Calendar.** Make a new key: **Calendar**, **Notes** and **Recipes** aren't ticked. Tick them. Ask what you have next week, and to add an event with a reminder: it is in the calendar at once. Ask it to move one of a weekly event: it waits in **Suggestions**, the button beside it opens its day, and only that week moves when you accept. Undo puts it back.
- [ ] **20.26 Notes and recipes.** Ask what a note says, and to add a line to it: the line is at the end, and **Versions** has the note as it was. Ask it to correct a sentence: you see both in **Suggestions**. Ask for a new recipe, and for a meal plan with it: both open in Browsy as a recipe and a plan. A key without these three can't read any of them.
- [ ] **20.27 Disks and copies.** As an admin, tick **Disks and copies** for a key and ask how the server is. What it says of each disk matches **Disks**, and of each copy matches **Admin**. It can't start a copy. Someone who isn't an admin has nothing to tick.
- [ ] **20.28 Shares.** Make a link with no password and no end, tick **Shares** and ask what you share: it is listed as worth a look, and its address isn't told. Only an admin's agent can list what others share.
- [ ] **20.29 Tasks and contacts.** With **Calendar** ticked, ask the agent to put milk on the shopping list and to tick a task off: both are done at once. Ask for another day for a task: it waits in **Suggestions**. Make a new key: **Contacts** isn't ticked. Tick it, ask for someone's number, and who is there twice: the merge waits in **Suggestions**, with what each has and what the one will have. Accept it, then undo it: both are back.

## After testing

- File each failure as a GitHub issue, with the step number.
- When a feature changed, update [FEATURES.md](FEATURES.md) and this guide in the same pull request.
