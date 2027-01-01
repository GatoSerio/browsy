# AI agents

An AI agent such as Claude can look through your library and help you put it in order: find what lacks a year, spot a genre written in three ways, suggest the right author, or make a playlist for the evening.

Browsy has no AI of its own and sends nothing anywhere. It opens a door, and the agent you already use comes in with a key you made. The door is an [MCP](https://modelcontextprotocol.io) server at `/mcp`, and it is off until an admin turns it on.

## What it can do

| | At once | Only suggests |
|---|---|---|
| **Music** | Look at songs, albums, artists, genres and what is missing. Make playlists and change yours. Add favourites and stars. Play on a device of yours that has Browsy open, pause, skip and set the volume. | Details of a song: title, artist, album, album artist, genre, year, number, disc, speed. One name for an artist or genre written in several ways. |
| **Books** | Look at books, authors, series, what you read and when, and what is missing. Ask the catalogues you chose, such as Open Library. Make shelves and change yours. Put books on your list of what to read, say that you finished one, and give stars. For admins: see books that are here twice. | Details of a book: title, authors, series and number, year, language, publisher, ISBN, description. One name for an author, series or publisher written in several ways. |
| **Highlights in books** | Read and search the passages you highlighted, your bookmarks, and your notes on them, in one book or in all. Write a note on one, below what it says already. | Nothing. |
| **Movies** | Look at films, series, episodes, who is in them, what you watched, and what is missing. Put films on your list of what to watch and among your favourites, say that you saw one, and give stars. Play one on your TV, pause, go to a minute and set the volume. | For admins: which film or series something is. Another name or folder for a file, inside its library folder. |
| **Files** | Find files by name, kind, place, size or date. See what is in a folder, what fills it, and what is here twice. List photos by when they were taken, or by occasion. Put your own tags and colours on files, and add favourites. | Another name or folder for files and folders. |
| **Calendar** | See what is in your calendars and those shared with you, and when. Add events, also ones that repeat, with reminders. | Another title, time, place or notes for an event, or to take it out. Of one that repeats, one time or all. |
| **Tasks** (with Calendar) | See your lists and what is to do. Add tasks, make a list for them, and tick them off or back. | Another title, day, priority or notes for a task, or to take it out. |
| **Contacts** | Find people, see whose birthday comes, and who seems to be there twice. Add contacts. | Other details for a contact, to take it out, or to merge those that are the same person. |
| **Notes** | Find and read your notes, and see what links to one. Write new ones, and add at the end of one. | Other words for a part of a note. |
| **Recipes** | Find and read recipes, meal plans and the pantry. Write new recipes and meal plans. | Other words for a part of a recipe or a plan. |
| **Shares** | See what you share: links, links to send you files, people and groups, and calendars, and what is worth a look. For admins: what everyone shares. | Nothing: it only looks. |
| **Disks and copies** | For admins. See how each disk is and how fast it fills, how the scheduled copies went, what the last check of each found, and which disks nothing is copied from. | Nothing: it only looks. |

Whatever its key is for, an agent can also look in all those parts at once, tell what is new and what you used last, and see how things stand: Browsy's version, what the key may see, and when each disk was last looked through.

Stars, favourites, and what you read or saw are your own, and nobody else sees them change. A film you saw on a day you name goes in your diary, and to Trakt if you use it, as stars do. What you listened to can't be made up: it counts only by playing it.

It can't delete or share anything, or touch people, access and settings. It moves nothing by itself, and it doesn't get what is in your files, unless you let it see pictures or choose Notes, Recipes or Highlights in books.

**Calendar, Contacts, Notes and Recipes hold what you wrote**, so they are off for a new key until you tick them. There the agent reads everything, not only names, and that goes to the company that runs it. Notes are all the Markdown files you can open (`.md`), wherever they are, and Recipes are the `.cook` files with `Meal plan.md` and `pantry.conf`. You can't limit an agent to one folder of them. Contacts are other people's details: think of them too before you tick it. What it writes never replaces anything, and when it adds to a note, or you accept a change, the earlier one stays in **Versions**.

**Highlights in books** is off too, also for a key that has Books. There the agent reads the passages you marked and what you wrote on them, and that goes to the company that runs it. It sees only yours, in books you can open. It can't highlight anything or remove a highlight, and what it writes in a note never takes the place of yours.

**Shares, and Disks and copies** are off for a new key too. The agent is never told a link's address, as anyone with it could open what it leads to. It can't stop a link, start a copy or test a disk: you do that, in **Shares**, **Disks** and **Admin**. Someone who stops being an admin takes Disks and copies away from their agents too.

An agent sees what the person who made its key sees, and never more. If you can't change a folder, neither can what your agent suggests.

## Turning it on

1. An admin opens **Account**, **AI agents**, and ticks **Let AI agents in**.
2. Each person who wants one gives the agent a name, chooses what it may see: Files, Calendar, Contacts, Notes, Recipes, Shares, Disks and copies (admins), Books, Music, Movies, Highlights in books, and presses **Make a key**. Browsy may ask for your password first.
3. Copy the address and the key. The key is shown once.

The pencil beside a key changes what it may see. The key stays the same.

**Claude, on the web, a computer or a phone:** Settings, Connectors, Add custom connector. Give it the address, choose to sign in with an API key, and paste the key.

**Claude Code:** the command to run is shown with the key.

**Others:** any agent that takes a remote MCP server over HTTP works with the address and the header `Authorization: Bearer` followed by the key. `X-Api-Key` works too.

Claude and most others come in from the internet, not from your phone or computer. Browsy's address has to open from outside your home, over HTTPS. Claude Code runs on your computer, so for it an address at home is enough.

To shut an agent out, revoke its key in **Account**. An admin who unticks **Let AI agents in** shuts them all out.

## Letting it see pictures

Some files have a name that says nothing: `scan0012.pdf`, `VTS_01.avi`. With **Pictures and first pages too** ticked, an agent can ask to see a little of a file, instead of getting all of it:

- **Films and videos:** nine moments, spread from beginning to end, in one picture.
- **Photos:** a small copy, or a larger one to read what is written in it.
- **Books:** the cover and the first pages of a PDF, or the first words of an EPUB, where the title, author, year and ISBN are.
- **Documents:** a page of a PDF, large enough to read, or the first words of a letter or a note. Not settings files, which may hold passwords.
- **Music:** covers. It can't hear a song.

**Where a photo was taken** is told only with this ticked too, as it may be your home.

It is off for every key until you tick it. What the agent sees goes to the company that runs it, so leave it off if your files hold things you wouldn't send them. The agent sees only files you can open, in the parts of Browsy its key is for. Browsy makes the pictures as it does for its own pages, and keeps them, so it is light on the server.

## Suggestions

What the agent would change waits in **Suggestions**, in the menu, with the reason it gave. For each thing you see what it says now and what it would say, and you can listen to the song, or open the book or the film, before you decide.

- Untick what you don't want and press **Accept**, or **Refuse** the ones ticked. What you refused isn't suggested again.
- It is done in the background: you can leave the page. What didn't work says why.
- What you accepted can be undone, one or all. What someone changed since is left as it is.
- If something changed after the agent looked, the suggestion isn't applied.
- An agent can check a suggestion before you see it, to learn what Browsy would leave out and why. It can also take back its own while they wait for you, but not what you answered.

Details are kept in Browsy, and your files stay as they are until you save the details inside them yourself, in **Tidy up**. Only a new name or folder touches a file: it moves as you accept, a film with its subtitles and pictures, a folder with all that is in it, and goes back if you undo it. Links, tags and favourites follow it. Nothing is ever replaced. If other people could open a file where it goes, the suggestion says so.

To learn which film something is, the agent asks The Movie Database through Browsy, with the key you gave **Movies**. Nothing else is sent there. For a book it asks the catalogues an admin chose in **Books**, and sends only a title and author, or an ISBN.

What you answered is forgotten after 90 days. What waits for you isn't.

## What to ask

- "Look at my music and suggest years for the albums without one. Leave out those you aren't sure of."
- "Are there genres in my library that mean the same? Suggest one name for each."
- "Make a playlist of an hour, calm, for reading."
- "Play that playlist on the living room computer, quietly."
- "Which of my books are part of a series, and lack it? Suggest the series and number."
- "Which books are missing from the series I am reading? What should I read next?"
- "Are there authors written in more than one way? Suggest one name for each."
- "What can we watch tonight in under two hours, that I haven't seen? Put three on my list."
- "Some films weren't found. Work out from the file names which they are, and suggest it."
- "Go on with my series on the TV."
- "Look for everything I have about Lisbon."
- "What is new since last week?"
- "I finished Emma on Sunday. Four stars."
- "What did I highlight about memory, in any book? Which of it says the same?"
- "Put my highlights of this book in order by subject, and write it as a note." (For the note, its key needs Notes too.)
- "Which trips are in media/Photos? Suggest a folder with a good name for each."
- "Make an album of the best photos of 2024." (It puts a tag on them. To choose by what they show, it has to see pictures.)
- "What fills my disk? Is there something large I haven't touched in years?"
- "Give the scans in Documents/Scans names with the date and what they are, and put them in a folder for each year." (It has to see pictures.)
- "Tag the invoices from this year."
- "What do I have next week? Put the dentist on Friday at ten, and remind me an hour before."
- "Add the school's holidays to the calendar, from this list."
- "Add milk and eggs to the shopping list."
- "What do I have to do this week? I paid the electricity: tick it off."
- "Whose birthday is it this month?"
- "Who is in my contacts twice? Suggest merging them."
- "Put the country code in all the numbers that lack it."
- "What did I write about the garden? Add to that note that the roses were pruned today."
- "What can I cook with what is in the pantry? Make a meal plan for next week."
- "Write this recipe down for six people." (It writes a new one, that Browsy shows as a recipe.)

## Playing on a device

The agent can play music on any device where you have Browsy open. Give the device a name you can say: in **Music**, the button **Play on another device**, then the pencil. A TV with Jellyfin's app for Android TV open counts too, under the name it has. The browser there may want one press on the page before it makes a sound, and a phone with its screen off may not answer.

Films play on the TV only, from where you stopped. A series goes on with the next episode you haven't seen. If an admin set hours for you, the agent keeps to them too.

## Before you do

- **What the agent reads goes to the company that runs it:** titles, names, folders and file names. What is in the files goes only if you let it see pictures, and then a little of the ones it asks for. In Calendar, Contacts, Notes and Recipes all that is written goes, if it asks for it, and in Highlights in books the passages you marked and your notes. Choose only what it needs.
- **It can be wrong.** That is why it suggests, and you decide.
- **Whoever has the key can do what the agent can.** Give it to the agent only, and revoke it if in doubt.
- **Names in your library are written by others**, and so are some notes, and events and contacts that are shared with you. Someone could put words there to trick an agent. Browsy tells agents to take them as data, and what they change still waits for your yes.
- The **Activity log** in Admin says when a key was made or revoked, and what an agent suggested or changed.
