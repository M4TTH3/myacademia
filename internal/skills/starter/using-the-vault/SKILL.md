---
name: using-the-vault
description: Where things live in the myacademia vault, and how to read, link and change notes with its tools. Load it before working with files in the vault.
---

# Using the vault

The vault is plain markdown and course files in folders, with history. Paths are relative to the vault root and use `/`, such as `Fall 2026/CS451/Q&A.md`.

## Layout

- One folder per course in each term, such as `Fall 2026/CS451/`, holding `Lectures.md`, `Q&A.md`, a prep hub, `Rewritten notes/` (one note per deck) and `Slides/` (the PDFs).
- `Fall 2026/Schedule.md`: the term's deadlines. See the schedule-and-calendar skill.
- `Skills/`: these skills, one folder each with a `SKILL.md`. The user edits them in the app.
- `Sessions/`: learning sessions, one folder each with a `session.yaml` the server keeps, a `Recap.md` and the session's diagrams and working files. See the session-recap skill. Never write `session.yaml` yourself: use the session tools.
- `.trash/`: deleted items. Never write there.

Look before you create: `list_folder` and `search` with kind `name` show where a note belongs. Follow the names already in use.

## Tools

- `read_file` gives a file's text and its `hash`, a page at a time. Pass `offset` to read on.
- `write_file` creates a file (no `baseHash`) or replaces one (the `baseHash` from your last read). `edit_file` replaces exact text and also needs `baseHash`. Use `edit_file` to change part of a note.
- A `conflict` means the file changed since you read it, often because the user edited it. Read it again and redo your change on the new text. Never write over it blindly.
- `busy` means the user has the file open in the editor. Wait, or tell them. Don't work around it by writing somewhere else.
- `delete` moves a file or folder to the trash. `move` renames or moves. Writes create missing folders.
- `file_history` lists a file's saved versions, and `read_file` with `version` reads one. After a large change, `checkpoint` saves a named point in history.
- `read_file` returns an image as an image. `read_slide` shows one page of a PDF, such as a lecture slide, as an image. Pages count from 1, and it gives the page count. Other binary files (zips, audio, whole PDFs) and bulk work go over HTTP. See the vault-over-http skill.
- `status` says what changed in the vault since your key was last here: files the user, other keys or outside programs changed, the open session and calendar sync. Call it when a conversation picks up earlier work, and read a file again before you change it.
- While a learning session is open for your key (`open_session`, `resume_session`), every file you read or change is recorded in it. `list_sessions` shows them.

## Markdown

Obsidian-flavoured markdown, as the user writes it:

- `[[Note name]]` links by file name. `[[Note name#Heading|shown text]]` links to a heading with other words.
- `![[diagram.png|600]]` embeds an image at a width. `![[05 - Graphs.pdf#page=7]]` embeds page 7 of a deck. Embed slides this way. Never extract them as images.
- Callouts: `> [!note] Title`, collapsed with `> [!note]- Title`.
- Tasks: `- [ ] A3 Inverted Index 📅 2026-10-26`, done as `- [x] … 📅 2026-10-26 ✅ 2026-10-25`.
- LaTeX: inline `$...$` and display `$$...$$`. Code blocks name their language.
- A blockquote holds the lecturer's words from a deck's notes. Your own explanation is plain text, never a blockquote.
