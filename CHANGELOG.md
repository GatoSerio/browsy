# What's new in Browsy

Each release has a number: the first part changes for big steps, the second for new features, the last for fixes. Newest first.

To make a release, add a section at the top with the next number and today's date, and merge it to main. The build tags the image with the number (`ghcr.io/gatoserio/browsy:1.0.0`, also `:1.0` and `:latest`) and publishes these notes as a GitHub release. Changes merged without a new section keep the last number, followed by the commit (`1.0.0+4944b61`).

## [1.63.2] - 2027-01-01

- **3D models that didn't open, or not as they are:** a `.gltf` with everything inside it opens now, a `.glb` shows its pictures, and some `.stl` files are no longer black.
- **Nothing more goes to ListenBrainz once you disconnect,** also when plays or hearts were just being sent.

## [1.63.1] - 2027-01-01

Nothing looks different: what Browsy is built with was brought up to date.

- **Go 1.27**, as the one before stops getting security fixes soon.
- **Newer libraries**, in the server and in the pages, and newer base images with the fixes of Debian and Node.

## [1.63.0] - 2027-01-01

- **AI agents can read what you highlighted in books** ([how](docs/agents.md)): "what did I mark about memory, in any book?", "sum up my notes on this one". They find passages, bookmarks and your notes, by words, book or colour.
- **And write a note on one,** when you ask. It goes below what you wrote, and never in its place.
- **It is yours to open.** **Highlights in books** is a tick of its own in **Account**, off for every key, also those that have Books: there the agent reads passages of what you read and what you thought of them, and that goes to the company that runs it.

## [1.62.0] - 2027-01-01

