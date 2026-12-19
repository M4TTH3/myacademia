# Guide

## Files

The vault is the truth. You can edit files on disk while the server runs.
The index catches up at the next sync tick, and the next commit records them
as changed "outside the app". `POST /api/index/rebuild` rebuilds the index.
Never delete `academia.db` to do that, since it holds your API keys.

## History and backups

The vault is a jj repository, created at startup if missing. Every
`-sync-interval` the server commits it if anything changed, and once more on
a clean shutdown. The message names who changed what:

```
Sync: web, key:claude

web: edited Fall 2026/CS451/Q&A.md
key:claude: created Fall 2026/CS451/Rewritten notes/06 - Trees.md
outside the app: changed Fall 2026/Schedule.md
```

Settings has a checkpoint with your own message. Each note has its versions,
diffs and restore. A restore writes the old content back as a new change, so
history is never rewritten. To look at it directly: `jj -R data/vault log`.

`GET /api/backup` (Settings, Download backup) is a zip of every file in the
vault, the trash included, without the history and without `state/`. To
restore, stop the server, unzip it into the data directory and start the
server again. For a backup with history, copy `data/vault` including `.jj`
while the server is stopped.

## Claude

Claude reaches the vault through MCP at `https://<your server>/mcp`, with an
API key as a bearer token. Settings, Connect Claude creates the key and
shows each setup filled in. A read-only key gets only the read tools. The
tools, limits and errors are in [api.md](api.md#mcp-endpoint).

Skills are instructions Claude loads before it works in the vault. Each is a
folder in the vault's `Skills/` with a `SKILL.md`, served to Claude through
MCP and listed in the web app's Skills page, where you can read, edit and
create them. Clients that do not load served skills can call the
`get_skill` tool instead. On first start the server writes the starter
skills, in their own history commit. `session-recap` is built in: the server
writes it back whenever it is missing, and it can be edited but not deleted
or emptied. Its page has Reset to default.

| Skill | |
|---|---|
| `how-i-learn` | your standing preferences and background |
| `using-the-vault` | where things live and how to change notes with the tools |
| `slide-notes` | rewrite a lecture deck into a study note with each slide embedded |
| `schedule-and-calendar` | read and update `Schedule.md`, sync your calendar |
| `vault-over-http` | uploads, downloads and bulk work with curl |
| `session-recap` | built in: learning sessions and how to keep their recap |

## Schedule

Each term folder can hold a `Schedule.md`: a `## CODE - Name` heading per
course with its links and details as bullets, its deadlines as
[Obsidian Tasks](https://publish.obsidian.md/tasks/) lines
(`- [ ] A3 Inverted Index 📅 2026-10-26 ⏰ 19:00`) and its grade weights as
a table. See `testdata/sample-vault/Fall 2026/Schedule.md`. The server
keeps the deadlines in its index and updates them as the file changes.

The app opens on the dashboard: what is due this week (or as one list,
soonest first), and a card per course with its deadlines, progress, weights,
links and details. Ticking a deadline off there, or having Claude add, move
or tick one, edits only that line of the file.

The server never holds calendar credentials. Claude syncs your calendar
through its own calendar connector: it asks the server what changed since
the calendar last synced, makes those changes, and records which event
belongs to each deadline. When the calendar is behind, Claude is told so
when it connects. The `schedule-and-calendar` skill teaches the routine, and
the API is in [api.md](api.md#schedule).

## Sessions

When a conversation with Claude turns into a run of questions to learn
something, ask it to open a session (or resume one by name, such as
"Resume the session CS451 questions"). Claude keeps a short recap as you
go: each point is your question, the answer in a line or two, the diagram
or worked example that made it clear, what made it click, and a link to
the slide or page. It is a memory aid, not a quiz.

Each session is a folder in `Sessions/`: `session.yaml`, which the server
keeps, `Recap.md`, and any diagrams or working files Claude saved there.
While a session is open for Claude's key, every file it reads or changes
through the tools is recorded in it. The session can show those files under
other names and folders (aliases, such as `Decks/Graphs deck`), but the
real files never move.

In the app, sessions are in the sidebar, nested under their parent session,
most recent first, and the latest are on the dashboard. A session's page
shows the recap and its files, and has Copy resume prompt for a new
conversation. A note shows the sessions that used it under Mentioned in.
To record your own edits in the web app in a session, choose Record my
edits here in its menu. The details are in [api.md](api.md#sessions).
