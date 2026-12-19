# myacademia

A self-hosted, single-user study vault. Plain markdown files and course
materials, a reader that works on a phone, and a door for Claude. See
[PLAN.md](PLAN.md) for the plan and [docs/api.md](docs/api.md) for the API.

It has the server with sign-in and API keys, the vault API (files,
revisions, leases, uploads, zips, search, links, jj history), the web app
(reader, editor, viewers, search, history, skills, settings, live refresh),
the Claude door (MCP tools and served skills at `/mcp`), the schedule
(each term's `Schedule.md` read into deadlines, the dashboard, and calendar
sync through Claude), and learning sessions (a recap of each learning
thread with Claude, and the files it used).

## Run locally

Needs Go 1.27 and [jj](https://jj-vcs.github.io/jj/) on `PATH`. The server
refuses to start without jj. Building the web app needs Node 26. The server
and its tests do not.

```bash
make web      # install the frontend from the lockfile, check it, build web/dist
make sample   # optional: copy the sample vault into ./data/vault if it is empty
ACADEMIA_USERNAME=me ACADEMIA_PASSWORD='a long local passphrase' \
  CGO_ENABLED=0 go run ./cmd/academia -plain-http -data ./data
```

Open http://127.0.0.1:8080 and sign in. `-plain-http` lets the session
cookie work without TLS. Never use it on a public server.

| Flag | Default | |
|---|---|---|
| `-listen` | `127.0.0.1:8080` | address to listen on |
| `-data` | `./data` | data directory: `vault/` (your files) and `state/` (SQLite) |
| `-frontend` | `./web/dist` | the built web app |
| `-sync-interval` | `5m` | how often the index catches up with the files and changes are committed to jj |
| `-max-upload-mb` | `256` | largest file an upload or write may create, in MiB |
| `-plain-http` | off | local development over plain HTTP |
| `-trusted-proxies` | none | comma-separated IPs or CIDRs of reverse proxies whose `X-Forwarded-For` is trusted |

The username and password come only from `ACADEMIA_USERNAME` and
`ACADEMIA_PASSWORD`. Changing either signs out every browser. `TZ` (such as
`America/New_York`) sets the server's time zone, which decides the date a
deadline ticked off through the API or by Claude is marked done. API keys keep
working until you revoke them in Settings. Cgo is never used, so `CGO_ENABLED=0` works on machines
without a C compiler. The Makefile sets it.

## Run with Docker

```bash
cp .env.example .env      # then set a real username and password
docker compose pull       # the image GitHub Actions publishes from main
docker compose up -d      # or: docker compose up -d --build, to build it here
```

The container listens on 8080, published on 127.0.0.1 only, with a
read-only root filesystem and no capabilities. Put a reverse proxy with TLS
in front of it that passes the `Host` header through. The compose file trusts
`X-Forwarded-For` from Docker's networks, so sign-in rate limiting sees real
client addresses. The server warns once if it gets the header from anyone
else. Data lives in the `academia-data` volume.

## Connect Claude

Claude reaches the vault through MCP at `https://<your server>/mcp`, with an
API key as a bearer token. In the web app open Settings, Connect Claude,
and choose Create a key for Claude. It shows the key once, with each setup
filled in:

- **Claude desktop chat.** Settings, Connectors, Add custom connector. Name
  it myacademia, enter the URL `https://<your server>/mcp`, choose API key
  authentication and paste the key. Connectors call the server from
  Anthropic's cloud, so it must be public over HTTPS on port 443.
- **Claude Code tab or terminal.** Run once:

  ```bash
  claude mcp add --transport http --scope user myacademia https://academia.example.com/mcp \
    --header "Authorization: Bearer myac_..."
  ```

- **Uploads and large files from Claude Code** go over plain HTTP (the
  `vault-over-http` skill). Add `MYACADEMIA_URL` and `MYACADEMIA_KEY` to the
  `env` section of `~/.claude/settings.json`.

A read-only key works the same way and gets only the read tools. The tools,
limits and errors are in [docs/api.md](docs/api.md#mcp-endpoint).

### Skills

Skills are instructions Claude loads before it works in the vault. Each is
a folder in the vault's `Skills/` with a `SKILL.md`, served to Claude
through MCP and listed in the web app's Skills page, where you can read,
edit and create them. Clients that do not load served skills can call the
`get_skill` tool instead. On first start the server writes the starter
skills, in their own history commit. `session-recap` is built in: the
server writes it back whenever it is missing, and it can be edited but not
deleted or emptied. Its page has Reset to default.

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
the API is in [docs/api.md](docs/api.md#schedule).

## Sessions

When a conversation with Claude turns into a run of questions to learn
something, ask it to open a session (or resume one by name, such as
"Resume the session CS451 questions"). Claude keeps a short recap as you
go: each point is your question, the answer in a line or two, the diagram
or worked example that made it clear, what made it click, and a link to
the slide or page. Answers are written in the open. It is a memory aid,
not a quiz.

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
edits here in its menu. The details are in
[docs/api.md](docs/api.md#sessions).

## Use an API key

Create a key in Settings, then:

```bash
KEY=myac_...
curl -H "Authorization: Bearer $KEY" "https://academia.example.com/api/files/Fall%202026/Schedule.md"
curl -H "Authorization: Bearer $KEY" -F "file=@05 - Graphs.pdf" \
  "https://academia.example.com/api/upload/Fall%202026/CS451/Slides"
```

## The data directory

```
data/
  vault/        your files: plain folders of markdown and course materials
    .jj/        the vault's history
    .trash/     deleted items at their old paths
  state/        private to the server (0700, files 0600)
    academia.db sign-in sessions, API-key hashes, leases, which learning
                session each key has open, the change journal, the index
    tmp/        short-lived files, emptied at startup
```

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

## The web app

React and TypeScript, built with Vite into `web/dist`. Everything it loads
comes from the server: fonts, KaTeX and pdf.js are bundled, and the server's
Content-Security-Policy allows nothing else.

- `src/markdown/obsidian.ts` is the markdown-it plugin for Obsidian syntax.
  Notes are rendered as React elements, so no HTML from a note reaches the
  page. Raw HTML in notes shows as text.
- `src/lib/links.ts` resolves `[[links]]` like the server's
  `internal/index/links.go`. Keep the two in step.
- The CSRF token lives in memory only. `localStorage` holds only the theme,
  the sidebar state and the dashboard's Week or List choice.
- Browsers keep the files in `assets/`, which are named by their content,
  for a year, and check everything else with the server on each use. A tab
  left open across an upgrade asks for code the new build no longer has.
  It then reloads once (`sessionStorage` keeps the time, so it never loops).
- On touch screens small controls get larger tap targets, and the look is
  otherwise the same.

## Test

```bash
make check       # Go: vet, tests and build. Needs jj, not Node.
make web-check   # the web app's typecheck and tests
```

`make check` includes the canary test. It starts the real server with canary
credentials, drives every endpoint and MCP tool, and checks that the
password, API keys and session tokens appear nowhere: not in the logs, the
data directory, any response, the unpacked zips or the jj history.

`testdata/sample-vault/` is a small invented vault in the note formats the
app is built for. Tests use it, and `make sample` copies it in to try the app.
