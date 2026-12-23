# myacademia

A self-hosted, single-user study vault, with a door for Claude.

| | |
|---|---|
| Plain files | your vault is ordinary folders of markdown and course files |
| History | every change committed to jj, with who made it |
| Reader | notes, PDFs and slides, made for a phone |
| Note syntax | CommonMark plus plugin calls for links, embeds, math, callouts and dates |
| Search | full text, links and backlinks |
| Claude | MCP tools and skills at `/mcp`, full or read-only keys |
| Schedule | a `Schedule.md` in any folder becomes deadlines and a dashboard |
| Calendar | synced by Claude, no credentials on the server |
| Sessions | notes and a recap of each learning thread with Claude, with diagrams and demos |
| Show me | Claude opens the slide or note it means, with a button back |
| Tabs | pinned files that keep your place, a split view, and tabs per session |
| Backups | one zip from Settings, and pushes to a private git repository |

How each works: [docs/guide.md](docs/guide.md). The note syntax:
[docs/syntax.md](docs/syntax.md). The API: [docs/api.md](docs/api.md).

## Run locally

```bash
nix develop
make web
make sample
ACADEMIA_USERNAME=me ACADEMIA_PASSWORD='a long passphrase' go run ./cmd/academia -plain-http
```

Then open http://127.0.0.1:8080. Flags and the toolchain:
[docs/configuration.md](docs/configuration.md).

## Run with Docker

```bash
cp .env.example .env
docker compose up -d
```

Put a reverse proxy with TLS in front. See
[docs/configuration.md](docs/configuration.md#docker).

## Connect Claude

In the web app, Settings, Connect Claude creates a key and shows the setup
for Claude desktop and Claude Code.

## The data directory

```
data/
  vault/          your files
    .jj/          history
    .trash/       deleted items
  state/          private to the server
    academia.db   sign-in, API keys and the index
    tmp/          emptied at startup
```

Edit files on disk any time. Never delete `academia.db`, it holds your API
keys.

## Develop

[docs/development.md](docs/development.md): the web app and the tests.
