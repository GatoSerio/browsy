# AI agents

An AI agent such as Claude can look through your library and help you put it in order: find what lacks a year, spot a genre written in three ways, suggest the right author, or make a playlist for the evening.

Browsy has no AI of its own and sends nothing anywhere. It opens a door, and the agent you already use comes in with a key you made. The door is an [MCP](https://modelcontextprotocol.io) server at `/mcp`, and it is off until an admin turns it on.

## What it can do

| | At once | Only suggests |
|---|---|---|
| **Music** | Look at songs, albums, artists, genres and what is missing. Make playlists and change yours. Play on a device of yours that has Browsy open, pause, skip and set the volume. | Details of a song: title, artist, album, album artist, genre, year, number, disc, speed. One name for an artist or genre written in several ways. |
| **Books** | Look at books, authors, series and what is missing. Make shelves and change yours. | Details of a book: title, authors, series and number, year, language, publisher, ISBN, description. |

It can't delete, move or share anything, open your files, or touch people, access and settings. Movies and Files aren't open to agents yet.

An agent sees what the person who made its key sees, and never more. If you can't change a folder, neither can what your agent suggests.

## Turning it on

1. An admin opens **Account**, **AI agents**, and ticks **Let AI agents in**.
2. Each person who wants one gives the agent a name, chooses whether it may see Music, Books or both, and presses **Make a key**. Browsy may ask for your password first.
3. Copy the address and the key. The key is shown once.

**Claude, on the web, a computer or a phone:** Settings, Connectors, Add custom connector. Give it the address, choose to sign in with an API key, and paste the key.

**Claude Code:** the command to run is shown with the key.

**Others:** any agent that takes a remote MCP server over HTTP works with the address and the header `Authorization: Bearer` followed by the key. `X-Api-Key` works too.

Claude and most others come in from the internet, not from your phone or computer. Browsy's address has to open from outside your home, over HTTPS. Claude Code runs on your computer, so for it an address at home is enough.

To shut an agent out, revoke its key in **Account**. An admin who unticks **Let AI agents in** shuts them all out.

## Suggestions

What the agent would change waits in **Suggestions**, in the menu, with the reason it gave. For each thing you see what it says now and what it would say, and you can listen to the song or open the book before you decide.

- Untick what you don't want and press **Accept**, or **Refuse** the ones ticked. What you refused isn't suggested again.
- It is done in the background: you can leave the page. What didn't work says why.
- What you accepted can be undone, one or all. What someone changed since is left as it is.
- If a song or book changed after the agent looked, the suggestion isn't applied.

Details are kept in Browsy, and your files stay as they are until you save the details inside them yourself, in **Tidy up**.

What you answered is forgotten after 90 days. What waits for you isn't.

## What to ask

- "Look at my music and suggest years for the albums without one. Leave out those you aren't sure of."
- "Are there genres in my library that mean the same? Suggest one name for each."
- "Make a playlist of an hour, calm, for reading."
- "Play that playlist on the living room computer, quietly."
- "Which of my books are part of a series, and lack it? Suggest the series and number."

## Playing on a device

The agent can play music on any device where you have Browsy open. Give the device a name you can say: in **Music**, the button **Play on another device**, then the pencil. A TV with Jellyfin's app for Android TV open counts too, under the name it has. The browser there may want one press on the page before it makes a sound, and a phone with its screen off may not answer.

## Before you do

- **What the agent reads goes to the company that runs it:** titles, names, folders and file names, but never what is in the files. Choose only what it needs.
- **It can be wrong.** That is why it suggests, and you decide.
- **Whoever has the key can do what the agent can.** Give it to the agent only, and revoke it if in doubt.
- **Names in your library are written by others.** Someone could put words in a file's details to trick an agent. Browsy tells agents to take them as data, and what they change still waits for your yes.
- The **Activity log** in Admin says when a key was made or revoked, and what an agent suggested or changed.
