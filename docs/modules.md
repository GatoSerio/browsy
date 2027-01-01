# Modules

A module is an optional part of Browsy: it comes in the image, but does nothing until it is turned on. Off, it has no routes, no background work, no tables and no menu entry.

## Turning modules on

List them in the compose file and restart:

```yaml
environment:
  BROWSY_MODULES: books,music  # one or several
```

An unknown name, or a module that can't start, is logged and left off; the rest of Browsy works as usual. Turning a module off again keeps its data for when it comes back.

| Module | What it is |
|---|---|
| `books` | A library of e-books (EPUB, AZW3, MOBI, PDF), comics (CBZ, CBR) and audiobooks (M4B, MP3). [See below](#books). |
| `music` | A library of songs, played in Browsy and by any Subsonic app. [See below](#music). |
| `movies` | Your films and series, in the browser and in Jellyfin's apps on a TV, a phone or a computer. [See below](#movies). |

## Books

An admin opens **Books** and chooses the library's folders. The files stay where they are unless you [put them in order](#putting-files-in-order), and what is in them is only changed if you [put the details inside](#details-of-many-books).

- **Details** come from the EPUB or M4B file itself. An `.opf` file next to the book wins over them: one with the book's own name, or `metadata.opf` (Calibre) when the folder holds one book. When a file says nothing, as most PDFs, they are guessed from a name like `Author - Title.pdf`. Details typed in Browsy win over all of these, and are kept in Browsy's database.
- **Kindle books** (AZW3, MOBI) are made into an EPUB as they are opened or sent, in a process of its own with limits; the file isn't changed and the EPUB isn't kept. Copy-protected ones, which is most of what Amazon sells, show with their details but can't be opened or converted. Newer or rarer kinds (KFX, `.azw`, `.prc`) aren't read.
- **Comics** (CBZ, CBR) say their details in a `ComicInfo.xml` inside, which most comic programs write. Without one they are guessed from a name like `Saga 001 (2012).cbz`. A CBR is a RAR: Browsy unpacks it to read, in a process of its own with limits, and keeps only its cover. Ones with a password, in several parts, or made by RAR before version 2 don't open.
- **Audiobooks in MP3.** All the MP3s in a folder are one book, and each is a chapter. Folders inside it called `CD1`, `Disc 2` or `Part 3` are part of it. The title is the album in their tags, or the folder's name. They play in the order of their track numbers, or of their names if some have none. An MP3 is a book by itself when it is directly in a folder of the library, alone in its folder, or in one where each names another album. As albums of music would be books too, don't choose a folder with music.
- **One book, several files:** an EPUB, a PDF and an audiobook with the same title and first author are one book. Only if the same people can open them all: everyone sees the same details of a book, so files of different people are books of their own. (Books that were together before 1.36 stay together.) A second file of the same format is a book of its own.
- **Access** is that of the files: people see the books they can open a file of, and only those files. Changing a book's details takes write access to all its files. The details are the same for everyone, so when files of one book are in folders of different people, each sees what the others typed.
- **Shelves** are each person's own.
- **Files that go away** (deleted, or moved out) take the book off the library, but its shelves and typed details are kept for 90 days in case it comes back. A file moved or renamed, in Browsy or outside it, stays the same book. Moved outside Browsy to where it would show to someone new, or be taken from someone, it is a new book.

### Going on where you were

Opened from **Books**, an EPUB, PDF, comic or audiobook remembers where you are on the server, for you alone: start on the computer and go on with the phone. The first page shows what you are in the middle of under **Continue**, straight to where you left, and under **New books** the last ones added. A book and its audiobook go on apart.

One you reach the end of leaves **Continue**; **Mark as finished** does it by hand, and **Forget my place** starts it over. Opened from **Files** instead, the place is kept only in that browser. What you read on an e-reader isn't known here.

### What you read, and what comes next

- **To read**, in a book's window, marks a book for later. **Read or not**, above the books, shows those, the ones you are reading, those you have read, or those you haven't. Opening a book or marking it as finished moves it from one to the other by itself.
- **Stars**, 1 to 5, in a book's window. Press the same one again to take them off. **My stars**, in the sorting, puts the best first.
- **Series.** Each shows how many of its books you have read, and which numbers aren't here. Inside it, **Next to read** opens the one after the last you finished. Browsy's first page shows the next one of each series you have begun, unless you are already in the middle of one of its books.

All of this is each person's own. When two books turn out to be the same and you join them, their stars and marks stay.

### My reading

**Books**, **My reading** adds up your year: the books you finished, by month, how long you read and listened, and on how many days in a row. Only you see it.

- **Set a goal** says how many books you want to read in the year, and shows whether you are ahead or behind.
- A book comes to the list when you finish it in Browsy or on a Kobo, or mark it as finished. The pencil changes the day, for books you read long ago, or takes one off the list. **Add one read elsewhere** is for paper books.
- Time is counted from version 1.34.0 on, while you turn pages or an audiobook plays in Browsy. Pauses of more than 5 minutes on a page don't count, and neither does what you read on a Kobo or in another app.

### Listening

An audiobook plays in Browsy's own player, so it goes on in the bar as you move about, whether it is one file or a folder of MP3s. The bar has buttons for 30 seconds back and on, as do the lock screens of most phones. Your place is kept on the server as it plays. The book's page also has the chapters, bookmarks, the speed, a sleep timer, and how much is left of the chapter and of the book at the speed you chose.

### Finding details online

In a book's window, **Edit details**, **Find online** looks it up by title and author, or by ISBN. **Compare** sets a result beside the book, field by field, cover included: the arrow takes one and pressing again puts it back. **Use all** takes everything and **Only what's missing** leaves what is there. **Other results** goes back to the list, so the cover can come from one and the description from another. Nothing is saved until you press **Save**, and everything can still be changed.

Admins choose where it looks, in **Books**, **Library folders**, **What Browsy asks online**:

| Source | At first | Good to know |
| --- | --- | --- |
| Open Library | on | Free and open. |
| Google Books | on | Often refuses questions without a key. Make a free one in the Google Cloud console: turn on the Books API, then create an API key. |
| Goodreads | off | It stopped giving programs access in 2020, so Browsy reads its web pages: one to three for each book you look up. **Its terms of use don't allow robots**, so turning it on is your choice. It may stop working, or refuse you, at any time. |
| Apple Books | off | E-books, or audiobooks for a book that is only that. Set your country. Has no publisher or language. |
| Audible | off | Audiobooks, with their narrator and series. Uses the service its own apps use, which isn't promised to others. Always asked by title: it has no ISBNs. |

Only the title, author or ISBN you search for is sent, and only when you press **Search**. Browsy does the asking, covers too: your browser contacts none of them, though they see your server's address.

### Putting files in order

**Books**, **Tidy up**, **Put in order** is for admins. It lists where each file would go, and moves only the ones you leave ticked.

- **New books.** Choose a folder to drop them in, such as `Books/_New`: it can be inside the library. Whatever you put there, from Browsy, a network share or another program, shows up here (within a minute on a network disk). The books can be read already; check their details, correct them if needed, and press **Move**. Nothing leaves the folder by itself.
- **The whole library.** The same for the books already in it. If Calibre or another program manages these folders, don't use it: it would lose track of its files.

A pattern says the folder and the name. At first it is:

```
<{author}/><{series}/><{seriesIndex}. >{title}< - {author}>< ({year})>
```

which gives `Arthur Conan Doyle/Sherlock Holmes/05. The Hound of the Baskervilles - Arthur Conan Doyle (1902).epub`. A `/` makes a folder, and what is between `<` and `>` is left out when the book doesn't say it. The fields are `{title}`, `{author}` (the first), `{authors}`, `{series}`, `{seriesIndex}`, `{year}`, `{language}`, `{publisher}` and `{isbn}`.

- **Nothing is ever replaced.** When something has that name already, the file stays and the list says so: it may be the same book twice.
- **What goes along:** files with the book's name (`Dune.jpg`, `Dune.opf`), and the `metadata.opf` and cover of a folder that held only that book, renamed after it. Shelves, details, places, favorites and links follow too. Folders left empty are removed, except ones someone has access to or shared.
- **Access** follows the folder, so a move can change who may open a book. Those are marked, and not ticked at first.
- A file changed in the last minute waits: it may still be arriving.
- Each file stays in its own library folder; new books go to the one you choose. Between two disks a file is copied and checked, and the original goes to the trash.
- An audiobook that is a folder of MP3s moves whole, to a folder with the name the pattern gives. Its files keep theirs. If one can't move, all go back. An audiobook that is one MP3 gets a folder of its own.
- There is no undo. Each move is in the activity log (**Admin**), with where the file was.

### Duplicates

**Books**, **Tidy up**, **Books you have twice** is for admins. It shows, side by side, books that are there more than once:

- **The same file** more than once. All but one are marked for the trash; **Keep one of each identical** does it for all of them.
- **The same ISBN**, or the same title and author: other copies or editions. What they don't agree on is in blue, and nothing is marked until you choose.
- **Almost the same title**, such as one with a subtitle.
- **An e-book and an audiobook** whose titles differ a little: **Make them one book** joins them. No file changes.

What goes, goes to the trash with its cover and details file, and can be restored from there. One file of each format always stays, and files said to be identical are compared to the last byte first. Shelves pass to the book that stays; so does each person's place when the files are identical, and otherwise only that they finished it. If the one that stays is in a folder fewer people can open, the page says so.

**Keep one of each identical** does it for all identical files at once, also those not shown, but not where you chose otherwise.

**Not the same book** (or **Keep them all**) takes them off the list for good.

### What goes on in the background

Moving books, moving copies to the trash, looking details up and saving them don't need the page open. The bar at the bottom says how far it is, and you can stop it there or on the page, where the list gets shorter as it goes. Each book is looked at again just before it changes: one that is no longer as the list showed is left as it is, and the page says why. If Browsy restarts, the rest is not done: start it again, and it does only what is left.

### Details of many books

**Books**, **Tidy up**, **Details** is for admins, and has three parts. Each lists what it would do first.

- **Find online** looks up, one after the other, the books that lack something (or all of them), in the same catalogues as **Find online** in a book. Only sure matches count: the same ISBN, or the same title and author, in the book's language. What a book lacks is ticked; what it says differently is shown unticked. What someone typed is never replaced. It goes slowly on purpose, about a book a second or slower, and goes on after you leave the page or close the browser. What it finds waits in the list until you save it, on any device; **Discard** lets go of it. If the catalogues say it is enough it rests, and gives up after about half an hour: press **Go on** later. A book with nothing new, or not found, is left out for 30 days, unless you tick the box.
- **Save beside** writes the details in a small `.opf` file with the book's name (`Dune.opf` for `Dune.epub`). The book isn't touched. It works for every kind of book, and other programs can read it. For a folder of MP3s it goes inside, with the folder's name. Calibre's `metadata.opf` is never changed: the new file goes beside it, and wins over it here. A chosen cover isn't in it.
- **Save inside** writes the details, and the cover chosen in Browsy, in the book itself. Do it at any time, also long after saving `.opf` files; tick **Then move their .opf to the trash** to be left with only the book. Kindle books, PDFs, comics and audiobooks can't be written yet.

Writing inside changes only the book's own details: the new file is checked, chapter by chapter, against the old one before it takes its place, and the old one is kept for 30 days among the file's versions (in **Files**). If it can't be kept, or the book is protected (DRM), nothing is written.

### Reading

An EPUB opens in Browsy's reader. The **T** button sets how it looks: scrolling or page by page (two pages side by side on a wide screen), six colours or your own, the size and kind of the letters, the space between lines and their length. This is kept in each browser, as a phone and a computer want different sizes. Turn pages with the arrow keys, the wheel, a swipe, or a tap at the side. **Full screen**, at the top (or the F key), leaves only the page and a thin line for how far you are; **Open books in full screen**, under **T**, does it for every book, PDF and comic you open in that browser; on a phone, a tap on it (in the middle, page by page) hides the buttons or brings them back.

The place is kept by the text, not the page: changing the size, the way of reading or the device leaves you at the same words.

- **Highlights.** Select a passage in an e-book and choose one of four colours. Press a highlight to change its colour, write a note or remove it. They need a recent browser to show over the text (Chrome or Edge 105, Safari 17.2, Firefox 140); in older ones they are only in the list.
- **Bookmarks.** The bookmark button marks the page; on a selected passage, **Bookmark** marks that. They are in the list next to the contents, with the highlights, where each can have a note. **Save them as a text file** gives you all of them, with your notes, by chapter (Markdown). PDFs, comics and audiobooks have them too. Only you see yours, on any device. They belong to the file, so they follow it when it is moved or put in order. They show when a book is opened from **Books**, not from **Files**.
- **Search.** The magnifier, or the / key, finds words in the whole e-book, without regard to accents or capitals. Press a result to go there.
- **How much is left.** The bottom of the page says about how long the rest of the chapter takes to read, and the top the rest of the book. It goes by how fast you turn the pages, which each browser learns and keeps to itself; at first it takes 200 words a minute.
- **Read aloud.** The loudspeaker reads an e-book from the page you are on, or from a selected passage, with the voices of your device. The sentence it reads is marked, and the pages turn by themselves. Choose the voice and the speed in the bar below; space pauses. Voices marked "online" send the text to the company that made them, such as Google or Microsoft: Browsy uses one only if you choose it. On a phone, keep Browsy open: the voice stops when you lock the screen or go to another app.
- **What a word means.** Double-click a word, or hold it on a phone, then press **Meaning of**. It is explained in English or Portuguese, from [Wiktionary](https://www.wiktionary.org). Nothing is sent until you press it, and then only that word, by the server. Admins can turn it off in **Books**, **Library folders**, **What Browsy asks online**. There they can also give a contact, a web or e-mail address, as Wiktionary limits programs without one more. It is empty at first: Browsy then says only its own name.

### Shelves

Everyone makes their own shelves, which nobody else sees. Admins can also make shelves **for everyone**, or show one of their own to everyone, and only admins change those. Each person sees on them only the books they can open in **Files**; a shelf with none of those doesn't show at all. Shelves for everyone are also on connected e-readers and in reading apps.

### On a Kindle, by e-mail

A Kindle takes EPUB and PDF books by e-mail. AZW3 and MOBI books are sent as EPUBs, as Amazon wants them. Browsy uses the mail server set in **Admin**, **Alerts**. Each person then saves their Kindle's address in **Books**, **E-readers**, and adds the address Browsy sends from to the approved senders on Amazon's site. A button next to each EPUB and PDF sends it. Details corrected in Browsy go along.

- Amazon takes up to 50 MB, and many mail servers less (Gmail about 18 MB for a book). A bigger one isn't sent, and Browsy says so.
- The book passes through your mail provider and Amazon.
- As the mail goes out in the owner's name, people can only send to e-reader services (Kindle, PocketBook), up to 30 books a day. Admins may use any address.

### On a Kobo or another e-reader

1. On the e-reader, open its web browser (Kobo: More, Beta features, Web browser) and go to your Browsy address followed by `/kobo`. It shows a code.
2. In Browsy, on a phone or computer, open **Books**, **E-readers**, type the code and press **Connect**.
3. The e-reader now lists your books, to download the ones you want.

- A Kobo gets EPUBs converted to its own format (KEPUB) as they are downloaded, by [kepubify](https://github.com/pgaskin/kepubify): faster page turns and progress by chapter. The file on the disk isn't changed. **Plain EPUB** isn't converted, nor are copy-protected books and ones that can't be.
- Details changed in Browsy, and a cover chosen there, are written into the copy the e-reader downloads. So they are in the EPUB made from an AZW3 or MOBI; those files themselves, PDFs and comics (CBZ, CBR) go as they are.
- The e-reader must be able to reach Browsy. One at home can't use a Tailscale address: it needs an address on your own network or a public one.
- Lost it? Revoke it in **Account**, under app passwords. It only ever opened your books.

### A Kobo's own sync

The books on the shelves you choose arrive on the Kobo by themselves when it syncs, and each shelf is a collection there.

1. In **Books**, **E-readers**, under **Kobo, with its Sync button**, tick the shelves and press **Set up a Kobo**. It shows a line that starts with `api_endpoint=`, for that Kobo alone.
2. Connect the Kobo to a computer. In `.kobo/Kobo/Kobo eReader.conf` (a hidden folder; keep a copy of the file), under `[OneStoreServices]`, put that line in place of the one that starts with `api_endpoint=`.
3. Eject it and press **Sync**.

- EPUB, AZW3 and MOBI books go, converted as above. PDFs and comics don't: download those in the Kobo's browser.
- A book taken off its shelves leaves the Kobo at the next sync. One deleted on the Kobo stays away from it, and stays on its shelf here; to have it back, take it off the shelf, sync, and put it back.
- Corrected details and covers reach the Kobo's lists. The text inside a book already downloaded changes only if you download it again.
- Shelves are changed in Browsy. Collections made on the Kobo stay there.
- The Kobo shop and the books bought there go on working: Browsy passes those requests on to Kobo, with the Kobo's own login. It doesn't keep that login, and doesn't tell Kobo about your shelves.
- To go back, put `api_endpoint=https://storeapi.kobo.com` in that file.
- The address holds a password that opens only your books. Revoke it in **Account**, under app passwords. A proxy in front of Browsy that logs addresses logs it too.
- Kobo doesn't document how its sync works, so an update of the Kobo could break this.

**Where you are in a book** goes both ways when the Kobo syncs, and between two Kobos of yours. The latest reading counts, wherever it was.

- **From the Kobo:** how far you read on it shows on the book in Browsy, under **Continue**, and **Read** opens it there. A book finished on the Kobo is finished here.
- **To the Kobo:** read on in Browsy, press **Sync** on the Kobo, and then open the book: it opens at the sentence where the page on your screen started, or a few lines before it. A book finished in Browsy is finished there.
- Sync before you open the book. If the Kobo was closed at an older place and doesn't move, that old place isn't taken as new reading: Browsy keeps yours, and sends it again at the next sync. Once you turn pages on the Kobo, it is the Kobo's place that counts.
- This works for books that reached the Kobo through its Sync button, and not for copy-protected ones.

**Your Kobos** are listed in **E-readers**, with when each last synced. **Remove** only clears one from the list; to disconnect it, revoke it in **Account**.

### KOReader and other reading apps

They use the OPDS catalog, at your Browsy address followed by `/m/books/opds`. **Books**, **E-readers** makes a password for it that opens only your books. An ordinary app password works too. A folder of MP3s downloads as a zip.

Not there yet:

- Details inside AZW3 and MOBI files.

## Music

An admin opens **Music** and chooses the folders. They can be organised in any way: albums and artists come from the tags in the files (MP3, FLAC, M4A, AAC, OGG, Opus, WAV), or from the names of the file and its folders when it has none. The files stay as they are, unless an admin [saves details inside them](#saving-inside-the-files) or moves a [duplicate](#songs-you-have-twice) to the trash. Lyrics are written beside them, when you save some.

- **Covers** are the picture inside the song, or a `cover`, `folder` or `front` picture in its folder. **Lyrics** are those in the tags, or an `.lrc` file with the song's name.
- **Access** is that of the files. To give someone a folder of music, give them access to it in **Admin**, **Users**, to look at. Each person can leave folders out of their own library in **Music folders**.
- **Favourites, ratings, play counts and playlists** are each person's own. They stay with a song that is moved, renamed, retagged or replaced by a better copy, and are kept for 90 days if it goes away.
- **What plays**, and where in the song, is kept on the server: open Browsy on another device and the bar at the bottom shows it, stopped where you left. Apps that keep their queue on the server share it. A file played from **Files** isn't part of this.

### Finding music

- **Filter**, in **Albums** and **Songs**, keeps those of a decade, a genre, a speed (BPM), a quality, or that you never played. **Shuffle these** plays them. An album shows if a song of it matches. Only what the tags say can be found: many files have no BPM.
- **Download**, in a song's menu, saves the file as it is, called `Artist - Album - Title`.
- The names of artists and albums lead to their pages. On a phone, use the ones in the player's full view, or a song's menu.
- **All about this file**, in a song's menu and in the player, shows where the file is and every tag in it, also those Browsy makes nothing of.
- On an artist's page, albums, singles and EPs, and compilations go by the tag for the kind of album that MusicBrainz Picard writes. Without it, six songs or fewer and under half an hour is a single or an EP. **Similar** are artists in your library with the same genres, or on the same songs.

### Putting details right

**Edit** is on an album's page, in a song's menu, and in the bar that shows after **Select** in a song's menu (with Shift, a press selects all between). It is there for people who can change the files.

- What you write is kept in Browsy, for everyone and in music apps. The file isn't changed, unless an admin ticks **Save inside the file too**, so other programs still see the old details. If a tagger later writes that detail in the file, the file is right again.
- With several songs, a field where they differ is empty, and stays as it is unless you write in it. Put `;` between several artists or genres.
- **Find online** asks MusicBrainz and Deezer about the title, artist and album you see there, and shows the answers beside yours. MusicBrainz is often busy: Browsy asks again for some seconds, and says so if it gave up.
- A result from MusicBrainz also gives the song's numbers there, kept when you save, for the songs whose title and artist in the window are the same as the result's (the album's, if that is the same too). They count until you change the title, artist or album by hand, or a tagger writes other numbers in the file.
- **Lyrics**, in a song's menu, looks in LRCLIB. Those of the same length as the song are in green. Saving writes an `.lrc` file beside the song, and keeps the one that was there as a version.
- An admin can turn off each of these places in **Music folders**. They get what is looked for, from the server, and nothing about who asks.

**Tidy up** counts what is missing. **Look them all up**, in the lists without a cover, year, genre or lyrics, asks the same places about one album or song after the other. That can take hours in a large library, and goes on after you leave the page or close Browsy. What it finds waits in the list until you save it, on any device. An album counts as found if its title and artist are the same (and, for one by several artists, the number of songs); lyrics if the title, artist and length are. Only what is missing is filled in, when you press **Save**. What isn't found is left out for 30 days, unless you tick the box. If the places stop answering it rests, and gives up after about half an hour. **Split albums** are songs of one folder with the same album but another album artist, which so show as two albums. **Written in two ways** finds names that differ in capitals, accents, signs, or an "and" and a "the" too many. Press the right one, or **Not the same**, which hides them for everyone.

**Tidy up** is the button with the ticked list at the top of **Books**, **Movies** and **Music**, for those who can use it.

What takes long goes on in the background: looking up, saving what was found, writing inside the files, moving songs you have twice to the trash, and writing names in one way. The bar at the bottom says how far it is, and you can stop it there or on the page, where the list gets shorter as it goes. What you add meanwhile joins it. What didn't work is said beside each thing. If Browsy restarts, the rest is not done: start it again, and it does only what is left.

### Saving inside the files

For admins, in **Tidy up**, **Save inside the files**: it lists the songs with corrections that only Browsy knows, with what the file says and what it will say, and writes those you choose. **Edit** can do it at once.

- It works for MP3, FLAC and M4A (also M4B). Corrections to OGG, Opus, WAV and AAC files stay in Browsy.
- Only the corrected tags, and the front cover if you chose one, are replaced. A tag with the same names in a list (`ARTISTS`), which would now be wrong, is taken out. Everything else is copied as it is.
- Before the new file takes the place of the old one, the two are compared: the sound to its last byte, and every other tag. If anything differs, or the file is made in an unusual way, nothing is changed and it says so.
- The old file is kept among its **versions**, in Files, for as long as versions are kept. That takes as much space as the songs, until they go.
- A file that changed in the last minute is left for later, as a download may still be writing to it.
- In M4A files the speed (BPM) is a whole number.

### Songs you have twice

For admins, in **Tidy up**: songs with the same artist, title and length (two seconds more or less).

- **Twice on the same album**, such as an MP3 beside a FLAC: the best one is chosen to stay, which is a file without loss, and then the one with more detail.
- **On more than one album**: nothing is chosen, as an album without one of its songs isn't whole.
- **Keep the best of each** does the first kind for all of them, also those not shown, except where you chose otherwise. Each is looked at again just before it moves, and left alone if it changed.
- What goes, goes to the trash. Everyone's hearts, ratings, plays and places in playlists pass to the one that stays. Songs taken back from the trash come back without them.
- **Keep them all** hides a group for good.

### Biographies and photos

Off at first. An admin turns them on in **Music folders**, and chooses the language.

- Browsy then asks Wikipedia, Wikidata and Wikimedia Commons about each artist in the library, once and one at a time, and keeps what comes. That is on purpose slow, about 3 artists a minute, as Wikipedia only takes so many questions: a big library takes some hours. An artist whose page you open goes first. Only artists' names are sent, from the server: never who listens to them. Turned off, it is all deleted.
- An artist is found by name among those that MusicBrainz knows. Two can have the same name: **Not them?**, under the biography, lets an admin choose the other, or none.
- Music apps get the photo as the artist's picture, and the biography if they show one.
- Texts are under CC BY-SA, and photos under the licence named beside them.

### Sound

In the player's full view:

- **Next up** is the list. Drag a song by its dots to another place (or press the up and down arrows there). The buttons above save the list as a playlist, or leave only the song that plays.
- **Full screen** shows the song's words large, or its picture. Songs with timed words (in the file, or an `.lrc` beside it) follow the singing.
- **Small player** opens a window with the picture, the words and the buttons, for a computer. Chrome and Edge keep it over the other windows, if Browsy is opened over HTTPS; other browsers open a plain one. It closes with Browsy's page. With the mouse in it, two buttons show on the picture: one goes through the moving pictures of the sound, the other leaves only the picture, with play and pause when the mouse is over it.
- **Sound**, **Tell me when the song changes** shows a notification with each new song while you are in another window, on a computer and over HTTPS. The browser asks you to allow it. Chapters of a book don't count.
- The keyboard button lists the keys. Space, M and Shift with the arrows also work on the pages of **Music**.

**Sound**, in the bar at the bottom (not on phones) and in the player's full view, has the same volume for all songs, songs that blend into each other, and an equaliser, where a sound set by hand can be kept by name. The first goes by the ReplayGain tags that programs such as rsgain or foobar2000 write; a song without them is turned down by a usual amount. This is kept in each browser. iPhones and iPads don't have it: there a web page can't set the volume, and music that goes through an equaliser stops when the screen locks. A Subsonic app is the way to have it there.

**Sound** also says how the bar at the bottom is, on every device: which buttons it has, and what a press on the song opens: the player, full screen or the small player. In a narrow window only the buttons that fit show, and a phone has room for none of these.

**The wave of the song**, there too, draws where a song is loud and quiet along its length, on every device, phones too, instead of a plain line. Browsy makes it with ffmpeg, once for each song and only when it plays where the wave is on; that is about a second of work, and 300 bytes kept. Turned off, it isn't made. Songs kept on a device have theirs without a connection.

### On this device

The round arrow on an album or a playlist, and **Keep on this device** in a song's menu, keep music in the browser, to hear without a connection. **Music**, **On this device** lists it.

- Songs come one at a time while Browsy is open. If it closes, they go on the next time.
- They are MP3 at 192 kbps, about 1.4 MB a minute, converted by the server; an MP3 that is no larger comes as it is. **The files as they are** keeps the originals, for what you keep from then on: not every browser plays every format.
- What you keep stays until you take it off. At the limit you set, 2 GB at first, no more songs come. Albums and playlists follow those on the server: a song added there comes here too.
- When Browsy can't be reached, it opens with this music and nothing else, and becomes all of Browsy again once the server answers. Plays and favourites are sent then, with the time they had.
- It belongs to who is logged in: logging out deletes it, and so does another person logging in on the same browser. Songs that person may no longer open are deleted when the device is online again, looked at once an hour at most. The files aren't encrypted: whoever can use the unlocked device can play them.
- It needs HTTPS. Browsers may clear what a page keeps if the device runs out of room. Safari also does it to pages not opened for 7 days, but not to those on the home screen: on an iPhone, add Browsy there and keep the music from there.

### Music apps

**Music**, **Apps** gives the server address and makes a password for an app such as Symfonium, Amperfy, Feishin, Tempo or play:Sub. Where the app asks for the kind of server, choose **OpenSubsonic** or **Subsonic**, not Navidrome: that one uses a way of its own.

- The password opens your music and nothing else, and is revoked in **Account**, under app passwords. Your Browsy password doesn't work there.
- Apps prove they know the password without sending it, which needs Browsy to be able to read it. So these passwords are kept encrypted, unlike the others, with a key in the file `apps.key` in Browsy's data folder. Back the two up together: without that file the apps need new passwords.
- A song is sent as it is unless the app asks for less (on mobile data). Then Browsy converts it as it plays, a few at a time.

### Sharing music by link

The link button on an album, an artist or a playlist, or **Share** in a song's menu, makes a link for someone without an account. They see the cover and the songs, listen in the browser, and download one song, or all in a zip.

- An album, artist or playlist shows the songs it has when the link is opened, not when it was made. An album or artist whose name you correct in Browsy keeps its links; if a tagger changes the name inside the files, the old link leads to nothing.
- Only songs you can open and may share are there: not those someone else shared with you.
- The link follows the rules of all share links: how long it works, a password, and what an admin allows you. It is in **Shares**, with how often it was opened and downloaded, and can be turned off there.
- Songs play as the files are. If a browser can't play one, the page says so, and it can be downloaded.
- Music apps that can share make these links too, with their password from **Apps**. If the app doesn't say when a link ends, it ends after 30 days. If an admin wants a password on your links, make them in Browsy: apps can't give one.
- For a program: `createShare` at `/rest/createShare` takes the `id` of a song, album, artist or playlist and answers with the `url`. Under `/api/s/<token>/m/`, `song/<id>?download=1` is a song's file and `zip` is all of them.

### Smart playlists and radio

A **smart playlist** chooses its own songs. In **Music**, **Playlists**, **New smart playlist**, say what they have in common: genre, year, BPM, quality, your favourites and stars, when you last heard them, and since when they are here. Say which come first, and how many at most. The window shows what it finds as you change it. In **Songs**, a filter can be kept as one with **Keep as a smart playlist**.

- It is brought up to date when you open it or your playlists, here or in a music app, at most once a minute. With **Any, others each day** it has other songs each day; the round arrow chooses again at once.
- "Heard", stars and favourites are yours. If you show the playlist to everyone, they get the songs it had when you last looked, but for those they can't open.
- Songs aren't added or taken out by hand, here or in apps. **Make it a normal playlist** keeps the songs it has now.

**Radio** plays songs that go with one, for as long as you listen: **Start a radio** in a song's menu, or the radio button on an album, an artist and in the player. It goes by artists, genres, BPM and year, prefers your favourites, leaves out what it already played, and leaves for later what you just heard. It asks nothing on the internet: with good genres in the tags it chooses better. Music apps that ask for similar songs get them chosen in the same way.

### What you listened to

**Music**, **My listening** shows what plays now, what you played and when, and what you played most. A song counts when half of it was heard, or 4 minutes, in Browsy; a music app decides for itself.

- **A year in music** adds up a year: how long you listened, by month and by hour, the songs, artists, albums and genres you played most, and the artists you heard for the first time. The songs of the year can be kept as a playlist. It counts what is still in the library.
- It is yours alone. **Sharing and ListenBrainz** there has a choice to show it to the others, what you played before included. They see only the songs they can open. Admins see no more than anyone else in Browsy, but whoever runs the server can read its database.
- The list starts with version 1.24.0: plays from before, or brought from Navidrome, are only numbers. It stays until you press **Forget what I listened to**, which leaves those numbers.
- With your token from [listenbrainz.org](https://listenbrainz.org/settings/), what you play from then on goes there: the song's title, artist, album, length, number and ISRC, when you played it, and the app's name. If the file has its MusicBrainz numbers (song, album, artists), as taggers such as Picard write them, they go too, and ListenBrainz doesn't have to guess by the names; those of a title, artist or album you corrected in Browsy, and haven't written inside the file, don't. Diaries there are public. What can't go waits, and goes later. The token is kept encrypted, with the key in `apps.key`.
- If Navidrome or another program sends your plays there too, turn that off, or they count twice.
- **Send my favourite songs** sends the hearts you gave, and those to come, as loved. Anyone can see them there. Only songs whose MusicBrainz number is known can go; the window says how many can't. A heart taken out here is taken out there too, but one you gave there by hand to a song without a heart here stays.
- **Bring the playlists made for me** has the playlists ListenBrainz makes from what you play, such as Weekly Jams and Weekly Exploration. An admin turns it on first: **Music**, settings, **Playlists from ListenBrainz**. Browsy asks for new ones every six hours. Each kind is one playlist here, whose songs change with the last one; it has those that are in your library, found by their number, or else by title, artist, and album or length. The hand button makes it a normal playlist, and then, or if you delete it, no other of its kind comes until you untick and tick the choice. Unticked, or disconnected, the playlists stay as normal ones.

### Coming from Navidrome

**Bring from Spotify or another server**, at the top of **Music**, under **Music server**, reads what you have in Navidrome, or another server that speaks Subsonic, and shows what would come before it saves anything:

- how many times you played each song, and when last. Not the day of each time, which the server doesn't tell;
- your favourites (songs, albums, artists) and the ratings of songs;
- your own playlists, in their order. A smart playlist comes with the songs it has now. They are only yours here, also those everyone saw there.

A song is found by its title and artist, and its album or length, so the folders can be others. Those that aren't here are listed, those you played most first. Bring the music itself first, as what is missing is skipped.

You can do it again, for example after using both for some days. Of two numbers of plays the larger stays, and a rating given in Browsy wins. A playlist that came before is brought up to date, unless you changed it here. A favourite you took out in Browsy comes back if it still is one there.

Each person does it with their own username and password there, which is used once and not kept. An admin goes first, as only admins say which server it is. Nothing changes on the other server.

### Playlists from Spotify

**Bring from Spotify or another server** also takes your playlists from Spotify, from a file. Browsy never logs in to Spotify, and doesn't follow what changes there later. Get the file in one of two ways:

- [Exportify](https://exportify.net), a page made by others: log in with Spotify, press **Export All**, and it gives a `.zip` with a `.csv` for each playlist. It has the length and the number (ISRC) of each song, which finds more of them.
- Spotify itself, which is slower: on the [privacy page](https://www.spotify.com/account/privacy/) of your account ask for your **Account data**, and give Browsy the `.zip` that comes some days later. Only the playlists and the songs you like are read from it.

Songs you like there become favourites. As from a server, you see what would come first, with the songs that aren't here: those stay out, as only the names come and not the music. A song is found by its ISRC, or by its title and artist, and its album or length. Spotify's own file has no lengths, so there a song with the same title and artist is enough; one that says it is live isn't taken for the one from the studio. **- Remastered** and **(feat. …)** in a title don't matter.

Later you can bring a file again: a playlist you didn't change here is brought up to date.

### Taggers and downloaders

Programs that change tags or add songs can work on the same folders. On local disks what they do shows within seconds, even when they put the file's old date back. On network disks, or if something is missed, it shows when the program asks for a scan (`startScan`), or twice a day.

If they connect to Navidrome or another Subsonic server, for a scan, playlists or play counts, give them Browsy's address and a password from **Apps**. They do what the person it belongs to can do. A program that uses Navidrome's own interface or its database won't work.

Not there yet: podcasts, internet radio, and sending plays to Last.fm.

## Movies

Turn it on with `BROWSY_MODULES: movies`. Your films and series, to watch in the browser and in **Jellyfin's apps**: Browsy answers those as a Jellyfin server would. The apps keep several servers side by side, so a Jellyfin you have stays as it is, and both can read the same folders.

As admin, open **Movies**, **Choose folders**, and add the folders with your films and series. Each folder shows as a library of its own on the TV. Everyone sees only what they can open in Files. Browsy doesn't touch the files unless asked: an admin can have some moved to the trash or put in order in **Tidy up**, and subtitles can be added beside a film.

It is made to be light: films are never converted. Browsy gives the file as it is, or puts the same picture in another box for the browser, with only the sound made anew if the browser can't play it. That is little work for a small server.

### Films and series

- **A film** has its title and year from the `.nfo` beside it (as Kodi, Jellyfin and most downloaders write), or else from the name of its folder or file: `The Sea (2001)/The.Sea.2001.1080p.mkv`.
- **An episode** is known by its name: `Name S01E02`, `1x02`, `Season 1/02 - Title`. A file with two (`S01E02E03`) is both.
- **A folder called TV, Series or Shows** holds one folder for each series. There, files whose name says no number are taken for episodes too, not for films.

### Posters and descriptions

- What is beside the files comes first: `poster.jpg`, `folder.jpg` or a picture named as the film, `fanart.jpg` or `backdrop.jpg`, `season01-poster.jpg`, `tvshow.nfo`. Programs that write them go well with Browsy, such as Mediarium, Radarr, Sonarr or tinyMediaManager. Jellyfin does it too, if its library has **Save artwork into media folders** and the **Nfo** metadata saver turned on; what it already has is written when you refresh the library's metadata.
- **From The Movie Database (TMDB)**, for what is missing: posters, descriptions, genres and the names of episodes, in your language. An admin turns it on in **Movies**, **Settings**, **Posters**, with a free key from [themoviedb.org](https://www.themoviedb.org/settings/api). Browsy sends titles and years there, or the number of a film, a series, an actor or a collection, and nothing about you or your files. It keeps what comes back, so the TV and your browser never ask it themselves.
- **If it found the wrong one, or none**, an admin opens the film or series and chooses the right one, by its title or by pasting the address of its page at IMDb or TMDB. **Tidy up** lists them.
- With neither, a moment of the film is shown.

This product uses TMDB and the TMDB APIs but is not endorsed, certified, or otherwise approved by TMDB.

### A film's page, and who is in it

- **The page of a film or series** has who made it and who is in it, its original title, when it was first shown, where it comes from, the trailer (on YouTube), its pages at IMDb and TMDB, and every sound track and subtitle of the file. Subtitles that only the apps can show are marked so.
- **Choose someone** to see all that is here with them. Their life, and the films of theirs that aren't here, are asked of TMDB only when you open that part.
- **Collections**: a film shows the others of the same one, such as a trilogy, and which aren't here. **Films**, **Collections** has all with more than one film here.
- **A series** shows its missing episodes in their place, dimmed, and the ones still to come with their date. **Coming soon**, in **For you**, has the next one of each series you follow.
- **To watch** keeps what you mean to see at hand, in **For you**.
- **Your stars**, from half a star to 5: press the same star again for half of it, and again to take them off. Only you see them.

This comes from TMDB, so it needs the key above. After updating Browsy, or turning the key on, it takes a while to be asked for the whole library.

### In the browser

**For you** opens with a large picture of what you were watching, or of what is new, to go on with one press. It has what you are in the middle of, the next episodes, what you mean to watch and what is new. **Films** and **Series** have it all, by name, year, genre or newest, with search. **Hide what I have seen** and **Small posters** stay on until you turn them off, on each device. **Filters** has the decade, the length, the language of the sound and of the subtitles, and who directed it. On a phone all of these are behind one button beside the search, and the rest of what Movies does is under **⋯**. Films play right there, with a choice of sound and subtitles, and the next episode follows by itself.

- Subtitles inside the film show if they are text, and so do `.srt`, `.ass`, `.ssa` and `.vtt` files beside it: `The Sea.pt.srt`. Ones that are pictures (from discs) don't show in the browser; the apps have them.
- Some browsers can't play some films, mostly 4K ones in HEVC. Browsy says so. The app on a TV, or Swiftfin, usually can.
- On a phone, a tablet or a computer, install Browsy as an app from the browser's menu: Movies is in it.

### What to watch

**What to watch**, in **For you**, asks how much time you have and what you are in the mood for, and offers three films or series you haven't seen. **Others** offers three more. It leans towards the genres you give stars to and like, and what is in **To watch**. **For you** also has films close to the ones you liked lately, under **Because you watched**. All of it is worked out from what Browsy already has: nothing is sent anywhere.

### Subtitles

On the page of a film or episode, **Subtitles** adds them beside the file, so that the TV has them too. It needs permission to change the folder.

- **From a file**: `.srt`, `.vtt` or `.ass`.
- **From OpenSubtitles**: an admin puts a key in **Settings**, **Services**, with the username and password of an account at [opensubtitles.com](https://www.opensubtitles.com/consumers). Those **made for this very file** come first. The site lets each account take only some in a day.

Only when someone looks there, Browsy sends the site the film's numbers in TMDB and IMDb or its title, the language, and a number worked out from the file (its hash). Nothing about who is looking.

### On this device

**Keep on this device**, on the page of a film or episode, brings it to the browser or the installed app, to watch without a connection; a series can bring all the episodes of a season you haven't seen. **On this device**, in **For you**, has them.

- It comes as it is if this browser can play it. If not, Browsy puts it in a box it can play, as it does to watch it; one that is cut short then starts again from the beginning.
- It goes on coming while Browsy is open. A phone that locks stops it, and it goes on afterwards.
- Open Browsy without a connection, and it shows what is on the device. Where you were is told to the server once there is a connection.
- They take their whole size, and the browser says how much room there is. They belong to one person: logging out deletes them from the device.
- It needs HTTPS. Those with hours to watch don't have it, as it would play at any hour.

### By link

**Share**, in the menu (**⋯**) of a film, an episode or a series, makes a link for someone without an account: they watch it in their browser or download it. A link to a series shows new episodes as they arrive. It can have a password and an end date, and **Shares** lists it. On an iPhone some films only download.

### Your year

**My year**, in **For you**, adds up what you watched: films, episodes, hours, genres, actors and directors, month by month. A film you see here or on the TV to the end enters by itself. **When I watched it**, in the menu of a film, adds or changes days by hand. Only you see it.

### Trakt and Letterboxd

At the end of **For you**. Each person connects their own.

- **Trakt**: an admin first makes an app at [trakt.tv](https://app.trakt.tv/settings/apps), with `urn:ietf:wg:oauth:2.0:oob` as its redirect address, and puts its client ID in **Settings**, **Services**. Newer apps have no client secret; one that has it needs it there too. From January 2027, Trakt only takes apps whose maker linked a GitHub account to theirs. Then each person chooses **Connect** and types a code at Trakt. From then on, what they see to the end and their stars are sent there: the numbers of the film or episode, when, and the stars. What was seen before goes, or comes, only when they ask.
- **Letterboxd** takes files, films only: download the one for it here, or bring the `.zip` it gives you with your data.

### On the TV

This is for **Jellyfin for Android TV** (also Google TV and Fire TV), and **Swiftfin** on an iPhone, an iPad or an Apple TV.

1. In the app, add a server with the address **Movies**, **Connect a TV** shows: Browsy's own, or with `/jellyfin` at the end if only that gets through.
2. Choose **Use Quick Connect**. The TV shows a code of 6 digits, good for some minutes.
3. In **Connect a TV**, type the code. Browsy says which device is asking, and connects it once you confirm.

If the TV doesn't find the server, look whether something in front of Browsy has a login of its own (Cloudflare Access, Authelia, Authentik): the app can't get past it. **Connect a TV** says so when it notices. Let `/jellyfin/*` through there, as Browsy asks for a login itself, and put `/jellyfin` at the end of the address in the app, or give the TV Browsy's address on your home network, such as `http://192.168.1.10:8080`. At home that is also the shortest way for the films. It works only if the compose file opens Browsy's port to the network (`"8080:8080"`, not `"127.0.0.1:8080:8080"`; see [how Browsy is reached](install.md)).

Without Quick Connect, make a password there and type it on the TV with your username. Your Browsy password doesn't work in these apps. Each TV is listed in **Account** under app passwords, where you can disconnect it.

**Music on the TV.** With the Music module on, and Jellyfin for Android TV open on the screen, the TV shows in **Play on another device** in Music: choose it, and the songs you choose play there, with pause, next, position and volume from where you are. It takes up to 150 songs at a time, plays the files as they are, and a new list takes the place of the one before. The TV has to be connected by the same person. If it doesn't show, close the app on the TV and open it again, and see whether what is in front of Browsy lets WebSocket through ([Installing](install.md)).

### Jellyfin's apps for Windows, Android and iPhone

Those three only show the pages of the server they are given. With Browsy's address, that is **Movies**, and you log in with your Browsy username and password, as in a browser. On Android, iPhone and iPad they show only that and your account, whoever logs in; the rest of Browsy is in the browser as always. If you use another program as your browser anyway, installing Browsy itself as an app gives the same.

### New episodes and films

The bell in **Movies** is for each person to say what they want to be told of: new episodes of the series they follow, new films, and series that are renewed, get a date for a new season, or end (this last one needs the key for TMDB). You follow the series you have watched something of, liked or put in **To watch**. The bell on a series' page changes it for that one.

- **On a device**, turn it on in that same window. The notices come also with Browsy closed. It needs HTTPS, and on an iPhone or iPad, Browsy added to the Home Screen. Logging out there ends them.
- **By e-mail**, if an admin set up e-mail in Browsy and your account has an address.
- They come about 10 minutes after the files, so that a whole season is one notice. You are told only of what you can open.

A notice to a device goes through the maker of its browser (Google, Mozilla, Apple or Microsoft), as with any site. It is sealed, so they can't read it, and Browsy needs to reach the Internet to send it.

### In the calendar

Browsy's **Calendar** shows the episodes of the series you follow on the day they come out, those here and those not. They are in a calendar of their own, **Episodes**, under **From Browsy**: untick it and they don't show, on that device. It only shows there: the apps connected to your calendars don't get it.

### Tidy up

For admins, the list at the top of **Movies**. Each has the films or series it is about, and what to do:

- **Not found** at TMDB, and **Is it this one?** for those found under another title. Choose the right one, or say that it is fine as it is and it isn't shown again.
- **Missing episodes**: shown already, and not here.
- **Here more than once**: the same film or episode in more than one file, side by side, with their size, picture, sound and subtitles. Keep one, and the others go to the trash. What people saw, liked and where they were passes to the one that stays.
- **Without subtitles** (nor sound) in your language, without a poster, a description or a year, episodes without a number, and files that can't be read.

**Put in order** gives films and episodes the right names, each film in its folder and each episode in that of its season, as in `The Sea (2001)/The Sea (2001).mkv`. Change the pattern if you like another. It lists every move first, and moves only what you leave ticked; the subtitles, posters and `.nfo` go along. What people saw, their stars and links stay. What TMDB didn't find, or whose number isn't known, stays where it is. Don't use it on folders that Radarr, Sonarr or another program manages. It goes on in the background: you can leave the page, and stop it there or in the bar at the bottom.

**Make room** offers what was seen and nobody holds on to. Nothing goes by itself. It leaves out what is locked, what is a favourite or in **To watch** of anyone, what someone is in the middle of, an episode that someone who watches the series hasn't reached, and what was seen in the last days (you say how many). **Lock**, there or on the page of a film or series, keeps it from ever being offered.

What goes to the trash takes its own subtitles, pictures and `.nfo` along, and folders left empty. It can be restored until the trash is emptied.

### Hours to watch

In **Settings**, **Hours**, an admin says when each person may watch, such as every day from 18:00 to 21:00, here and in the apps. They still see what there is. Outside those hours nothing plays, and what is playing stops when they end. Admins can always watch.

Someone who also has Files can open a video there at any hour. To keep to the hours, let them have only Movies.

### Only Movies, and nothing else of Browsy

In **Admin**, **Users**, a person can have **Only Movies**. They log in and see Movies and their account: no files, search, shares or other parts. Give them read access to the folders with the films, or they see an empty library.

### Coming from Jellyfin

At the end of **For you**, **Bring what you have seen from Jellyfin** brings the films and episodes you have seen, where you are in the others, and your favourites. An admin does it first, to say which server it is; then each person can, with their own login there, which isn't kept. You see what would come before anything changes, and nothing changes in Jellyfin. What you have watched here since stays as it is.

It finds them by the names of the files, their numbers in IMDb, TMDB and TVDB, or their title and year. What isn't found is listed.

### What it doesn't do

- **Convert the picture.** Whoever plays it gets it as it is, at its full size. On a slow connection a large film may stop to load.
- **Another player.** Opening the film from the TV app in VLC or another player doesn't work.
- Live TV, or watching together.

If something doesn't work on the TV, **Settings**, **Folders** lists for admins what it asked for and Browsy doesn't know.

## Writing a module

A module is a Go package plus, usually, a page in the web app. Adding one must not need changes in the rest of Browsy: if it does, `internal/module` is missing something.

1. **The Go package**, in `internal/modules/<id>`. Its `init` calls `module.Register` with an ID, a name, its migrations and a `New` function. `New` gets a `module.Host` and returns a `module.Running`: routes (served under `/api/m/<id>`, behind the login), admin routes (`/api/m/<id>/admin`), background work, a hook for files moved by Browsy, and routes for devices that can't use the web app (`/m/<id>`, see `DeviceRoutes`). With `Linked` and `LinkRoutes`, people can share its things by link.
2. **One import** in `cmd/browsy/modules.go`.
3. **The page**, in `web/src/modules/<id>`, and one line in `web/src/modules/index.ts`: it shows in the menu at `/<id>` and its code loads when it is first opened. With `GoOn` and `Home` it also adds something to Browsy’s first page: what you are in the middle of, at the top, and what else there is, and with `Always` it does something on every page. `Link` is what a share link of its shows, and `calendar` gives it a calendar of its own, which only shows and each person can turn off. `Check` is how a person hears or sees what an agent's suggestion is about.
4. **For AI agents** ([AI agents](agents.md)), if it helps: `Running.Tools` are what an agent can ask of it, each with a name, a description and its arguments (`internal/module/agent.go`). They run as the person whose key it is. What changes the library isn't done by a tool: it calls `Host.Suggest`, and `Running.Suggests` says how to do each kind of suggestion once the person accepts it, and how to undo it. Only what is the person's own and easily undone, such as a playlist, is made at once. A tool that shows what a file looks like has `Looks`, and answers with `module.Seen`, with pictures from `Host.Picture`: it is only there for keys that may see pictures. A tool with an `Area` is only there for keys let into that part, which gets a tick of its own in **Account** (and a line in `AREAS`, in `web/src/modules/index.ts`).
5. **On another device**, if it has something to play: `play` in its line of `web/src/modules/index.ts` plays the list of ids another device sent here. `Host.Players` are the person’s devices with Browsy open, and `Host.TellPlayer` has one of them play. `Running.Songs` lets another module’s apps play a module’s songs: that is how Movies plays Music on the TV, which it adds with `Host.AddPlayer`.

Rules:

- Start every table's name with `<id>_`, and refer to `users(id)` with `ON DELETE CASCADE`.
- Reach files, the index and people's access only through `Host`. Work that goes through many things belongs in `Queue`: it goes on after the person leaves, shows in the bar at the bottom, and `Work.Request` gives a request with the rights they have at that moment. For a list of things to do one by one, use `internal/module/works`: it counts, stops, joins what is added meanwhile and keeps why each one failed, and `useWork` (`web/src/components/work.tsx`) shows it on a page. `Files` and `Open` don't check anyone's access: filter with `Readable`, `CanRead` or `CanWrite` before showing what came from them. Write files only with `Save`, which keeps the old one as a version. Move files only with `Move`, and delete them only with `Trash`: they check access, never replace or destroy a file, and keep what belongs to it.
- Work on files from strangers that could crash or never end belongs in a command (`Commands`): it runs in a process of its own, without Browsy's settings.
- A module runs inside Browsy with all its rights. There is no sandbox: only compile in code you trust.

The interface is new, and will change as the next modules need it. It is inside `internal/`, so modules can't live in another repository yet.
