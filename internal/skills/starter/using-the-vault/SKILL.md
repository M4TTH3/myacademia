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
- `read_file` returns an image as an image. `read_slide` shows one page of a PDF, such as a lecture slide, as an image. Pages count from 1, and it gives the page count. Write notes with these tools. Binary files (zips, audio, whole PDFs), and many files a program changed at once, go over HTTP with a key from `upload_key`. See the vault-over-http skill.
- `status` says what changed in the vault since your key was last here: files the user, other keys or outside programs changed, the open session and calendar sync. Call it when a conversation picks up earlier work, and read a file again before you change it.
- While a learning session is open for your key (`open_session`, `resume_session`), every file you read or change is recorded in it. `list_sessions` shows them.

## Markdown

Notes are CommonMark with GitHub's tables, strikethrough and `- [ ]` task lists. Anything more is a plugin call. Obsidian syntax (`[[links]]`, `![[embeds]]`, `$math$`, `> [!note]` callouts, emoji dates, `tasks` blocks) is not read: `write_file` and `edit_file` refuse a note that adds any, and say what to write instead. Older notes may still have some, which the app shows as problems. Problems a note already had do not block an edit. When the user asks, rewrite them in the plugin syntax, keeping the text, TeX and dates exactly as they were.

A call is `{name}` or `{name:command}`, optionally with `key=value` settings, in one of three forms:

- Inline, before a code span: `` {link}`Note` ``. What is inside the backticks is never markdown, so nothing needs escaping. To put a backtick inside, use more backticks around it: ``` {math}`` a`b `` ```.
- A fenced block whose info is the call: ` ```{math} `, the body as written.
- A container for markdown, `:::{callout:note} Title`, ended by a line of at least as many colons: `:::`. Containers nest.

The calls:

- `` {link}`Note name` `` links by file name. `` {link}`Note name#Heading` `` links to a heading, `` {link}`#Heading` `` to one in the same note, and `` {link}`shown text <Note name#Heading>` `` shows other words.
- `` {embed}`05 - Graphs.pdf#page=7` `` shows page 7 of a deck. Embed slides this way, never extract them as images. `` {embed width=600}`diagram.png` `` sets a width in pixels (`height=` too). `` {embed}`alt text <diagram.png>` `` gives an image alt text.
- `` {math}`x^2` `` is inline LaTeX, `` {math:display}`x^2` `` a display inside a line. A standalone equation is a block:
  ````markdown
  ```{math}
  PR(v) = \frac{1 - d}{N}
  ```
  ````
- `:::{callout:note} Title` … `:::` is a callout. Any lower-case word names its kind (`note`, `tip`, `warning`, `insight`). `fold=closed` makes it start collapsed, `fold=open` collapsible but open.
- On a task line, `` {due}`2026-10-26` `` is a due date, `` {time}`16:00` `` a 24-hour time, `` {start}`2026-10-12` `` a start date and `` {done}`2026-10-25` `` the day it was done.
- A ` ```{schedule:list} ` block lists deadlines from the schedules, ticked like on the dashboard. Its lines are `term: Fall 2026`, `course: CS451`, `status: open` (or `done`, `all`), `from:` and `to:` dates, and `limit: 10`. All are optional.

Code blocks name their language. A blockquote holds the lecturer's words from a deck's notes. Your own explanation is plain text, never a blockquote.
