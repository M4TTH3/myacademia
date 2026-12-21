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
stopped.

## Claude

Claude connects over MCP at `/mcp` with an API key. Settings, Connect
Claude makes the key and shows the setup. Read-only keys get only the read
tools. The tools are in [api.md](api.md#mcp-endpoint).

Skills live in `Skills/`, a folder with a `SKILL.md` each, and are edited
on the Skills page. `session-recap` is built in: it can be edited or reset,
not deleted.

| Skill | |
|---|---|
| `how-i-learn` | your preferences and background |
| `using-the-vault` | where things live and how to change notes |
| `slide-notes` | rewrite a deck into a study note |
| `schedule-and-calendar` | update `Schedule.md` and sync your calendar |
| `vault-over-http` | binary files and bulk changes a program made, with curl and keys from `upload_key`. Notes Claude writes go through MCP |
| `session-recap` | learning sessions and their recap |

## Schedule

Each term folder can hold a `Schedule.md`: a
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
session, or to resume one by name. Claude keeps a short recap: your
question, the answer, what made it click, and a link to the slide.

A session is a folder in `Sessions/` with `session.yaml`, `Recap.md` and
Claude's working files. While it is open, every file Claude reads or
changes is recorded in it. Sessions are in the sidebar and on the
dashboard, and each has Copy resume prompt. The API is in
[api.md](api.md#sessions).

## Tabs and split view

The pin button on a file, or `Alt+P`, keeps it as a tab above the page. A
tab remembers where you were: the line of a note, the page of a PDF.
`Alt+.` and `Alt+,` go through the tabs. Open beside in a file's menu, or
`Alt+\`, shows a second page next to the first. A tab opens in the page
you last clicked in, and links in the second page stay there. A phone
shows one page.

A deleted file keeps its tab, struck through, until you close it or the
file comes back. Moved files keep theirs.

**Enter session** on a session's page gives it its own tabs and split, and
records your edits in it. Leave, above the page, brings your usual tabs
back. Tabs live on the server, so another browser picks them up.
