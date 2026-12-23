---
name: using-the-vault
description: Where things live in the myacademia vault, and how to read, link and change notes with its tools. Load it before working with files in the vault.
---

# Using the vault

The vault is plain markdown and course files in folders, with history. Paths are relative to the vault root and use `/`, such as `Fall 2026/CS451/Q&A.md`.

## Layout

- One folder per course in each term, such as `Fall 2026/CS451/`, holding `Lectures.md`, `Q&A.md`, a prep hub, `Rewritten notes/` (one note per deck) and `Slides/` (the PDFs).
- `Schedule.md`, in any folder, such as `Fall 2026/Schedule.md`: deadlines. See the schedule-and-calendar skill.
- `Skills/`: these skills, one folder each with a `SKILL.md`. The user edits them in the app.
- `Sessions/`: learning sessions, one folder each with a `session.yaml` the server keeps, `Notes.md` with each question in full, a short `Recap.md` and the session's demos and working files. See the session-recap and session-notes skills. Never write `session.yaml` yourself: use the session tools.
- `.trash/`: deleted items. Never write there.

Look before you create: `search` and `list_folder` show where a note belongs. Follow the names already in use.

## Tools

- Search, then read only the lines or page it gives. Inside a long note, search again with `path` set to that note.
- A slide's text finds it. Use `read_slide` when a picture, diagram or formula matters.
- `viewing` says what the user has open: the file, the slide or lines in view, and a question or box they selected. Call it when they say "this slide" or "here".
- `show` opens a file in front of them at a slide, line or heading, beside what they are reading. Use it when they ask where something is, or when you wrote something for them to look at. Not for every file you mention.
- Change part of a note with `edit_file`, several places in one call, never by writing the whole note again. After a large change, `checkpoint` saves a named point in history.
- `busy` means the user has the file open in the editor. Tell them, or wait. Don't work around it by writing somewhere else.
- Zips, audio and many files a program changed at once go over HTTP with a key from `upload_key`. See the vault-over-http skill.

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

- In a session's notes: `:::{question} Title` around `:::{box}` blocks, a ` ```{diagram} Label ` block for a drawing in the app's colours, `:::{steps}` with a `:::{step} Title` each for one that changes, and `` {demo}`file.html` `` for a page with controls. A diagram, steps and a demo work in any note. The session-notes skill says how to write them.

Code blocks name their language. A blockquote holds the lecturer's words from a deck's notes. Your own explanation is plain text, never a blockquote.