- **Browsy is open source**, under the [GNU AGPL](LICENSE.md), version 3 or later. You may use it at home or at work, change it and share it. Whoever shares a changed version, or lets others use one over a network, offers its source code too. Versions up to 1.61.0 keep the licence they came with.
- **The name and the logo stay ours:** a changed version that you share needs its own ([the rule](README.md#licence)).
- **About** shows the licence and where the source code is.
- Want to help? [How to send a change](CONTRIBUTING.md).

## [1.61.0] - 2027-01-01

- **Contacts.** Your people are in Browsy, and sync with your phone and computer, both ways: iPhone, iPad and Mac by themselves, Android with DAVx⁵, and eM Client and Thunderbird. In **Contacts** you search, edit, add a picture, and put people in groups. What other apps write in a contact is never lost.
- **Bring yours from a file** (`.vcf`) that a phone, Google or Outlook exports, and save them all as one. An address book can be shared with a person or a group, to see or to change.
- **The same person twice?** Browsy finds who seems to be there more than once. You say whether to merge them, and what all of them have is kept.
- **Tasks.** Lists of things to do and to buy, with a day, a repeat, a priority and reminders. Share a list at home, and everyone ticks things off. They sync with the iPhone's Reminders, and on Android with Tasks.org or jtx Board.
- **From a recipe to the shop:** **To a list**, in a recipe or a meal plan, puts what you don't have yet in a list of tasks.
- **Birthdays** of your contacts show in the calendar, in one of their own that you can hide.
- **Reminders with Browsy closed.** Tick **Remind me on this device** in **Calendar**, and it tells you of events, tasks and birthdays (at nine in the morning) also when Browsy isn't open. On an iPhone or iPad, add Browsy to the Home Screen first.
- **AI agents can help with both** ([how](docs/agents.md)): "add milk to the shopping list", "whose birthday is it this month?", "who is here twice?". New contacts and tasks are there at once, and tasks can be ticked off. Changes and merges are suggestions. **Contacts** is off for every key until you tick it in **Account**; tasks come with **Calendar**.

## [1.60.0] - 2027-01-01

- **Ask an AI agent how the server is** ([how](docs/agents.md)): what each disk says of its health, its temperature and age, whether bad sectors are growing, and how fast it fills. Also when each scheduled copy last ran, what it copied, what the last check found, and which disks nothing is copied from. For admins.
- **And what you share:** links, links to send you files, people and groups, and calendars, with what is worth a look, such as a link with no password that never ends, one nobody has used for six months, or one to something that is gone. An admin can ask for everyone's.
- **Only to look at.** The agent can't stop a link, start a copy or test a disk, and it is never told a link's address. Both are off for every key until you tick them in **Account**.

## [1.59.0] - 2027-01-01

- **AI agents can help with your calendar** ([how](docs/agents.md)): "what do I have next week?", "put the dentist on Friday at ten". New events are there at once, also ones that repeat, with reminders. To change or take out an event, the agent suggests it, and you say yes or no.
- **And with notes and recipes:** find and read them, write new ones, add to a note, or plan the week's meals from what is in the pantry. Nothing is ever replaced: changes to what you wrote are suggestions, with what it says now and what it would say, and earlier versions stay.
- **These are yours to open.** Calendar, Notes and Recipes are off for every key until you tick them in **Account**, as there the agent reads all that is written, and that goes to the company that runs it.

## [1.58.0] - 2026-12-31

- **AI agents know your photos by when they were taken** ([how](docs/agents.md)), as the camera wrote it, and not by the date of the file. Ask for the photos of a summer, or which trips are in a folder: they are grouped by occasion, as in **Photos by date**. Then have the folders named, or the photos put in one for each year, as a suggestion.
- **Albums and favourites by asking:** a tag of yours makes an album of photos from any folder, and the agent can put photos and files among your favourites, list them, or take them off.
- **What a photo says of itself:** camera, lens, exposure and size. Where it was taken is told only if you let that agent see pictures, as it may be your home.

## [1.57.0] - 2026-12-31

- **AI agents look everywhere at once** ([how](docs/agents.md)). Ask for a name or a title, and the agent looks in all the parts its key is for: files, music, books and films. Ask what is new, and it tells what came last and what you opened, played, watched or read last.
- **The agent knows where it stands:** Browsy's version, what its key may see and what it isn't let into, when each disk was last looked through, and how many suggestions wait for you.
- **More of your own marks by asking:** favourites and stars for songs, albums and artists; films, series and episodes you saw, with the day if you say it, and stars; books you finished, and when, and stars. What you listened to still counts only by playing it.
- **Better suggestions:** an agent can check a suggestion before it puts it in front of you, and take back one of its own that still waits. What you answered stays as it is.
- Fixed: while Movies took in new files, an episode could show for an instant as a film without a name.

## [1.56.0] - 2026-12-31

- **Jellyfin's apps find Browsy at its own address**, such as `https://browsy.example.com`: nothing to add at the end any more. That is for a TV, Swiftfin, and Jellyfin on a phone or computer. In a browser the address opens Browsy, as always. What is connected already stays so, and `/jellyfin` at the end still works.
- **Connect a TV** shows the shortest address that gets through. If something in front of Browsy has a login of its own and lets only `/jellyfin` past, it shows that one.

## [1.55.0] - 2026-12-31

- **AI agents can help with your files** ([how](docs/agents.md)). Ask where something is, what fills the disk, or what is in a folder. It can put tags and colours of your own on files, at once.
- **Names and folders for files**, as a suggestion: "give these scans proper names and put them in a folder for each year". You see where each one goes and can open it first. Nothing moves until you accept, nothing is replaced, and you can undo it. It says so when other people could open a file where it goes.
- **Let an agent see pictures**, if you want: nine moments of a film, a small photo, a page of a PDF, the first pages of a book, an album's cover. Good for files whose name says nothing. The agent never gets the whole file. It is off until you turn it on for a key, as what it sees goes to the company that runs it.
- **Change what a key may see** with the pencil beside it, in **Account**. There is no need to make a new key for **Movies** or **Files**.

## [1.54.0] - 2026-12-31

- **AI agents do more in Books** ([how](docs/agents.md)). Ask which numbers of a series are missing and what to read next, what you read and when, and how far you are from your goal. The agent can put books on your list of what to read.
- **One name for an author, series or publisher written in several ways**, as a suggestion for all its books at once. You can undo it.
- **Better suggestions:** before it suggests a year or a series, the agent can ask the catalogues an admin chose in Books, such as Open Library.
- For admins, the agent can list books that are here more than once. Joining or deleting them stays with you, in **Tidy up**.
- Fixed: a file put back a moment after it was deleted could stay out of search until its folder was opened again.

## [1.53.0] - 2026-12-31

- **AI agents can help with Movies** ([how](docs/agents.md)). Ask what to watch tonight by length, genre, language or who is in it, what you saw, or which episodes are missing. The agent can put films on your list of what to watch and among your favourites.
- **Play a film on the TV by asking.** With Jellyfin's app for Android TV open: "go on with my series on the TV". It starts where you stopped, and the next episodes follow. The agent can pause, go to a minute and set the volume.
- **Suggestions for films**, for admins: which film or series a file is, when it wasn't found or is another one, and a better name or folder for it. Nothing changes until you accept, and you can undo it. Subtitles and pictures move with the film.
- A key made before doesn't open Movies: make a new one in **Account** and choose what it may see.
- **Links in the full player close it.** The folder of a song's file, in its details, opened behind the player: now the player closes and the folder shows, and the music goes on in the bar. The same goes for any other link there.
- In the viewer of videos, photos and other files, **Location** in the details is a link that closes the viewer and shows the folder.

## [1.52.0] - 2026-12-31

- **Music on the TV.** With Jellyfin's app for Android TV open, the TV is one more of your devices in **Play on another device**. Songs, albums and playlists play there with their covers, and you pause, skip, seek and set the volume from your phone. An AI agent can do the same when you ask.
- What you hear on the TV counts in **My listening**, as from any app.
- While the TV shows a film, its title is there too, and you can pause it from your phone.
- The TV shows while the app is on its screen. It takes 150 songs at a time, and a new list takes the place of the one that plays. If you reach Browsy through a proxy, it has to let WebSocket through ([how](docs/install.md)).

## [1.51.0] - 2026-12-31

- **Play on another device.** Choose on the phone what the computer in the living room plays. The new button in the player, and at the top of **Music**, lists your devices with Browsy open. Choose one: what plays here goes on there, from the same second, and the songs you choose next play there too. The bar at the bottom shows what plays on it, with pause, next, position and volume. Choose this device again and it comes back.
- Give each device a name, such as "Living room", with the pencil beside it.
- Browsy has to be open on the other device, with you logged in. Some browsers want one press on the page before they make a sound: Browsy says so on both devices.
- **AI agents can play music** on a device of yours, when you ask: "play something calm on the living room computer". They can also pause, skip and set the volume.

## [1.50.0] - 2026-12-31

- **AI agents can help with your library.** An agent such as Claude comes in with a key you make in **Account**, looks through Music and Books, and suggests what to put right: a missing year, a genre written in three ways, the series of a book. Browsy has no AI of its own and sends nothing by itself. It is off until an admin turns it on ([how](docs/agents.md)).
- **Suggestions**, in the menu: what each thing says now, what it would say, and why. Listen to the song or open the book before you decide. Accept or refuse one, some or all, in the background, and undo what you accepted.
- An agent can also make playlists and shelves for you, at once. It can't delete, move or share anything, and it sees only what you see.
- **Activity log:** more of what is done in Movies, Music and calendars has a proper name, also in Portuguese.

## [1.49.0] - 2026-12-31

- **Books, Movies and Files work in the background too**, as Music does since 1.48.0. You can leave the page, or close the browser: the bar at the bottom says how far it is, what stays on the page gets shorter as it goes, and what didn't work says why.
  - **Books:** putting them in order, moving those you have twice to the trash, looking details up and saving them, beside the books or inside.
  - **Movies:** putting films and episodes in order, and making room.
  - **Files:** moving duplicates and similar images to the trash.
- **Details of many books:** what was found waits to be saved, on any device. Before, it was lost when you left the page. If the catalogues stop answering it rests and tries again, and a book not found isn't asked about again for 30 days unless you want it.
- **Put in order**, **Keep one of each identical** and **Save inside** do all there is, not only the first ones shown.
- Each file is looked at again just before it is moved or changed. One that changed since the list was made is left as it is.
- **All about this file** in Music: each tag is on one line, with the name the file gives it at the end.

## [1.48.0] - 2026-12-31

- **Tidy up in Music goes on in the background.** Looking up covers, years, genres and lyrics, saving them, moving songs you have twice to the trash, writing inside the files and writing names in one way no longer need the page open, nor the browser. The bar at the bottom says how far it is, and what stays on the page gets shorter as it goes.
- What was looked up waits to be saved, on any device. Before, it was lost when you left the page.
- **Keep the best of each** is much faster in a large library, and does all of them, not only the 100 shown. The same for **Save inside the files**, beyond the 500 shown.
- **Tidy up** is now in the same place in Books, Movies and Music: a button at the top, beside the settings.
- The bar at the bottom and **Activity** show how far work without a size is, such as "12 of 340".
- Fixed: if the browser closed, or work was stopped, just as something was moved to the trash, it could leave its folder without showing in the trash.

## [1.47.1] - 2026-12-31

- While a song plays, the bar at the bottom shows its cover with pause **on** it when it says something or you choose files or songs. Since 1.43.0 the button was below the cover, and the bar taller than it should be.

## [1.47.0] - 2026-12-31

- **Movies on a phone** looks more like Jellyfin and its themes: the tabs are at the very top, **For you** opens with a large picture of what you were watching, ready to go on, and three posters fit in each row. The filters are behind one button, and everything else under **⋯**. On the page of a film, what you can do is a line of icons. The large picture is there on computers too.
- **Three new looks**, in **Account**, **Appearance**: **Like Jellyfin**, which Jellyfin's app for Android, iPhone and iPad gets by itself until you choose another, **Cinema** and **Nebula**.
- **Animations**, there too: as the system says, always on, or always off.
- **The wave of the song** in Music, in the place of the plain bar: you see where it is loud and quiet. It is made once for each song, the first time it plays, and **Sound** turns it off.
- **Playlists from Spotify**, once, from a file: the `.zip` of Exportify, or the one Spotify sends you if you ask for your data. The songs you like become favourites, and you see what isn't here before anything is saved. It was tried with files made for the test, not with one from Spotify itself: tell us if yours isn't understood.

## [1.46.2] - 2026-12-30

- **Jellyfin's app for Android, iPhone and iPad** shows only Movies and your account, not the rest of Browsy.
- People who have only Movies: films kept on the device go on coming when Browsy is opened again, and what was seen without a connection is told to Browsy.

## [1.46.1] - 2026-12-30

- **Trakt** can be set up with the apps it makes now, which have only a client ID and no secret. Logins go to its new address, as the old one may stop working in February 2027.

## [1.46.0] - 2026-12-30

Movies looks after your films: who is in them, what is missing, what can go, what to see tonight, and films to take with you.

- **Keep on this device**: a film or an episode, or what you haven't seen of a season, to watch without a connection. What you see that way is told to Browsy when there is one again.
- **What to watch**: say how much time you have and what you are in the mood for, and it offers three at a time. **For you** also has films chosen **because you watched** another.
- **Subtitles**: add them from a file, or find them at OpenSubtitles, on the page of a film or episode. An admin puts the key in **Settings**, **Services**.
- **Your stars**, from half to 5, and the days you watched each film. **My year** adds them up: films, hours, genres, actors and directors.
- **Filters** by decade, length, language of the sound, subtitles and director.
- **Small posters**, for more of them in each row, most of all on a phone.
- **Share** a film, a season or a series by link: who has it watches or downloads without an account.
- **Put in order**, in **Tidy up**: gives films and episodes the right names and folders, after a pattern you can change. You see each move before it is made, and what people saw isn't lost.
- **Episodes in the calendar**: those of the series you follow, in a calendar of their own that you can turn off. The bell can also tell you when a series is renewed or ends.
- **Trakt and Letterboxd**: what you see and your stars go to your Trakt account by themselves, and come from there if you ask. Letterboxd takes and gives a file. This is new and was tried only against stand-ins of these services, OpenSubtitles too: tell us what doesn't work.
- **Tidy up**, for admins, as in Music: what The Movie Database didn't find, or may have mistaken; missing episodes; films and episodes here more than once; what has no subtitles in your language, poster, description or year. Each can be put right there, or left as it is for good. If the name isn't enough to find a film, paste the address of its page at IMDb or TMDB.
- **Make room** offers films and episodes that were seen and that nobody holds on to. Nothing goes by itself, and what goes can be restored from the trash. **Lock** keeps a film or series from ever being offered.
- **The page of a film or series** has its cast and makers, original title, first showing, countries, studio, trailer, links to IMDb and TMDB, and every sound track and subtitle, without having to open anything.
- **Actors and directors** have a page with all that is here of theirs. What isn't here shows only if you ask for it.
- **Collections**: the films that go together, and which aren't here.
- **A series shows its missing episodes** in their place, and the ones to come with their date. **Coming soon** has the next one of each series you follow.
- **Notices** of new episodes of the series you follow, and of new films: on the devices you choose, also with Browsy closed, or by e-mail. The bell in **Movies** turns them on.
- **To watch** keeps what you mean to see at hand.
- **Hide what I have seen** in **Films** and **Series**, remembered on each device.
- Jellyfin's apps for the TV and Swiftfin show the cast, the trailer and the pages of people too.
- For a library that already had descriptions, Browsy asks The Movie Database once more for the cast and the rest, little by little.

## [1.45.0] - 2026-12-30

Movies grows up: series, posters, watching in the browser, hours, and accounts with nothing else. What was called a trial can now stand in for a Jellyfin, as long as nothing needs its picture converted.

- **Series**, with seasons, episodes and what comes next, in the browser and on the TV. Files are known by their names, such as `S01E02`, and a folder called TV, Series or Shows holds one folder for each series. Episodes that showed as films move to their series.
- **Posters and descriptions**: what is beside your files comes first, and what is missing can come from The Movie Database (TMDB), in your language. An admin turns it on with a free key in **Movies**, **Settings**, **Posters**. If it takes one film for another, choose the right one on its page.
- **Watch in the browser**: **Movies** has pages for films, series and what you are in the middle of, and a player with sound tracks, subtitles, speed and the next episode by itself. The picture is never converted, so a small server hardly notices.
- **Jellyfin's apps for Windows, Android and iPhone** work with the same address as the TV: they show these pages.
- **Hours**: an admin says when each person may watch, here and in the apps. Outside them nothing plays, and what is playing stops.
- **Only Movies**: a person can have Movies and nothing else of Browsy. It is in **Admin**, **Users**.
- **Bring from Jellyfin** what you have seen, where you are and your favourites, after you see what would come.
- A film goes on where you were after a minute of watching. In a long one it took over three minutes, and before that it began again.
- A film without a poster is shown by a moment well inside it, not by the logos or the black of its first seconds. The same goes for the pictures of long videos in Files. They are made again as they are needed.
- People who only use apps can open their **Account** page again: it broke before it showed.
- Music's **Bring from another server** says what went wrong in Portuguese too.

## [1.44.1] - 2026-12-30

- **Swiftfin**, the Jellyfin app for iPhone, iPad and Apple TV, can log in to **Movies**. Browsy didn't understand how it says who it is and refused it (401). Its filters by genre, year and age rating work too. This is new: tell us what doesn't work.
- **Connect a TV** says when a TV can't get through to Browsy, because something in front of it (such as Cloudflare Access) asks for a login first. The [host setup guide](deploy/host-setup.md) now lists all the addresses to let through for music apps, e-readers and TVs.
- Opening the TV's address in a browser says what it is for, instead of an empty page.

## [1.44.0] - 2026-12-30

A trial: your movies on the TV. And **Sound** in the bar at the bottom.

- **Movies**, a new optional part. It is off until you add `movies` to `BROWSY_MODULES`. An admin chooses the folders, and the **Jellyfin app for Android TV** shows them with Browsy as a second server, beside the Jellyfin you may have.
- **Connect a TV** by typing the code the TV shows, or with a password that opens only the movies. **Account** lists it, to disconnect it.
- On the TV: posters, search, genres, chapters, sound tracks and subtitles, going on where you were, favourites and what you have seen. Each person has their own, and sees only what they can open in Files.
- Titles, stories and posters come from what is beside the movie (`.nfo`, `poster.jpg`). Your files are never changed.
- Movies only for now, played as they are: no series, no converting, and not for the Jellyfin apps on phones and tablets ([docs/modules.md](docs/modules.md#movies)).
- **Sound** opens from the bar at the bottom too, without opening the player first. On a phone, touch the song in the bar and it is there, as before.
- **Bar at the bottom**, in **Sound**: choose which buttons the bar has, and what a press on the song opens: the player, full screen or the small player.
- **Song notifications** carry the album's picture inside them, for programs that show Browsy in a window of their own and couldn't get it.

## [1.43.0] - 2026-12-30

Music on a poor connection.

- **The next songs load while this one plays:** 3 of them, so they start at once and a connection that comes and goes isn't heard. In **Sound**, **Load ahead** changes it to nothing, the next song or the whole list. They are held in memory only, and go when you close Browsy.
- **It waits instead of stuttering:** when the connection is weak, a song starts, or goes on, once about 10 seconds of it are here. **Loading…** says so meanwhile. On iPhone and iPad the system does this by itself.
- **It goes on where it was:** a song that broke off started again from the beginning. Now it waits up to 2 minutes for the connection and goes on from there. After that it stops, and play takes it up again.
- **What is loaded shows** in the line of the song, in a lighter colour.
- **Interruptions**, in **Sound**: when the music had to stop, in which song, for how long, and whether the connection was slow or gone. The last 200 are kept in this browser only, until you clear them or log out.
- **Sound** is now also on iPhone and iPad, with these two.

## [1.42.0] - 2026-12-29

Music: look everything up at once.

- **Look them all up:** in **Tidy up**, the lists without a cover, year, genre or lyrics have a button that looks for all of them, one after the other. Only what is surely the same album or song is offered, and only for what is missing. Untick what you don't want, then **Save**. You can stop and go on. What isn't found is left out for 30 days, unless you ask for it again.
- **Songs you have twice** says in **Tidy up** how many there are, and has its green check when there are none.
- **The bars at the bottom move when they change:** on a phone the mark slides to the page you go to. The bar with what plays grows and shrinks to fit what is in it, and the next song's name comes in softly. If your system is set to show less movement, nothing moves, as before.

## [1.41.0] - 2026-12-28

Music for people without an account.

- **Share a song, an album, an artist or a playlist:** the link button on their pages, or **Share** in a song's menu, makes a link. Whoever has it sees the cover and the songs, listens in the browser, and downloads one song or all of them in a zip.
- **An album, artist or playlist stays up to date:** the link shows the songs it has when it is opened.
- **As with other links:** a link ends after 30 days, unless you choose otherwise, can have a password, and is in **Shares**, where you see how often it was used and can turn it off. It shows only songs you may share, and stops with your access to them.
- **From music apps too:** those that can share make, change and delete these links.

## [1.40.2] - 2026-12-28

- **A song you download has its name:** `Artist - Album - Title.mp3`, instead of `download.mp3`.

## [1.40.1] - 2026-12-28

- **Files moved one after another into the same folder** could drop out of Browsy's index for a moment: they were missing in searches and in Books and Music, and a sync app could take them for deleted and fetch them again. The files themselves were never touched. They now stay.

## [1.40.0] - 2026-12-28

Music without a connection.

- **Keep on this device:** a button on albums and playlists, and in a song's menu, keeps the music in this browser, with its covers and lyrics. In a plane or without a signal, Browsy opens with what you kept, and it plays as always. With a connection, kept songs play from the device too, which saves data.
- **As MP3 at 192 kbps**, made by Browsy from whatever format you have, or the files as they are. You choose how much space it may take (2 GB at first), in **Music**, **On this device**.
- **What you hear meanwhile counts:** plays and hearts wait on the device and reach Browsy, and ListenBrainz, when there is a connection, with the time they had.
- Logging out deletes what was kept, and songs you no longer have access to go when the device is online again. Browsy has to be opened over HTTPS. On an iPhone, add it to the home screen, or Safari may delete the music after some days.

## [1.39.0] - 2026-12-28

The small player does more, and shows less if you like.

- **Moving pictures of the sound in the small player:** with the mouse in it, the button on the cover goes through bars, mirror, wave, ring and particles, or none. It has its own choice, apart from the large player's.
- **Only the cover:** the other button there leaves just the picture, with play and pause when the mouse is over it. Browsy remembers which you had.
- **A notification when the song changes,** with its name and cover, while you are in another window. Turn it on in the player's **Sound**, on a computer.

## [1.38.0] - 2026-12-28

- **ListenBrainz knows exactly what you played:** if a song's file has its MusicBrainz numbers, as Picard writes them, they go with each play, so ListenBrainz doesn't have to guess by the names. Numbers for what you corrected in Browsy (title and artist, or album) stay out. After the update every song is read once more, for this.
- **Numbers for songs without them:** in **Edit details**, **Find online**, a result from MusicBrainz gives its numbers too, for the songs whose details say the same, also when nothing else changes. They are kept in Browsy, not in the file.
- **Your favourites on ListenBrainz:** in **My listening**, **Sharing and ListenBrainz**, tick **Send my favourite songs**. Taking a heart out here takes it out there.
- **Playlists ListenBrainz makes for you**, such as Weekly Jams, in your playlists with the songs you have here, also in music apps. An admin turns this on in the settings of Music, then each person ticks it for themselves.

## [1.37.1] - 2026-12-27

Browsy stays the size of your phone.

- **Long names no longer make a page wider than the screen,** as in Series and Authors, on the first page and in Admin. They end with "…" instead.
- **Two fingers enlarge the picture, not the app:** photos, comics and PDFs get larger on their own, and one finger moves them. In a photo, two taps do it too. A picture in a book or a note opens by itself when you spread two fingers on it. This works with a trackpad as well.
- On a phone, a folder with notes, recipes and photos shows its name again: those buttons are in its menu.

## [1.37.0] - 2026-12-27

A new look, the same on every screen.

- **One bar at the bottom** for what goes on: what plays, uploads and copies with how far they are, kitchen timers, the files or songs you selected and what to do with them, and messages with **Undo**. One thing has it at a time, and the song stays beside it as a small cover. A message waits while the mouse or the keyboard is on it.
- **The first page starts with what you were doing:** the books you are reading, with how far you are, and the albums you heard last. One press carries on.
- **On a phone** the bar has **Home**, **Files**, **Books** and **Music**. Search is at the top of every page, and Trash, Activity, Shares, Calendar and Account are behind your picture.
- **You see where you go:** a cover grows into the page of its book or album and goes back to its shelf, and the small cover in the bar into the player. The mark on a view slides to the one you choose. Nothing moves by itself or keeps you waiting, and nothing moves if you ask your system for less movement.
- **Browsy is not a backup**, and now says so. Admins confirm it once, in setup or at the first visit after this update. Everyone else sees one line, once. **Admin** has a reminder for as long as no scheduled copy is on, or when one didn't work.
- **In Portuguese too:** Browsy follows your browser's language, or the one you choose in **Account**. Portuguese (from Portugal) is the first one after English. What's new, emails and alerts stay in English for now.
- **Lists slide into place** when you sort them, delete something or change the view, so you see where things went: files, trash, books, albums and songs.
- **With a screen reader or the keyboard:** a file's row is read with its kind, size and date, and its buttons are no longer lost. In the calendar's month, the arrow keys go from day to day.
- **Password managers** such as Bitwarden recognise the fields for setting up two-step verification and choosing a password, as they do at login.
- **Letters made to be told apart:** Browsy has its own typeface, Atkinson Hyperlegible Next, drawn with the Braille Institute for people with low vision: 1, l and I, or 0 and O, don't look alike. It comes with Browsy, nothing is fetched from elsewhere.
- **Text is a little larger**, and nothing is smaller than 13 pixels.
- **Calmer screens:** cards and windows stand out by their tone instead of by lines around them, and corners are the same everywhere.
- **One way to choose:** views, tabs, settings and filters look and work the same everywhere, and the arrow keys move through them. Fields, lists to choose from and tick boxes are the same size on every screen, large enough for a finger.
- **Colours are easier to read** in all six themes: text on every background, and white on the main buttons.

## [1.36.0] - 2026-12-27

Books and Music: a security review, and the two made more alike.

- **Files made to do harm:** a crafted book, comic, cover, song or lyrics file can no longer fill the memory or the disk, or stop Browsy.
- **Books of different people stay apart:** files become one book only if the same people can open them all, so nobody sees what someone else's file says. Books that were together already stay together.
- **Places on the internet that an admin turned off** are no longer asked for covers and details either.
- One person can't take all the room for conversions and searches, or keep the others waiting with thousands of plays at once. Wrong passwords for another music server are limited.
- **Tidy up** in Books has what was in **Put in order**, **Duplicates** and **Details**. Put in order asks before it moves files, and **Forget my place** before it forgets.
- Of two identical files, the one that isn't called a copy is the one to keep.
- In Music, going back after a search leads to where you were. The buttons of long lists stay in sight.
- Books, authors, series and shelves are links, which can be opened in another tab. Disks come before new books and music on the first page. Small grey text is easier to read.

## [1.35.0] - 2026-12-27

Books: go on reading on the Kobo.

- **Your place goes to the Kobo:** read on in Browsy, sync the Kobo, and the book opens there where you stopped. It also goes from one Kobo to another, and finished books are finished on both sides.
- A place that comes from a Kobo is now exact to the sentence.
- A Kobo that was closed at an older place no longer takes Browsy back to it when the book is opened there.

## [1.34.0] - 2026-12-27

Books: read aloud, and your year of reading.

- **Read aloud:** e-books read with the voices of your device, from any page or passage. The sentence is marked and the pages turn by themselves. Voices that send the text to a company are only used if you choose one.
- **My reading:** the books you finished, the time you read and listened, days in a row, and a goal for the year. Books read elsewhere can be added.

## [1.33.0] - 2026-12-27

Music: smart playlists, radio and a year in music.

- **Smart playlists** choose their own songs, by genre, year, BPM, quality, favourites, stars, and when you last heard them. They keep themselves up to date, here and in music apps. A filter in **Songs** can be kept as one.
- **Radio:** from a song, an album or an artist, goes on with songs that go with it. Music apps that ask for similar songs get better ones too.
- **A year in music**, in **Listening**: how long you listened, by month and by hour, and what you played most.

## [1.32.0] - 2026-12-27

Books: the e-book reader gets highlights, search and the time left.

- **Highlights** in four colours. Press one to change the colour, write a note or remove it. They are only yours, on all your devices, and need a recent browser to show over the text.
- **Save them as a text file:** all your highlights, bookmarks and notes of a book, by chapter.
- **Search** in the whole book, without regard to accents or capitals.
- **Time left** of the chapter and the book, by how fast you read.

## [1.31.0] - 2026-12-27

Books: what to read next, and audiobooks that go on as you move about.

- **Read, reading, to read:** mark books to read later, and show only those, the ones you are reading, or those you have read or haven't. Give books 1 to 5 stars and sort by them. Each person has their own.
- **Series** show how many books you have read, which numbers are missing, and the next to read, also on Browsy's first page.
- **Audiobooks in a folder of MP3s** play in the bar like everything else, so they go on when you leave their page. In the bar, audiobooks have 30 seconds back and on in place of shuffle and repeat.
- **Time left** of the chapter and of the audiobook, at the speed you listen.
- On a phone, the list of chapters no longer moves the page as it opens.

## [1.30.0] - 2026-12-27

Music: corrections inside the files, and songs you have twice. Both are for admins, in **Tidy up**, and nothing happens until you press.

- **Save inside the files:** writes your corrections and chosen covers in the songs themselves (MP3, FLAC and M4A), so that other programs see them. Each file is listed first with what changes. The sound and all other tags stay exactly as they are: the new file is compared with the old one before it takes its place, and the old one is kept among its versions.
- **Edit** has a box to save inside the files at once. It is off until you tick it.
- **Songs you have twice:** an MP3 beside a FLAC, or a song on two albums. Choose the one that stays; the others go to the trash, and everyone's hearts, ratings, plays and playlists pass to it.

## [1.29.1] - 2026-12-27

Small movements, and wider windows on a computer, the same in all of Browsy, Books and Music too.

- **Windows with several parts have two columns** on a computer: folders and settings of Music and Books, e-readers, sound, sharing, requests for files, events, calendars, users and their limits, access to folders, and a recipe's schedule. Short questions stay small.
- Windows, menus, notices, readers and the player come in softly, and windows, menus, notices and the player also leave softly. On a phone, windows rise from the bottom.
- Buttons give way a little when pressed, and colours change softly in lists.
- Nothing has to be waited for: what is behind can be pressed at once.
- Whoever asks their system for less movement gets none.

## [1.29.0] - 2026-12-27

Put the Music library right. Corrections are kept in Browsy: the music files aren't changed.

- **Edit** a song, an album, or several songs at once: title, artists, album, genre, year, number, speed, kind of album and cover. Everyone sees them, and music apps too. Below each field is what the file says, to go back to it.
- **Find online:** what MusicBrainz or Deezer has shows beside what you have, field by field. Take all, only what is missing, or one thing. Covers come from the Cover Art Archive or Deezer, or from your device.
- **Lyrics:** write, paste, or find them on LRCLIB, with times that follow the singing. They are saved as an `.lrc` file beside the song.
- **Tidy up,** a new page of Music: songs without a cover, year, genre, lyrics, artist or album, albums in pieces, and artists and genres written in two ways, to make one with a press.
- **Select** several songs, from a song's menu, to play them, put them in a playlist or edit them.
- Nothing is asked online until someone presses the button, and an admin can turn each place off in **Music folders**. Only people who can change the files can edit.
- The first start reads every song again. Meanwhile the library works as before.

## [1.28.0] - 2026-12-27

More to find in the Music library. The files aren't changed.

- **From a song to its artist and album:** the names lead to their pages, in the lists, the bar and the player. On a phone, in the player and in a song's menu.
- **All about this file,** in a song's menu and in the player: where it is, its format and quality, the pictures inside, and every tag the file has, word for word.
- **The page of an artist** has what you play most, and tells albums, singles and EPs, compilations and albums of others apart. Below are similar artists in your library.
- **Biographies and photos from Wikipedia,** in your language, or English where there is none. Off until an admin turns it on in **Music folders**; then only the artists' names are sent. If it is the wrong artist, an admin chooses the right one. Music apps show them too.
- **Filter** albums and songs by decade, genre, speed (BPM), quality, and played or never played, and shuffle just those. More orders too: by year, length and speed.
- The first start reads every song again, for what is new. Meanwhile the library works as before.

## [1.27.0] - 2026-12-26

A better player, and books in full screen.

- **Small player** on a computer: a window of its own with the picture, the line being sung and the buttons. In Chrome and Edge it stays over the other windows; elsewhere it is a plain small window.
- **Full screen** for music: the words in large letters, or the picture. The buttons leave when nobody moves.
- **The picture's colours** behind the player, and in its bar.
- **Five moving pictures of the sound:** bars, mirror, wave, a ring round the cover, and particles.
- **Equaliser:** ten bands instead of six, 18 sounds to choose from, and your own kept by name. What you had set is carried over.
- **Next up:** drag songs into another order, save the list as a playlist, or empty it (with Undo).
- **Keys:** Space, the arrows and a few letters, listed under the keyboard button of the player.
- The cover starts level with the box beside it.
- **Books, PDFs and comics:** the **Full screen** button has its name, F does the same, and books can always open that way (the **T** button in an e-book). A thin line shows how far you are.
- **Fix:** the volume's slider didn't follow a change made elsewhere.

## [1.26.0] - 2026-12-26

A shorter menu on the computer.

- **Tools** holds Health & space, Duplicates, Compare and Network test. **More** holds Admin, What's new and About. Both start closed, and each browser remembers what you open.
- A disk that needs attention and a new version still show with the group closed.
- The menu's lines are a little closer together, so more of them fit.

## [1.25.0] - 2026-12-26

What you read on your Kobo shows in Browsy.

- **Your place from the Kobo.** When the Kobo syncs, how far you read shows on the book, and **Read** goes on from there. Books finished on the Kobo are finished here. The latest place counts, wherever you read. What you read in Browsy doesn't go to the Kobo yet.
- **Your Kobos** are listed in **Books**, **E-readers**, with when each last synced.
- **Fix:** on a Kobo that synced with another server before (Calibre-Web, Grimmory), the books bought at Kobo didn't sync: Kobo's server failed each time.
- The log says whether each book sent to a Kobo got there, for when a download fails on it.

## [1.24.0] - 2026-12-26

What you listened to, kept and shared as you like.

- **Listening**, in **Music**: what plays now, what you played and when, in Browsy or in a music app, and what you played most. The list starts with this version.
- **Only yours, unless you say so.** Each person can show it to the others. Nobody else sees it otherwise, not even admins, and nobody sees a song they can't open.
- **ListenBrainz.** Give your token and what you play goes there. Without a connection it waits. If Navidrome sends it too, turn that off.

## [1.23.0] - 2026-12-26

Books that arrive on your Kobo by themselves, and your plays and playlists from Navidrome.

- **Kobo sync.** Choose shelves in **Books**, **E-readers**, and their books arrive when you press **Sync** on the Kobo, with covers and series, each shelf a collection. A book taken off its shelves leaves the Kobo. It takes changing one line in a file on the Kobo, once; the page shows which.
- The Kobo shop and the books you bought there go on working.
- Your place in a book isn't synced yet: it stays on the Kobo.
- **Bring your music from Navidrome**, or another Subsonic server: number of plays, favourites, ratings and playlists. In **Music**, the button at the top beside **Apps**. You see what would come, and which songs aren't in Browsy, before anything changes. Each person brings their own, and can do it again later: nothing is counted twice.
- While the music is read for the first time, covers show as it goes, not only at the end.
- **Fix:** on a phone, the search box and **Shuffle all** were on top of each other while songs were being read.

## [1.22.0] - 2026-12-26

Your music, in Browsy and in any Subsonic app, and a player that stays with you.

- **A player bar.** A song goes on playing while you look at other pages, with its buttons at the bottom of every page. Press it for the cover, what comes next and the lyrics. **Previous**, **Next**, shuffle, repeat, volume and the sleep timer are there too.
- **Sound.** The same volume for all songs (ReplayGain), songs that blend into each other, an equaliser, and bars that move with the music. Not on iPhones and iPads, which don't let a web page do it well.
- **Music, a new module.** Turn it on with `BROWSY_MODULES: music` (or `books,music`) and choose the folders. **Music** shows them by album, artist, song and genre, with search, favourites, playlists, and **Shuffle all**.
- **Your music apps.** Symfonium, Amperfy, Feishin and others that speak Subsonic or OpenSubsonic connect to Browsy, each with a password that opens only the music. Songs are made smaller on the way if the app asks.
- **The same queue everywhere.** What you were playing, and where, waits for you on your other devices and in apps that keep it on the server.
- **Other programs can look after the files.** What a tagger or a downloader changes shows by itself, and favourites, play counts and playlists stay with a song that is moved or renamed.
- Everyone hears only what they can open in Files.

## [1.21.1] - 2026-12-26

- **Full screen** for books, comics and PDFs, with the button at the top. On a phone, a tap on the page (in its middle, page by page) hides the buttons and brings them back.

### Fixed

- Reading a book, **Previous** and **Next** are always at the bottom of the screen, also in short chapters, and a tap outside the letter settings, the contents, the bookmarks, the details or a word's meaning closes them.
- Reading a Kindle book, swiping down no longer closes it, nor swiping sideways opens the next one.
- Leaving a song, an audiobook or a video stops it. On some phones it played on with no way to stop it.
- Books: tall covers lost their top in Safari (iPhone, iPad, Mac).
- Books, on a phone: the choices in **Details** stay on one line, with shorter names (**Find online**, **Save beside**, **Save inside**), and so do the two filters under the search box. The chosen view is always in sight in the bar at the top.
- A folder renamed or moved in Browsy is watched again: what other programs changed in it only showed after the next full scan.

## [1.21.0] - 2026-12-26

Comics, Kindle's formats, and audiobooks in MP3, in the Books module.

- **Comics.** CBZ and CBR files in your library's folders are in **Books**, with their cover, series and number (from their `ComicInfo.xml`, or their name). They open in Browsy's comic reader, which now has bookmarks and keeps your page on any device.
- **Kindle's formats.** AZW3 and MOBI files are in **Books** too, and open in the same reader as EPUBs, with their contents, links, bookmarks and your place. E-readers and a Kindle's e-mail address get them as EPUBs. Copy-protected ones are listed, but don't open.
- **Audiobooks in MP3.** A folder of MP3s is one book, with a file for each chapter; its `CD1`, `CD2` folders are joined. The player goes from one to the next as if they were one recording: chapters, speed, sleep timer, bookmarks, and going on where you were, on any device. Downloads as one zip.
- **All that Books does works with them:** put in order (a folder moves whole), duplicates, details online and in an `.opf`, shelves, reading apps. A Kobo gets comics too.
- **Fix:** the length of some MP3s of variable quality was shown wrong.

## [1.20.0] - 2026-12-25

Optional parts, and the first one: a library for your books.

- **Modules.** Parts of Browsy that not everyone needs now come switched off. Turn them on in the compose file, for example `BROWSY_MODULES: books`. Off, they do nothing.
- **Books.** Choose the folders with your e-books (EPUB), audiobooks (M4B) and PDFs, and **Books** shows them with their covers, by title, author and series. The files stay where they are.
- **Read or listen.** An e-book and its audiobook show as one book, opened in Browsy's reader and player or downloaded.
- **Shelves.** Everyone makes their own. Admins can make shelves for everyone too. Each person sees only the books they can open in Files.
- **Find a book's details online**, cover included, in Open Library and Google Books, by title, author or ISBN. Admins can turn on Goodreads, Apple Books and Audible too. What was found is set beside the book: take one field, only the cover, or everything, and e-readers get it in the books they download.
- **Put your books in order.** Drop new books in a folder, check them, and move them to the library with folders and names from a pattern you choose; or do it to the whole library. You see the list first, and nothing is ever replaced.
- **Complete and save the details of many books.** Look up what is missing in all of them, choose what to take, and write it in an `.opf` next to each book or inside the EPUBs. The old file is kept as a version.
- **Find duplicate books.** Identical files and other copies of the same book are shown side by side: choose what stays, and the rest goes to the trash. An e-book and its audiobook can be joined.
- **A better reader for e-books.** Scroll, or turn pages, two side by side on a wide screen. Choose the colours (or make your own), the letters, their size and the space between lines. Changing them keeps you at the same words.
- **Bookmarks with notes** in e-books, PDFs and audiobooks opened from **Books**. Only you see yours, on any device.
- **What a word means.** Select a word while reading and ask: it is explained in English or Portuguese, from Wiktionary. Only that word is sent, and admins can turn it off.
- **Go on where you were**, on any device, in books, PDFs and audiobooks. The first page shows what you are in the middle of and the newest books.
- **On your Kobo.** Open `/kobo` in its browser, type the code it shows in Browsy, and download the books you want, converted to Kobo's own format. Other e-readers with a browser work too.
- **To your Kindle.** A button sends an EPUB or PDF by e-mail, with the mail server set in **Admin**, **Alerts**.
- **In reading apps** such as KOReader, through an OPDS catalog. E-readers and apps get a password that opens only your books.
- **Correct a book's details** by hand: title, authors, series, year, ISBN and more. The file isn't changed, and you can go back to what it says.

## [1.19.0] - 2026-12-22

Calendar reminders, and events that move by dragging.

- **Reminders.** An event can remind you when it starts, or minutes, hours or days before; all-day events remind you at a time of day. Phones and calendar apps that sync with Browsy ring by themselves, and reminders set there show here.
- **Remind me in this browser.** Turn it on under the list of calendars to get notifications while Browsy is open. It is off until you do, and needs HTTPS.
- **Drag an event to move it:** to another day in the month, or to another day and hour in the week and day views. On a touch screen, press for a moment first. **Undo** puts it back and Escape cancels. For an event that repeats, Browsy asks whether to move only that one or all of them.
- **Fix:** an event made in another time zone stays in it when you change it here, so its repeats no longer drift by an hour for part of the year.
- **Fix:** a message with Undo could cover the buttons of a dialog.

## [1.18.0] - 2026-12-22

The calendar, recipes, PDF tools and admin pages, gone over one by one.

- **Change or delete one repeat of an event.** Open a repeating event and choose **Only this one** or **Every repeat**. Phones and other calendar apps follow.
- **Fix: repeating events from other apps on the wrong day.** "The second Tuesday", "the last Friday", "the last working day" and "every two weeks" showed on other dates in Browsy (the phone was right). Events in another time zone could be an hour off for some weeks of the year, and all-day events could spill into the next day when the clocks change.
- **Calendar:** "3 more" opens that day, a new event goes to the calendar you used last, an event saved to a hidden calendar shows it, and **All day** no longer adds a day to an evening event.
- **Kitchen timers keep going.** They stay on screen when you leave the recipe or reload the page, and ring for up to a minute until you dismiss them.
- **Recipes remember where you were.** Ticked ingredients and steps are still there when you come back to a recipe in the same tab; **Untick all** starts over.
- **Search without accents.** "acucar" finds "Açúcar" in recipes and when filtering a folder.
- **Meal plan:** opens at the current week, and after a break offers to plan this week instead of one long gone.
- **PDF tools:** move a page by its number (dragging doesn't work on phones), turn all pages at once, and split into many files without reading the PDF again for each. What you typed in a form stays when you look at another tab.
- **Nothing typed is lost by a stray tap.** Event, admin and PDF windows ask before closing with unsaved changes.
- **Admin asks before changing what someone can do:** making an admin, disabling an account, removing the two-step login. Removing access to a folder has **Undo**.
- **Admin pages have their own address,** so reloading and Back stay where you were. When one can't load, it says why, with **Try again**. The activity log reads as words.
- **Alerts:** a saved password or token can be removed, and the page says when something isn't saved yet.
- **Fix:** long PDFs could use up a phone's memory; pages out of sight are now let go.
- **Fix:** copy buttons in recipes did nothing when Browsy was opened without HTTPS.
- **Fix:** Delete pressed in cooking mode, or while viewing a file inside an archive, asked to delete the file behind it.
- **Fix:** an admin couldn't remove someone's email address.

## [1.17.0] - 2026-12-22

Easier to get around, with the keyboard too.

- **Undo a delete.** After moving something to the trash, **Undo** puts it straight back.
- **Files from the keyboard.** The arrows, Home and End move through a folder, in the list and the grid. Shift with an arrow selects on the way, Space selects, Enter opens, and the menu key (or Shift+F10) opens the item's menu. Screen readers can use the list too.
- **Share or delete from the preview.** Both buttons are at the top of an open file. After deleting, the next file opens, which makes sorting through photos quick.
- **Back does what you expect.** After closing a file, Back leaves the folder instead of opening the file again.
- **Safer dialogs.** Keys no longer reach the files behind an open dialog (Backspace used to leave the folder, and Delete asked to delete). Escape closes only what is on top, and Enter on "Delete permanently?" now means Cancel.
- **Browser tabs are named** after the folder, file or page that is open.
- **A trash that empties itself, if you want it to.** Admins can choose, on the Trash page, to delete things for good after 7, 30, 90 or 365 days. It is off until an admin turns it on. A disk that isn't connected keeps its trash until it is back.
- **Trash:** select everything at once, see how many items there are, and a message with **Try again** when it can't be loaded.
- **Phones:** a file's menu fits the screen (its top used to be cut off), the search box has the full width, **Shares** is on the start page, and the tab you are in stays lit inside folders.
- **Fix:** a busy database could show the login page to someone who was logged in.
- **Fix:** closing the filter box left the filter on, hiding files with nothing to show for it.
- **Fix:** files that were gone still counted as selected.
- **Fix:** a file dropped on a read-only folder made the browser leave Browsy to open it.
- **Fix:** a new browser no longer says Browsy "was updated", and at most three messages show at a time (a failed upload of many files used to fill the screen).

## [1.16.0] - 2026-12-22

Faster and lighter, and folders that update by themselves.

- **Folders follow changes made outside Browsy.** A file added, changed or removed over Samba, rsync or a shell now shows in open browsers within seconds, without a refresh.
- **Try failed uploads again.** The Activity panel lists failed uploads first, with **Try again** on each and one button for all of them. An upload carries on from where it stopped.
- **Quicker to open.** The app is sent compressed: opening it takes about a fifth of the data it did. The text editor and these notes load only when you open them. Long folder listings and searches are compressed too.
- **Less work for the server.** Looking at a folder again writes only what changed to the index, Browsy does less while nothing happens, and uploads of thousands of files no longer slow the page down.
- **Security fix:** the live updates a browser receives now stop within seconds when its session ends, its role changes or its web access is removed. Before, a page left open kept receiving them until it was closed.
- **Fix:** a folder moved while its disk was being scanned could be missing from search until the next scan.
- **Fix:** calendar subscription links opened in a browser with Browsy installed as an app showed the app instead of the calendar.
- **Fix:** the top folder of a disk now updates by itself, like the folders inside it.
- **Fix:** a thumbnail could fail to load when someone else asking for the same one closed the page.

## [1.15.0] - 2026-12-15

- **Duplicates and similar images stay up to date.** After you scan once, Browsy checks new and changed files on the same disks by itself, a few minutes after the changes stop, or at least every hour while they keep coming. Only files that are new or changed are read. Both pages show when they were last checked, and **Keep up to date as files change** turns it off.
- **Renaming or moving keeps what Browsy knows about a file.** Renamed or moved files and folders no longer have to be read again to find their duplicates, and they stay in the results.

## [1.14.0] - 2026-12-14

A calendar, and a quicker start.

- **Calendar.** Browsy is now a calendar server too. Each person has their own calendars, synced both ways with the iPhone, iPad and Mac Calendar apps, DAVx⁵ on Android, eM Client and Thunderbird (CalDAV, at `/caldav/`; apps find it from Browsy's address). A new **Calendar** page shows the month, a week or a day (hours down the side; click an empty hour to add an event there) or a list, with events to add, change and delete, repeats included. Calendars can be shared with people and groups (to see or to change) and published as a read-only subscription link, which is also how Outlook shows them. **Connect your apps** on the page says what to tap on each device and makes the app password. Apps keep what they store (alarms, invitations' details), even when an event is edited in Browsy.
- **Colour themes.** Account, Colours: Night blue (as before), Black (true black, kind to OLED phone screens), Dark grey, Joyful (purple with pink), Forest (green with teal) and Light, for bright rooms and sunshine (the photo and video viewer stays dark). Chosen per device.
- **Quicker start.** The app and the Nextcloud apps no longer wait while Browsy adds up how much space your files take. It used to read every file in your home folder each time it was more than a minute old, which took up to half a minute on a big folder or a disk that was asleep. They now show the last figure (or the index's, the first time) and Browsy adds it up again in the background, one count at a time. Space limits are still checked against the real figure.
- **See what it's waiting for.** While the app starts, loads your disks or opens a folder, it says what it's doing, and after a few seconds how long it has waited and why it may take a while, or that the device is offline.
- **Fix:** in calendar files, an occurrence moved in another app no longer shows twice, and events that have repeated for years show in every month.
- **Disks in `/etc/fstab`** are now the recommended setup (host-setup.md, step 2): they come back after every reboot with nothing to run. The mount helper stays available for those who plug disks in and out often.

### Before you upgrade

- Calendar apps sign in with an **app password** (Account, App passwords, or Calendar, Connect your apps), and only on accounts allowed to use apps.
- Behind a proxy, `/.well-known/caldav`, `/caldav/` and `/cal/` (subscription links) must reach Browsy: they do if the whole site is proxied. With Cloudflare Access, exclude them like the Nextcloud paths (host-setup.md, step 10). Set `BROWSY_BASE_URL` so the addresses shown match the one apps use.

## [1.13.1] - 2026-12-12

Tags with spaces can be searched for.

- **Fix:** search can now find a tag with spaces: put it in quotes, `tag:"summer trip"` (or `#"summer trip"`). Single quotes and the curly quotes phone keyboards type work too.
## [1.13.0] - 2026-12-12

A second security release. Two more reviews of 1.12.0 found ways around some of its fixes and a few new problems; all of them are closed. Read **Before you upgrade**: some settings changed.

### Before you upgrade

- **Setup always needs the code**, from home too: it is printed in Browsy's log while there is no account (`docker logs browsy 2>&1 | grep "setup code"`). A `BROWSY_SETUP_TOKEN` shorter than 16 letters or digits is ignored.
- **Who counts as at home:** behind a proxy, nobody counts as home unless the proxy is listed in the new `BROWSY_HOME_PROXIES`. With `tailscale serve`, set it to the Docker gateway (`172.18.0.1`, say) so your tailnet devices count as home. Tailscale Funnel visitors are always outside.
- **`BROWSY_CLIENT_IP_HEADER`** (Cloudflare) is now ignored until `BROWSY_CLIENT_IP_HEADER_FROM` names `cloudflared`'s address. Give `cloudflared` a fixed IP of its own; don't use the gateway if Caddy or `tailscale serve` also reach Browsy (Browsy warns at startup). An address from that header never counts as home.
- **Direct LAN install** (no proxy): set `BROWSY_TRUSTED_PROXIES: none`.
- **Mount helper:** `modes=rw` alone is refused; write `modes=ro,rw`. SMART self-tests run only on a mounted disk. Install the new helper and check that an NTFS disk still mounts and can be switched to writable.
- **Browsy's own user (recommended, optional):** run Browsy as a `browsy` user nobody logs in as, and give the mount helper's socket to its group with the new `socket-group` line, so only Browsy can use the helper, not every program your login user runs. `docker-compose.yml` now takes the user from `BROWSY_UID`/`BROWSY_GID` in `.env` (default 1000:1000, as before). Steps in host-setup.md, step 11, "Browsy's own user". Old helper configs keep working; the helper warns about them.
- **Password-protected upload links:** guests enter the password once more after the upgrade.
- **Logged in over https:** you'll be asked to log in once more (the login cookie now has a stricter name).

### Accounts and logins

- Over https the login cookie is `__Host-browsy_session`, and only that one is read there.
- The right setup code always works, even after many wrong guesses (they are slowed down instead).
- Home folders are matched to usernames exactly (ignoring case only on FAT/exFAT/Mac disks).
- Login cookies are secure whenever the request is https or uses your public address, so logging in at home over `http://` works again.
- Pending app logins and passkey sign-ins are limited per network (/24 or /48), so many addresses can't push out yours. One person can keep at most 3 open app logins from being pushed out.
- Wrong setup codes are limited per network and to 50 an hour in all. Once set up, the setup page just says so.

### Sharing

- Nothing can be copied, moved, renamed, extracted or uploaded onto a path an admin closed to you, at any depth.
- Your Shares page also lists admin grants above your home (read-only), and "no access" grants no longer come along when someone moves a folder into your home. The Nextcloud app's share list matches the web page.
- **WebDAV locks:** lock tokens are random and only work for whoever took the lock. People you share with can't lock you out of your own folder, their locks end when they lose write access, and you can unlock anything in your home.
- Moving a folder into someone else's home drops admin grants that gave access to it. Admin grants in your home show on your Shares page.
- No links to the disk that holds everyone's home. Deleting an account while the homes disk is offline is refused.
- New items never take a name that is closed to you ("finance (1)" instead), so names you can't see stay hidden. Restoring from the trash into a folder you can only read now stops with an error.
- Markdown, notebooks and books can't draw anything outside their box (no fake "sign in again" screens).

### Uploads

- Upload links: numbers are never reused; the size limit holds with many guests at once; starting and cancelling uploads can't use up a link's hourly allowance; a guest sending very slowly makes room for others when the link is busy (their upload resumes). Empty folders of abandoned uploads are removed.
- The Nextcloud app sends at most 8 pieces at once per person.
- Unfinished uploads take room only for what has arrived, 1 MB at a time, so a slow or stalled upload can't hold the disk or someone's quota. Cancelling an upload ends any part still arriving.
- Upload links: you can see and cancel unfinished uploads; a guest's uploads go into a new folder named after them, never into one that was already there. The page resumes or cancels failed uploads. Wrong passwords slow down further tries instead of locking the guest out.
- Deleting an upload link removes its unfinished uploads.
- Nextcloud app uploads count against your quota while they arrive.

### Files

- Extracting an archive reserves its room; a `.gz` takes room as it grows instead of all free space at once.
- Office, EPUB and WebDAV XML is checked for depth and size before it is read, and zip files for the number of entries. Previews of Office files are cached for 5 minutes and limited per visitor.
- Nextcloud search has a time limit and one search per person at a time.

### Disks

- Switching a disk between read-only and writable keeps the files' owner (NTFS). If switching an ntfs-3g disk fails, it is mounted read-only again, and a disk that could only be mounted read-only is reported as such.
- SMART reads the device the helper mounted; a disk that hangs blocks only itself, also when smartctl is stuck in the kernel and can't be stopped: other disks keep working.
- The mount helper's socket can belong to a group (`socket-group`): mode 0660, root and that group only; the helper still answers only `allow-uid` and root.

### Build

- CI's GitHub Actions are pinned by commit, and the image is built with the same Go as CI tests with (1.26.12).

## [1.12.0] - 2026-12-12

A security release, ahead of putting Browsy on the internet. A full review found ways around the rules for who sees what, ways to fill a disk or slow the server down, and ways a file could run code in the browser; all of them are closed. Some things work differently, and the mount helper needs a change to its config (see **Before you upgrade**).

### Before you upgrade

- **Mount helper:** every disk line in `/etc/browsy-mounter.conf` needs `fs=` (`fs=ext4`, `fs=ntfs`, ...; `lsblk -f` shows it). Install `smartmontools` on the host and run the installer again. The folders the helper uses (`/mnt/disks`, `/run/browsy-mounter`, `/var/lib/browsy-mounter`) must belong to root and not be writable by others.
- **docker-compose.yml:** the container no longer gets the disks' devices, `SYS_RAWIO` or the `disk` group; disk health is read through the mount helper. Take the new file.
- **Public address:** set `BROWSY_SHARE_URL` (or `BROWSY_BASE_URL`) to your https address. **Forgot password?** only works with it.

### Accounts and logins

- **Setting up from outside needs a code.** Until the first account exists, setup works from the home network (or Tailscale), or with the setup code printed in Browsy's log (`docker logs browsy`) or set in `BROWSY_SETUP_TOKEN`. Before, anyone who reached a new Browsy first became its admin.
- **Password reset emails** always use the public address, never the one the request named.
- **Failed logins are counted before the password is checked**, so many tries at once can't get past the limit, and an unknown name gets the same answer as a real one.
- **Home or outside:** an address that only a forwarding header gives counts as outside, and `BROWSY_CLIENT_IP_HEADER` is believed only from `BROWSY_CLIENT_IP_HEADER_FROM`. Your proxy must replace `X-Forwarded-For`, not pass it on.
- **Passkeys** are removed when an admin resets a password, and can be removed with a reset link or a password change. Login cookies are always secure when the public address is https.
- **App logins:** the approval page warns when the request came from another address or from outside.

### Sharing

- **Shares stay with their owner.** A share someone made no longer moves with a folder into someone else's home, and the owner of a home can end any share in it. People you share with can't make share links or upload links on your things; links they made stop working, and you see them on the Shares page.
- **Trash and versions:** in a home, deleted items are seen only by its owner and by whoever deleted them. Old versions go to the trash with their file and are deleted with it.
- **The sync app** can't delete or move a shared folder itself.
- **A deleted account's home** is renamed to `<name> (deleted <date>)`, so a new account with the same name doesn't get it.

### Files

- **Zip downloads** of a whole disk leave out its trash, versions and unfinished uploads.
- **Thumbnails** are made only for known file types, read as that type.
- **Files never run as code:** `.js` and `.css` files open as text and can't be loaded as scripts; pictures in e-books and things shared into Browsy are shown in a way that can't run anything.
- **Office previews** have limits on size and time, and at most two are made at once.
- **Space limits:** unfinished uploads count against them, and are deleted after 6 hours without activity. At most 50 uploads can be open per person or per upload link. Extracting an archive keeps within the limit. Each file sent through an upload link counts as at least 4 KB, and a link takes at most 500 files an hour.
- **Network drive:** a lock covers only the real file locked, lasts at most an hour, and each person can hold at most 200.
- **Disks** come back read-only after a reboot or replug; make them writable again in Browsy.
- Browsy's data folder and database can only be read by Browsy.

## [1.11.0] - 2026-12-12

A big release: a meal plan, pantry and bread schedule for recipes; photos by date and on a map, chapters and audiobooks; linked notes and PDF tools; upload links, tags and smart folders; and early warnings for wearing disks with a check that backups really match.

### Recipes

Plan the week's meals, keep a pantry, and time a bread.

- **Meal plan.** In a recipe library, **Meal plan** opens a week of days to fill with recipes, each with its own servings. Add next week, open a recipe from its day, and change things from any device. The plan is a plain `Meal plan.md` file in the folder that you can also edit by hand; **Text** shows it as written.
- **One shopping list for the week.** The meal plan adds up what every meal needs, at its servings and in the units you choose, says which recipes use each thing, and lets you tick off what you have and copy the rest.
- **Pantry.** Write what you have at home in `pantry.conf` (Cooklang's pantry format), or tap the box next to a shopping list line to add it there. Shopping lists, for one recipe or the whole week, tick off what's in the pantry by themselves and say so. **Pantry** in the library opens it as a list, with what's used up and what's past its date.
- **Schedule.** In a recipe with timers, **Schedule** works back from when you want it ready, say 8:00 on Sunday for a sourdough, and shows when to start each step. Steps without a timer count as 5 minutes, which you can change.
- **Reminders.** The schedule can remind you of each step in your browser while the page stays open. Admins can have the reminders sent to their phone by ntfy, Telegram or email (the alerts set on the Admin page), even with Browsy closed.
- **Photos from the recipe.** A recipe's `image:` can name a photo in the library folder (`photos/bread.jpg`), and the library card shows it.

### Photos, films and audiobooks

Photos by date and on a map, frames on hover, chapters, and audiobooks.

- **Photos by date.** In a folder of photos, the photos button shows every photo in it and the folders inside it by the date it was taken, newest first, grouped into days and into events: photos less than a day and a half apart, like a trip's, stay together. A photo that doesn't say when it was taken goes by the file's date. Only folders you may open are looked in. Click a photo to see it, and the arrow keys go through them all in order. What each photo says is read once and remembered, so a big folder only takes a while the first time.
- **Photos on a map.** **Map** shows where the photos were taken. Photos close together are one marker with their number; click it to zoom in, and click a photo to open it. Zoom with the wheel, by pinching or with the buttons, and drag to move. Browsy fetches nothing from map sites, so the photos sit on lines of latitude and longitude with a scale, and a link opens the area in OpenStreetMap. Share links never show it.
- **Frames on hover.** In the grid, moving the mouse across a video shows frames from through the video, start to end. They're made once and kept, like thumbnails.
- **Chapters.** Films and audiobooks with chapters (MP4, M4B, M4A, MOV, MKV and WebM) show them as marks under the player, with the chapter playing and a list to jump to.
- **Audiobooks.** `.m4b` files play in the music player, with their chapters. **Speed** plays from 0.75× to 2× (remembered), and the **sleep timer** stops playing in 15, 30, 45 or 60 minutes, at the end of the chapter or at the end of the book. Long books carry on where you stopped, as before.
- **Fix:** carrying on where you stopped sometimes started from the beginning when the browser already knew the file.

### Documents

Notes that link to each other, and tools for PDFs.

- **Linked notes.** In Markdown notes, `[[Note name]]` links to another note, found by its name in any folder: `[[Note name|other words]]` shows other words, `[[folder/Note]]` picks one in a given folder, and `[[Note#Heading]]` opens it at that heading. Links to notes that don't exist yet are shown dimmer; tap one to create the note and start writing. Notes are looked for in the note's folder and the folders inside it; put an empty file named `.notes` in a bigger folder to link notes across all of it. Only notes you can open are ever listed.
- **Linked from.** Under each note, the notes that link to it, with the line that does.
- **Find a note.** **Ctrl+K** (Cmd+K on a Mac), or the notebook button, finds a note by a few letters of its name; Enter opens it, or creates it when there's none.
- **Link as you type.** In the editor, typing `[[` offers the names of your notes.
- **PDF tools.** From a PDF's preview or its menu: turn, remove and reorder pages (drag them, or use the arrows), add pages from other PDFs, split a PDF by ranges of pages or into single pages, and fill in its form (text, tick boxes, lists and choices), optionally flattened so the answers can't be changed. Select several PDFs and **Merge PDFs** puts them together. The result is always saved as a new file next to the original, which is never changed. Everything happens in your browser; the PDF tools are downloaded the first time they're used.

### Files and sharing

Ask people for files, see how your links are used, find things again with tags and smart folders, and compare versions.

- **Request files.** “Request files…” in a folder’s menu makes a link that lets people without an account send you files. They see only a title, never what is in the folder, and nothing they send replaces anything: a name already used gets a number. They can give their name, and their files go into a folder by that name (or get it in front of each file’s name). Set when the link ends, the largest file, how much it takes in all, and a password. Files count toward your space, and the link stops working if you can no longer change the folder. Manage these links under **Shares**.
- **How your links are used.** Shares and the Share dialog show when each link ends, and how often it was opened and downloaded, with the last download (thumbnails don’t count). Change when a link ends right there.
- **Emails about your links.** Tick “Email me when someone opens this link”, or for an upload link, when files are uploaded (“3 files were uploaded to …”). Several uses at once make one email, and you get at most one an hour per link. This needs email set up on the server and an address in your account.
- **Tags and colours.** Give any file or folder your own tags and one of seven colours: in the details panel, from “Tags and colour…” in its menu, or for several selected items at once. Colours show as a dot and tags as small labels in the file list. Only you see yours.
- **Search by tag.** Type `tag:holidays` (or `#holidays`, or `label:red`), choose a tag or colour in the search filters, or type the start of a tag. New filters: a year, between two dates, and under 1 or 10 MB.
- **Smart folders.** “Save search” keeps a search with its filters under a name (“Photos from 2025”, “PDFs over 10 MB”). It shows in the sidebar and on the home page, and always lists what matches now.
- **Compare versions.** In Versions… of a text file, pick two versions (or one and the file as it is now) and see what changed, side by side or as one list. Compare shows text files side by side too.
- **On phones**, a folder's less used buttons (favorite, grid view, new folder, new text file, who can use it) are under **⋮**, so the bar has room for the notes, recipe and photo views.
- **Fix:** two uploads of the same name finishing at the same moment with “Keep both” could overwrite each other; now one always gets a number.

### Home-server care

Early warnings for wearing disks, a check that your backups really match, and what fills each disk.

- **Disks that are wearing out.** Browsy now watches whether a disk's bad sectors keep growing. When the reallocated or pending sectors rose over the last 30 days, the disk shows a warning in plain words ("Reallocated sectors rose from 8 to 24 in the last 30 days: the disk is wearing out; keep your backups current") and you get one alert, and another only if they grow further. A few old bad sectors that stay the same don't warn.
- **Bad sectors over time.** A disk's Health page shows its reallocated, pending and uncorrectable sectors as charts over 30 days, 90 days or a year, next to the temperature, with how much each grew ("Up 16 in 90 days, about 5 a month").
- **Backup check.** Each scheduled copy can be checked against its original: every file is looked for on the copy, and a sample (the newest files and some at random) is read on both sides and compared byte for byte, which catches a copy that went bad on the disk. You see the files missing on the copy, those that differ, and in a mirror those the original no longer has. **Check now** is on each scheduled copy in Admin; every copy is also checked once a week, with a report by email when alert email is set up. The check never changes anything, and a disk that isn't connected is never read.
- **What's on each disk.** A disk's Space page shows how its space is shared between videos, photos, music, documents, archives, backups and everything else, as a bar with sizes and percentages. Scheduled copies, Backup and Time Machine folders and backup files (.bak and the like) count as backups, and only once.

## [1.10.0] - 2026-12-11

A big release: code in colour with a Format button, spreadsheets as tables, photo details, a music player and subtitles, e-books and comics, fonts, contacts, calendars, GPS tracks, patches and notebooks, a recipe library with import from a link, and 3D models.

### Code

Code looks like code everywhere, and the editor can tidy it.

- **Colours in the preview.** Code and settings files show in colour when you open them, as in the editor, with line numbers and **Ctrl+F** to search. Arrow keys move inside the file instead of jumping to the next one.
- **Format.** In the editor, **Format** (or Shift+Alt+F) tidies the layout of JavaScript, TypeScript, JSON, CSS, SCSS, Less, HTML, Vue, YAML, Markdown and GraphQL files. It keeps the file's own style: tabs or spaces, semicolons, single or double quotes. JSON is laid out one value per line and its numbers stay exactly as written. A file with a mistake isn't changed, and you're told the line. Formatting is one change, so Ctrl+Z undoes it, and it works while others edit the file live. The formatter is downloaded the first time someone uses it, so the app isn't any bigger for everyone else.
- **Logs** show errors in red, warnings in amber, info in blue and debug lines dimmed, with the time set apart.
- **Diffs and patches** show added lines in green and removed lines in red.
- **More files open as text**, in the editor and the preview, and are found by what's in them in search: Lua, Swift, Dart, R, Perl, PowerShell, batch files, Scala, Groovy and Gradle, Haskell, Clojure, Lisp, Scheme, Julia, Fortran, CMake, Visual Basic, Pascal, Erlang, Elixir, Elm, Crystal, D, Tcl, F#, OCaml, Verilog, VHDL, Sass and Less, Vue, Svelte and Astro, LaTeX and BibTeX, Protocol Buffers, GraphQL, Terraform, Nix, Gherkin, diffs and patches, emails (`.eml`), `.editorconfig`, `.gitignore` and other settings files, JSON5 and JSON with comments, GeoJSON, notebooks (`.ipynb`), GPX and KML, subtitles and lyrics (`.ass`, `.lrc`), playlists (`.m3u`, `.pls`, `.cue`), reStructuredText, AsciiDoc and Org. Files known by their name open as text too: `Makefile`, `Dockerfile`, `Gemfile`, `Jenkinsfile`, `Caddyfile`, `Procfile` and others. Most of them are in colour.

### Spreadsheets and photos

Spreadsheets as tables, and what the camera wrote in a photo.

- **CSV and TSV as tables.** A `.csv` or `.tsv` file opens as a table, with **Text** beside it to see the file as written. Browsy works out whether values are separated by commas, semicolons, tabs or bars, and reads files saved by older Excel versions with their accents intact. Click a heading to sort (numbers as numbers, also written with a decimal comma), type to filter the rows, and turn **First row is headings** off when the file has none. Large files stay smooth: only the rows on screen are drawn. The editor shows the table beside the text too.
- **Photo details.** **Details** (ⓘ) on a photo shows when it was taken, the camera and lens, the exposure (aperture, shutter, ISO, focal length and its full-frame equivalent, flash), the size in pixels and megapixels, and the caption, author, copyright and editing app when the photo says them. Read from JPEG, HEIC, PNG, WebP, TIFF and camera RAW files, without loading the whole file.
- **Where it was taken.** When a photo has a location, its coordinates and altitude are shown with links to open them in OpenStreetMap or Google Maps. Browsy draws no map itself, so nothing is sent to a map service until you click. Share links never show a photo's location.

### Music and films

Music and films.

- **A music player.** A song opens with its cover, title, artist, album and year, read from the file's tags (MP3, FLAC, Ogg, Opus, M4A and WAV). A song without a cover shows the folder's `cover.jpg` or `folder.jpg`.
- **Play a folder.** When a song ends the next one in the folder plays, so opening the first song plays the album. **This folder** lists the songs with their track numbers and lengths; tap one to play it. **Shuffle**, **Repeat** (the folder or one song), and Back and Next buttons, which also work from the phone's lock screen and the keyboard's media keys.
- **Lyrics.** Lyrics in the song's tags are shown under **Lyrics**. A `.lrc` file next to the song (same name) is shown in time with the music, the line being sung picked out; tap a line to jump there.
- **Song details.** **Details** (ⓘ) on a song shows its tags and the audio quality: format, bitrate, sample rate, bit depth, mono or stereo, and length.
- **Subtitles.** A video plays with the subtitles next to it: `Film.srt`, `Film.en.vtt`, `Film.pt-BR.ass` and so on for `Film.mp4`. SubRip (`.srt`), WebVTT and SubStation Alpha (`.ass`, `.ssa`) are understood, also in the older Windows encoding. They're named by their language and chosen from the player's subtitles menu; those in your language are switched on.
- **Carry on where you stopped.** Videos longer than 10 minutes and audio longer than 20 (audiobooks, podcasts) start again where you left them, on that device, with **Start over** to go back to the beginning.
- **Fix:** several uploads to a home folder at once (as the sync apps send them) could now and then together go a little past its space limit.

### Books, comics, fonts and more

Books, comics, fonts, contacts, calendars, maps, patches and notebooks open as what they are.

- **E-books (EPUB).** Read a book in Browsy: chapter by chapter, with its contents, its pictures, and links between chapters. Dark, sepia or white pages and larger or smaller text (remembered). The arrow keys, Page Up/Down and Space turn the page, and on to the next chapter at the end of one. The book opens where you stopped. The book's own styling is left out so every book reads alike, and nothing in it can run.
- **Comics (.cbz).** Page through a comic: tap or click the sides, swipe, or use the arrow keys; jump with the slider. **Two pages** side by side (the cover alone first), **Fit width** for tall pages, and **Right to left** for manga (switched on by itself when the comic says so). Series, number and title come from the comic's ComicInfo.xml. The comic opens on the page where you stopped.
- **Covers in the grid.** Comics show their first page and e-books their cover as thumbnails.
- **Fonts (.ttf, .otf, .woff, .woff2).** A font shows its name in its own letters, a sample at six sizes (type your own text), the alphabet, figures and accents, every character it has, and its version, designer, copyright and licence.
- **Contacts (.vcf).** An address book exported from a phone or mail app opens as a list of contacts with their photos, to search and open: phone numbers and e-mail addresses to tap, addresses with a link to the map, birthdays and notes. vCard 2.1, 3.0 and 4.0.
- **Calendars (.ics).** A calendar opens as an agenda, by month and day: what's coming up or everything, with times in your time zone, places, notes, and repeating events (every week on Monday and Wednesday, every year…) worked out for the next two years. Searchable.
- **GPS tracks and places (.gpx, .kml, .geojson).** A run, ride or walk shows its distance, time, moving time, speed, climb and height, the track drawn from above with its start, end and places, and the height along the way (move over it to see where you were). Browsy fetches nothing from other sites, so there is no map underneath; a link opens the area in OpenStreetMap.
- **Patches and diffs (.diff, .patch).** **Changes** shows each file changed, with lines added and removed, before-and-after line numbers, and parts you can fold away.
- **Jupyter notebooks (.ipynb).** A notebook shows its text, its code in colour, and what the code printed: tables, charts and pictures, and errors. Nothing in it runs.
- Each of these has **Text** beside it to see the file as written. Contacts and calendars are found by what's in them in search.

### Recipes

More for recipes.

- **A recipe library.** In a folder of recipes, the chef's hat button shows them as cards: photo, title, time, servings and tags, from that folder and the folders inside it. Find a recipe by its name, a tag or an ingredient ("farinha", "chocolate"), or tap a tag to see only those.
- **Import a recipe from a link.** **Import from a link** in the library reads the recipe on a web page (most recipe sites describe theirs in a way Browsy can read) and saves it as a `.cook` file, with its photo next to it. Ingredients are marked in the steps that use them, so servings and units work at once. Browsy only fetches from the public internet, never from addresses on your own network.
- **Baker's percentages.** In a recipe with flour, **Baker's** shows each ingredient as a share of the flour's weight, and the dough's hydration. Type the flour you have (say 1000 g) and the whole recipe scales to it.
- **Links at your servings and units.** **Link** copies a link that opens the recipe at the servings and units you chose (`?servings=8&units=metric`).

### 3D models

3D models.

- **3D models (.stl, .obj, .ply, .gltf, .glb, .3mf).** A model opens to turn around and look at: drag to turn, scroll or pinch to zoom, right-drag or two fingers to move. It shows its size (width × depth × height, in millimetres for most 3D prints), its triangles and points, and how many parts it has. **Wireframe** shows how it is built, **Floor** a grid under it, **Z up** turns a model whose top faces the wrong way, and **Reset view** brings it back. OBJ files use their materials (`.mtl`), glTF its textures and other files from the same folder, and glTF animations play. The 3D viewer is fetched the first time a model is opened, so the app stays as quick to load as before.

## [1.9.0] - 2026-12-11

Recipes: Browsy opens Cooklang `.cook` files, the plain-text format Cooky uses, as recipes you can cook from, and edits them with the recipe beside the text.

- **Recipe view.** A `.cook` file opens as a recipe: title, photo, description, time, author, source link and tags, then the ingredients and cookware, and numbered steps with the ingredients, cookware and timers picked out. Switch to **Code** to see the file as written, in colour.
- **Servings.** Change the number of servings and every amount follows, in the list and in the steps. Amounts written as fixed (`@salt{=1%tsp}`) stay as they are. A recipe that says no servings is scaled by ½, 1, 1½, 2…
- **Units.** Show amounts **As written**, in **Metric** or in **US** measures, and oven temperatures in °C or °F. Weights stay weights and volumes stay volumes (turning grams of flour into cups needs the flour's density); hover an amount to see it as written. Your choice is remembered.
- **Shopping list.** Tick off what you have, and **Copy list** copies the rest. The same ingredient used in several steps is added up; in Metric or US, even when the steps write it in different units.
- **Timers.** Tap a timer in a step to start it. Several can run at once, with pause and cancel; when one ends it rings and, on phones, vibrates.
- **Cook.** One big step at a time, with what that step uses and its timers, and the screen kept on. Arrow keys or **Back** and **Next** move between steps.
- **Print.** Only the recipe, black on white, at the servings and in the units you chose.
- **Photos.** `Recipe.jpg` next to `Recipe.cook` is the recipe's photo, and `Recipe.3.jpg` the photo of step 3, as in other Cooklang apps.
- **Editing.** `.cook` files are edited like other text files (live, with others), with colours for the Cooklang marks, the recipe side by side (or as a tab on phones), and buttons that add an ingredient, cookware, a timer, a section, a note, a comment or the title and servings. A new text file named `….cook` starts with a short example.
- Recipes are found by what's in them in search (**Contents**).

## [1.8.0] - 2026-12-07

- **Folder sizes in the file list.** Each folder shows how much it holds, with everything inside it, so you can sort folders by size. The figures come from the index, so they follow changes within seconds, and appear once a disk's first scan is done. A folder with something inside you may not open shows no size.

## [1.7.0] - 2026-12-07

Edit text files together, live, with people who have an account and with people who only have a link.

- **Live editing.** Text files (Markdown, notes, code, settings) open for everyone in them at once. You see what the others type as they type it, with their cursor and name, and their pictures at the top. Changes save on their own a moment after you stop typing, at most every 10 seconds while you keep typing, and when the last person closes the file. The top shows **Saving…**, **Saved**, **Not saved** or **Reconnecting…**. Ctrl+S saves straight away.
- **Nothing is lost.** Earlier versions are kept in **Versions**: one when editing starts, then at most one every 10 minutes. If the file is changed some other way (an app, the network drive) while nobody has unsaved changes, the editor reloads it. If someone does, their text wins and the other version is kept in **Versions**, with a note saying so. If the connection drops, typing carries on and is sent when it's back. If something you typed can't be sent, you can save it as a copy. When Browsy restarts, it saves first and the editors reconnect.
- People who may only read the file see the changes live but can't type.
- **Edit links.** When sharing a text file with a link, tick **Let them edit it**. Whoever opens the link can press **Edit**, type a name, and edit alongside you; others see it as “Maria (guest)”. Their changes are saved under your name, with their name in the activity log, and earlier versions are kept. **Stop editing** on the link turns it back into a read-only link. Only someone who may change the file can make an edit link, and a password on the link is asked first.
- Text files in an older encoding than UTF-8 open in the editor as before, without live editing, so saving doesn't change characters nobody touched.
- The Nextcloud apps now show the space you really use. They counted everything in the disk instead of only your own files, so a 66 MB folder could show as 7 GB.
- **Deleted files** no longer lists files from a disk that isn't mounted. They couldn't be restored or deleted until the disk was back; now they show again when it is.

## [1.6.1] - 2026-12-07

- **Docker shows Browsy as healthy again.** The container's health check always failed, so `docker ps` showed Browsy as `unhealthy` even when it worked. It now asks Browsy itself, and fails only when Browsy doesn't answer or its database doesn't respond.

## [1.6.0] - 2026-12-06

Profile pictures, limits per person and per group, and inviting people without choosing their password.

- **Profile pictures.** In **Account**, choose a picture, then drag and zoom it under the round mask (pinch on a phone). Admins can set or remove anyone's picture in **Admin**. Pictures show in the menu, in sharing and in the Nextcloud apps. Without one, your initials show on a colour.
- **Limits**, under **Limits…** on each person in **Admin**:
  - **Space** for their own files (My files), any size in MB, GB or TB. Their trash, the old versions of their files, and what others add to folders they share count too. Uploads, copies and the apps stop with “not enough space” before going past it. Everyone sees how much they use on the home page and in **Account**.
  - **Largest file** they may upload or make.
  - **Download and upload speed**, for all their transfers together, in the web app and the apps.
  - **Sharing with people** and **share links** on or off. Turning links off also stops the links they made.
  - **Share link rules**: links must have a password, and last at most a number of days.
- **Group defaults.** Set the same limits on a group in **Admin → Groups**. A limit set on the person wins; someone in several groups gets the most generous value. Admins are never limited by groups, and can always share.
- **Account end date.** After it, the person can't log in, and their apps and share links stop; their files stay. Change the date to let them back.
- **Invite links.** Add a person without a password: Browsy makes a link where they choose their own. It works once, for 7 days. Copy it, show it as a QR code for their phone, or have it emailed when email is set up (**Admin → Alerts**). Make a new one or cancel it from their card.
- **Password reset links.** For someone who forgot their password, an admin makes a link the same way. Their old password keeps working until they use it, and using it logs them out everywhere else.
- **Forgot password?** on the login page, when email is set up: people with an email address get a link that works for an hour. Requests are limited, and the page never tells whether an account exists.
- **Email address per person**, set by them in **Account** or by an admin.
- **The Nextcloud apps follow the limits.** Tested with the desktop client: a folder over its space shows “exceeds the quota for the folder” and waits for room, a file over the largest size is skipped for a day instead of retried in a loop, and uploads running side by side can't together pass the limit. The apps' share screens ask for the link password and expiry the person's rules need, and hide what they may not share.
- Not limited yet: scheduled copies between disks, and downloads through public share links.
- The Nextcloud apps and the network drive no longer get a false “wrong password” when they send many requests at once.
- Browsy no longer refuses folders when `BROWSY_DISKS_ROOT` or `BROWSY_DATA` is a relative path such as `./disks`.

## [1.5.0] - 2026-12-06

A network test: see how fast each place you use Browsy from reaches it.

- **Network test**, in the menu and among the tools on the home page, for everyone. It measures latency, jitter, download and upload between your browser and Browsy, the way you are connected right now: home network, Tailscale or a Cloudflare tunnel.
- **The details from both sides.** What Browsy sees (your address, the route, HTTPS, the Cloudflare data centre and country, the Tailscale user) and what your browser tells (system, browser, HTTP version, screen, time zone, its own network estimate). Your location comes from your browser if you allow it, or else the country from Cloudflare.
- **Save a result** with a label such as “Office wifi” to compare places later. Each person keeps their last 50; admins can see everyone's. Nothing is kept unless you save it.
- Test traffic doesn't count in the traffic statistics. Each person may move up to 16 GB in 10 minutes, so the test can't be used to fill the server's connection.

## [1.4.0] - 2026-12-06

Everyone sees their own files, the disks and what is shared with them, as in Nextcloud. And sharing with people.

- **A simpler top level.** In the web app and the Nextcloud apps, each person sees their own files (My files), the disks and spaces they can open, and the folders shared with them, each by its own name. The folder with everyone's home folders is gone from the list for people who aren't admins, and so are disks they can only partly open: the folders open to them are listed instead. Old links and paths keep working.
- **Admins choose to see the home folders.** Off by default: **Account → Show the folder with everyone's home folders**.
- **Share with people.** Share a file or folder in My files with other people or groups, to look at or to change: **Share…** in its menu, or the share button in the Nextcloud apps. Shares you made are listed under **Shares** (the old Share links page), where you can stop them.
- **Shared folders are yours to arrange.** Rename one or hide it from your top level, in **Shared with me** on the home page or in the Nextcloud apps (where deleting it hides it). It changes nothing for anyone else, and the original's owner renaming it doesn't rename it for you. A name already taken gets the owner's name added, like “Photos (ana)”.
- **Web app, apps or both, per person.** In **Admin**, choose for each person: the web app and the apps, the web app only, or the apps only. With apps only, the website just lets them manage their account and approve the login of a new phone or computer. Admins can always use both.
- Over the network drive, write access to a shared folder no longer lets someone delete or move the folder itself, as in the web app.

## [1.3.0] - 2026-12-06

The Nextcloud phone apps, for real: tested on Android and iPhone.

- **Nextcloud phone apps work.** Logging in finishes on Android (it stayed on “complete login in your browser”), and the iPhone lists your files (it showed an empty folder). After approving, a **Back to the Nextcloud app** button returns to the Android app.
- **Auto upload.** With home folders, what the apps make at the top level, such as the auto upload folder (Photos, InstantUpload), goes into My files, and the apps show My files at the top level beside the disks.
- **Deleted files in the apps.** The apps’ trash screen shows Browsy’s trash: restore, delete for good or empty it. As in the web app, you see what was deleted from folders you can change.
- **Versions in the apps.** List, open and restore the kept versions of a file.
- The apps’ profile shows the space of the disk with My files, and their Recent view lists files changed in the last two weeks.
- Features Browsy doesn’t have (notifications, activity, avatars) are skipped quietly by the apps.
- **Log in with a password manager on Android.** Bitwarden and others recognise the username, password and code fields, and switching to one to copy the code no longer sends you back to the password step.
- Each step of a Nextcloud app login is in the server log (`docker logs browsy`), to follow an app that gets stuck.

## [1.2.0] - 2026-12-06

Spaces, and safer to expose after a full security review.

- **Spaces.** Admins make folders at the top level, beside the disks, for a family or a project, under **Admin → Spaces**. Give access to them like any folder. Renaming one keeps its access and share links; a deleted one is kept on the server for 30 days.
- **Remove old folders from the list.** An empty folder left behind by an old mount (shown as *Not connected*) can be removed from its page in **Health & space**.
- **Install guide for any machine** (docs/install.md).
- **Confirm it’s you.** Adding a passkey, an app password, an authenticator or a Nextcloud app asks for your password again if you haven’t given it in the last 10 minutes.
- **Logged-in browsers.** Account lists where you are logged in. Log out any one of them, or all the others. A login now lasts at most 90 days, so everyone logs in once more after this update.
- **About page.** The version, when it was built, how long it has been running, and for admins the machine, its memory and disks, and Browsy’s traffic.
- Authenticator codes work only once. An admin’s password reset also removes that person’s app passwords.
- People only see files, folders, events, sizes and share details from folders they can open, everywhere: sync apps, compare, duplicates, favorites, folder sizes and share links.
- Copied and restored files keep their folder access, and deleted folders take their share links with them.
- Limits on what a visitor or a user can make the server do: login attempts, uploads, archives, documents being indexed and WebDAV requests.
- Email alerts need an encrypted connection to the mail server (port 465 or 587 with STARTTLS).
- Copying a folder that holds links to other folders over the network drive is refused.

## [1.1.0] - 2026-12-05

A step towards replacing Nextcloud.

- **Favorites, recent files and “Shared with me”.** Star files and folders; favorite folders are in the sidebar, and the home page lists favorites, what you opened, uploaded or edited lately, and the folders shared with you. Stars set in the Nextcloud apps are the same favorites.
- **File versions.** When a save replaces a file (the editor, the network drive, the sync apps), the old one is kept for 30 days. **Versions…** in a file’s menu opens, downloads or restores one.
- **A real code editor.** Syntax highlighting for common languages, search and replace (Ctrl/Cmd+F), line numbers for code. Markdown keeps its toolbar and preview.
- **Share into Browsy from your phone.** On Android, Browsy appears in other apps’ Share menu: photos, videos, documents and links go to My files or a folder you pick.
- **Scheduled copies.** Admins keep a folder copied to another disk at set times, as a copy or a mirror. Replaced and removed files go to that disk’s trash, and nothing is written to an unplugged disk.
- **Share links from the Nextcloud apps.** Create, change and remove share links from the desktop and phone apps; they are ordinary Browsy share links.
- The Nextcloud apps notice access changes at their next check.
- Fixed: people who aren’t admins couldn’t move or copy files into My files or into folders shared with them.
- How much memory and CPU Browsy uses, and a script to compare it with Nextcloud on your machine (docs/resources.md).

## [1.0.0] - 2026-12-05

Browsy is ready for the whole family.

- **Access per folder, for people and groups.** Give a whole disk or a single folder (no access, read, or read & write) to a person or a group like "Family". A folder's setting covers everything inside it until a folder inside says otherwise, and people see only what they can open.
- **Who can use this folder.** Admins open it from the shield button in Files: who has access, why, and what to change.
- **Groups.** A new tab under Admin: add people, give the group disks and folders, and they all get the same access.
- **My files.** Everyone gets a private folder on the server's own drive. Only they (and admins) can see it.
- **Text and Markdown editor.** Create and edit text files with a formatting toolbar and a side-by-side preview. If someone else saved the file meanwhile, nothing is lost: keep both, replace, or reload.
- **Archives.** Look inside zip, tar, tar.gz and other archives, open or download a single file from them, and extract all or some. Compress files into zip or tar.gz.
- **More file tools.** Duplicate, and properties with folder size and a checksum (SHA-256) to check copies.
- **Home screen icons** look right on iPhone and aren't cut off by Android's round corners.
- **Version and What's new.** The version is shown under Account, and this page tells you what changed after an update.

## [0.9.1] - 2026-12-05

- Windows (NTFS) disks mounted from Browsy stay mounted when the mount helper restarts.

## [0.9.0] - 2026-12-05

- **Mount and unmount from Browsy.** Admins mount a disk read-only or writable, switch between the two, and unmount it so it's safe to unplug. A small helper on the server does the mounting, limited to the disks in its config file, and remembers each disk's state across reboots.

## [0.8.1] - 2026-12-05

- USB disks, internal drives, folders and network shares each get their own icon and label, and folders are listed apart from disks.
- Share links use Browsy's public address when one is set, even when made from home.
- Fixed: the installed app could open its own page instead of a download or a sync app's login.
- Fixed: the selection toolbar didn't fit on phones.

## [0.8.0] - 2026-12-05

- **Sync app with offline files.** The free Nextcloud desktop app (Windows, Mac, Linux) works with Browsy: disks in Explorer or Finder, files downloaded when opened, folders kept offline.
- **Nextcloud phone apps** connect too, with thumbnails and a Media tab of all photos and videos.
- **Safe to publish on the internet:** two-step login can be required from outside home, real visitor addresses behind a proxy, and logins attackers can't use to lock you out.
- Any folder or network share mounted into Browsy can be served next to the USB disks.

## [0.7.1] - 2026-12-05

- Fixed: sync clients could ask for changes twice when a file changed during a check.

## [0.7.0] - 2026-12-05

- **Sync API** for desktop sync apps: file IDs that survive renames and moves, a live feed of changes, and uploads that never silently overwrite another device's work.

## [0.6.0] - 2026-12-05

- **Network drive.** Your disks in Windows Explorer, the Mac Finder, the iPhone Files app and Linux file managers (WebDAV), each device with its own app password.

## [0.5.0] - 2026-12-05

- **Share links:** a read-only link to a file or folder, with an optional password and expiry date.
- **Passkeys:** log in with a fingerprint, face or device PIN.
- **Search inside files:** text files, PDFs and Office documents.
- **Office previews** for Word, Excel and PowerPoint.
- **Similar images:** finds resized and re-saved copies of photos.
- **Activity log** with filters and CSV export.

## [0.4.0] - 2026-12-05

- **Duplicates:** finds files with the same content on any disks, and moves the extra copies to the trash (never the last one).
- **Compare** two folders or two files, and copy what's missing in one click.

## [0.3.0] - 2026-12-05

- **Disk health:** hourly SMART checks with a plain verdict (healthy, warning, failing), temperature, age and history.
- **Alerts** to your phone or email when a disk starts failing, runs hot, fills up or disconnects.
- **Space:** a map of what fills each disk, and a forecast of when it will be full.

## [0.2.0] - 2026-12-05

- **Search** across every disk as you type, ignoring accents, with filters for type, disk, size and date.
- **Thumbnails and grid view** for photos, videos, PDFs and album art.

## [0.1.0] - 2026-12-04

The first version: a file manager for a home server's disks that installs as an app on phones and computers.

- Accounts, with an admin who chooses who can use each disk, and optional two-step login.
- Browse, preview (images, video, audio, PDF, text), upload files and folders, download, rename, copy and move.
- A trash on every disk, and live progress for uploads and copies.
