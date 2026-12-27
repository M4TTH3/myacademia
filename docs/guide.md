# Guide

## Files and history

The vault is plain files. Edit them on disk any time. The next sync indexes
them and commits them as changed "outside the app". Never delete
`academia.db`, it holds your API keys.

Every `-sync-interval` the server commits changes to the vault's jj
repository, naming who changed what:

```
Sync: web, key:claude

web: edited Fall 2026/CS451/Q&A.md
key:claude: created Fall 2026/CS451/Rewritten notes/06 - Trees.md
outside the app: changed Fall 2026/Schedule.md
```

Each note has versions, diffs and restore. A restore is a new change, so
history is never rewritten. `jj -R data/vault log` shows it all.

## Notes

Notes are CommonMark plus plugin calls, such as `` {link}`Lectures` ``,
`` {embed}`05 - Graphs.pdf#page=7` `` and `` {math}`x^2` ``. Anything the
app cannot read is shown where it is and listed above the note, with what
to write instead. Claude cannot save a note that adds one. Notes in
Obsidian syntax are not converted: ask Claude to fix them. See
[syntax.md](syntax.md).

## Backups

Settings, Download backup is a zip of the vault, trash included, without
history. To restore, stop the server and unzip it into the data directory.
To keep history too, copy `data/vault` with `.jj` while the server is
stopped, or push it to a repository. A new server with an empty vault
[restores itself](configuration.md#restoring-from-it) from there.

## Claude

Claude connects over MCP at `/mcp` with an API key. Settings, Connect
Claude makes the key and shows the setup. Read-only keys get only the read
tools. The tools are in [api.md](api.md#mcp-endpoint).

Skills live in `Skills/`, a folder with a `SKILL.md` each, and are edited
on the Skills page. `session-recap` and `session-notes` are built in: they
can be edited or reset, not deleted.

| Skill | |
|---|---|
| `how-i-learn` | your preferences and background |
| `using-the-vault` | where things live and how to change notes |
| `slide-notes` | rewrite a deck into a study note |
| `schedule-and-calendar` | update `Schedule.md` and sync your calendar |
| `vault-over-http` | binary files and bulk changes a program made, with curl and keys from `upload_key`. Notes Claude writes go through MCP |
| `session-recap` | learning sessions and their recap |
| `session-notes` | a session's notes: questions, diagrams, steps and demos |

## Schedule

Any folder can hold a `Schedule.md`: a
`:::{schedule:course code=CS451} Name` block per course, with an info block
of links and grade weights, and deadlines as task lines
(``- [ ] A3 Inverted Index {due}`2026-10-26` {weight}`Assignments` ``). See
`testdata/sample-vault/Fall 2026/Schedule.md`. A
` ```{schedule:list} ` block in any note lists deadlines too.

The dashboard shows what is due and a card per course. Ticking a deadline
off edits only that line. Claude syncs your calendar through its own
connector, so the server holds no calendar credentials. The API is in
[api.md](api.md#schedule).

## Sessions

When a conversation turns into learning something, ask Claude to open a
session, or to resume one by name. Claude keeps two files:

- `Notes.md` has every question in full, with its answer in boxes of one
  idea each. A box can hold a diagram you step through, or a demo with
  something to drag ([syntax.md](syntax.md#questions)). Questions are
  numbered, so you can say "add a diagram to question 2". Click a title or a
  box to select it, and Claude knows which one you mean.
- `Recap.md` is for skimming later: a line or two on each point, with a link
  to its question.

A session is a folder in `Sessions/` with these, `session.yaml` and an
`artifacts/` folder for Claude's demos, pictures and drafts. While it is open,
every file Claude reads or changes is recorded in it. Sessions are in the
sidebar and on the dashboard, and each has Copy resume prompt. The API is in
[api.md](api.md#sessions).

## Show me

Ask "show me" and Claude opens a slide, or a place in a note, in your
browser with the spot highlighted. It opens in the second page if there is
room, so what you are reading stays. A button above it, such as **Back to
slide 25**, takes you back to where you were, and then offers to return.

Claude can also see what you have open, so "I don't get this slide" is
enough. What it sees is kept in memory only: the last file, slide or lines
each window showed, and what you selected. Your tabs are saved separately.

If the app is open but out of sight, it opens when you look at it, for up
to 10 minutes. A page with the editor open is never moved: you get a button
instead. Read-only keys can see what is open but not show anything.

## Tabs and split view

The pin button on a file, or `Alt+P`, keeps it as a tab above the page. A
tab remembers where you were: the line of a note, the page of a PDF.
`Alt+.` and `Alt+,` go through the tabs. Open beside in a file's menu, or
`Alt+\`, shows a second page next to the first. A tab opens in the page
you last clicked in, and links in the second page stay there. A phone
shows one page.

A deleted file keeps its tab, struck through, until you close it or the
file comes back. Moved files keep theirs.

A session has its own tabs and split, and your edits in it are recorded. You
go in from its page: **Open the notes** the first time, **Continue where you
left off** after that, or a click on a point of the recap, which opens its
question. Leave, above the page, brings your usual tabs back, and the
session's name beside it goes to the recap. Tabs live on the server, so
another browser picks them up.