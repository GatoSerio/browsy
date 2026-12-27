# Languages

Browsy speaks English and Portuguese (from Portugal). It follows the browser's language, and each person can choose another in **Account**, **Language**, for that device.

These stay in English for now: the notes in **What's new**, the documentation, the emails and phone alerts the server sends, the page for a Kobo's own browser, and the small details in the activity log.

## Correct a text

Open `web/src/languages/pt.json`, search for the words you see on the screen, and change what is after the colon. The English before it stays as it is: Browsy finds the text by it.

- What is between `{` and `}` is filled in by Browsy (`{name}`, `{n}`). Keep it, in the place where your language wants it.
- `<a>` and `</a>`, `<b>` and `</b>` mark a link or bold words. Keep them around the right words.
- A text that is counted has one version for each form of the language, such as `one` and `other`. The version for one may leave the number out.
- Before some texts stands where they are used: `books|Read` is the filter in Books, `server|…` a message from the server.

## Add a language

1. In `web/src/lib/i18n.ts`, add the language to `LANGUAGES`, with its name written in that language, and to `lists`.
2. Make `web/src/languages/xx.json` (`xx` is its two-letter code) with `{}` in it.
3. In `web`, run `node scripts/words.mjs missing`: it prints every text that has no translation. Write them in the file. You can stop at any point: what is missing is shown in English.
4. Run `node scripts/words.mjs tidy`, which sorts the file and takes out what isn't used, and `npm run lint`, which checks that no `{name}` or `<tag>` was lost.
5. Look at it in the browser, on a computer and on a phone: long words may not fit everywhere.

Portuguese is about 3,700 texts.

## When you change the app

Text people see goes through `tr('…')`, in English, written out there and not put together from pieces. `trn` counts, `trc` is for an English word that needs another word elsewhere, and `rich` is for text with a link in it. `npm run lint` finds text that was left out. Don't compare or search in a text that was translated: `label.includes('from')` is only true in English.

A new message from the server goes into `web/src/languages/server.json` too.
