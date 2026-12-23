# myacademia HTTP API

The JSON/HTTP API under `/api/`, and the MCP endpoint at `/mcp` (at the
end). The web UI is built on the API. Claude uses `/mcp` for its tools and
skills, and the API directly with the same key for bulk and binary work
("the HTTP door").

Routes are defined in one table in `internal/server/server.go`. This file
describes them. If the two disagree, the table wins.

## Conventions

### Authentication and access levels

Every route has one access level:

| Level | Who |
|---|---|
| public | anyone |
| signed in | a browser session (cookie) or an API key (`Authorization: Bearer myac_…`) |
| session only | a browser session. API keys get 403 |
| key only | an API key, checked by the MCP handler itself. Cookies are ignored |
| uploadable | signed in, or a single-use upload key (`Authorization: Bearer myup_…`). Only `POST /api/upload/{folder}` |

- **Read-only API keys** may only use `GET` and `HEAD`. Every read in this
  API is a `GET`, every change is `PUT`, `POST` or `DELETE`, so read-only
  keys can read, search, download and see history, and change nothing (403
  `"this API key is read-only"`).
- **Cookie requests that change state** need the `X-CSRF-Token` header
  (from sign-in or `GET /api/auth/me`). Cross-site browser requests are
  refused (403).
- An invalid or revoked key gets 401 even if a valid cookie is also sent.
- **Upload keys** come from the MCP tool `upload_key`, made by a read-write
  API key. Each one works for a single upload request, lasts 10 minutes,
  and writes only in its folder or below it, never in `Skills/` or a
  hidden folder. It replaces a file only with the hash it has now. It acts as its API key in history and logs,
  and dies with it, even mid-upload. A key holds at most 20
  unused ones. Only their hashes are stored. On any other route an upload
  key gets 401 and is not used up.

### Vault paths

A vault path is relative to the vault root, `/`-separated, for example
`Fall 2026/CS451/Q&A.md`. In URLs it is the rest of the path after the
route prefix, **each segment percent-encoded** (`Fall%202026/CS451/Q%26A.md`).
The root folder is the empty path (`/api/files/`).

A path is refused with 400 `bad_path` if it is absolute, has an empty, `.`
or `..` segment (so no trailing slash), contains a NUL, control character
or backslash, is not valid UTF-8, has a segment over 255 bytes, or has a
segment named `.jj` (any case) or starting with `.academia-tmp-`. `.jj` (the
jj repository) is never listed, read, written, moved, zipped or indexed.
Symlinks in the vault are not listed, read or zipped, and nothing can reach
outside the vault.

`.trash/` at the vault root holds deleted items (see `DELETE /api/files/`).
It is listable and readable like any folder, is left out of `GET /api/tree`,
and is never indexed: no search results, backlinks or link targets come from
it. Any path with a segment starting with `.` is likewise not indexed.

### Hashes and conflicts

Every file has a **content hash**: the lower-case hex SHA-256 of its bytes.
Every read returns it (`hash` in JSON, the `ETag` header on raw content).

Every change to an existing file must send the hash it was based on as
`baseHash`. If the file has changed since, the change is refused with 409
`conflict` and the current hash, so nothing is ever silently overwritten.
The first 16 characters or more of a hash work as well as all of it: that is
what the MCP tools show.
Creating a file sends no `baseHash` and fails with 409 `exists` if the file
is already there. Folders have no hash, so moving or deleting a folder needs
none.

### Edit leases

While a file is open in the editor, the UI holds a short **lease** on it
(`PUT /api/leases/…`, renewed every 45 s, 2 minutes TTL). While another
actor holds an unexpired lease on a file, changes to that file (or to a
folder containing it) are refused with 423 `busy`, naming the holder. The
holder itself writes normally. Leases are per actor: `web` for any browser
session, `key:<name>` for an API key. `GET /api/files/…` shows an active
lease, so an agent can check before editing.

### Errors

Errors are JSON. Messages are fixed strings and never echo request input.

```json
{"error": "the file has changed since the hash you sent", "code": "conflict", "currentHash": "9f86d0…"}
```

| Status | `code` | Meaning and extra fields |
|---|---|---|
| 400 | `bad_path` | invalid vault path or file name |
| 400 | `bad_version` | a version id is not a commit id |
| 400 | `not_text` | diff of a file that is not text |
| 400 | `bad_request` | a schedule or session field, filter or sync target is invalid. The fixed message says which |
| 400 | | invalid JSON or form, missing field (`{"error": …}` only) |
| 401 | | not signed in, or invalid API key |
| 403 | | read-only key, key on a session-only route, missing CSRF token, cross-site |
| 403 | `forbidden` | the operation is not allowed on that path (the vault root) |
| 403 | `protected` | deleting, moving or emptying a built-in skill's `SKILL.md`, or a folder holding it |
| 404 | `not_found` | no such file, folder, version, schedule item, course, session or built-in skill |
| 409 | `conflict` | `baseHash` is stale, missing for an existing file, or sent for a file that no longer exists. `currentHash`: the file's hash now (absent if it does not exist) |
| 409 | `exists` | creating something that already exists. `currentHash` for files |
| 409 | `is_folder` | a file operation on a folder |
| 409 | `not_folder` | a folder on the way is a file |
| 409 | `broken` | a session's `session.yaml` cannot be read, so it cannot be changed until it is fixed |
| 409 | `claimed` | another window opened what Claude asked to show, or a newer request replaced it |
| 400 | `bad_syntax` | a note written with a key has syntax problems it did not have. See [syntax.md](syntax.md) |
| 413 | `too_large` | a file over the upload limit (`maxBytes`), or a note written with a key over 1 MiB |
| 415 | | wrong `Content-Type` (JSON or multipart expected) |
| 423 | `busy` | another actor holds an edit lease. `holder`, `expiresAt` |
| 500 | | internal error (details only in the server log) |
| 507 | `disk_full` | the server's disk (or its user's quota) is full. Nothing was changed: no partial file, the old one untouched. Logged as a failure |

### Shapes

**Entry** (a file or folder):

```json
{"path": "Fall 2026/CS451/Q&A.md", "name": "Q&A.md", "type": "file", "size": 1234, "modified": "2026-12-19T15:04:05.123Z"}
```

`type` is `file` or `folder`. `size` is 0 for folders. Times are RFC 3339 in UTC.

**Written** (the result of a write): an Entry plus `"hash"` and
`"created"` (true if the file did not exist before).

**Kinds**, by extension only (content is never sniffed): `markdown` (`.md`,
`.markdown`), `text` (`.txt`, `.csv`, `.json`, code and data formats),
`html`, `svg`, `pdf`, `image` (png, jpg, gif, webp, avif), `audio`, `video`,
`other`. Text kinds are markdown, text, html and svg.

## Endpoints

| Method and path | Access | |
|---|---|---|
| `GET /api/health` | public | liveness |
| `POST /api/auth/signin` | public | sign in |
| `POST /api/auth/signout` | session only | sign out |
| `GET /api/auth/me` | signed in | who am I |
| `GET /api/keys` | session only | list API keys |
| `POST /api/keys` | session only | create an API key |
| `DELETE /api/keys/{id}` | session only | revoke an API key |
| `GET /api/files/{path}` | signed in | read a file (metadata, hash, text) or list a folder |
| `PUT /api/files/{path}` | signed in | create or replace a file |
| `DELETE /api/files/{path}` | signed in | delete (to the trash, or for good inside it) |
| `POST /api/folders/{path}` | signed in | create a folder |
| `POST /api/move` | signed in | rename or move |
| `GET /api/tree` | signed in | every file and folder |
| `GET /api/raw/{path}` | signed in | a file's bytes (Range, ETag) |
| `GET /api/demo/{path}` | session only | an HTML file to run as a demo in a note |
| `GET /api/download/{path}` | signed in | a file as an attachment, a folder as a zip |
| `GET /api/backup` | signed in | the whole vault as a zip |
| `POST /api/upload/{folder}` | signed in | upload several files |
| `PUT /api/leases/{path}` | signed in | take or renew an edit lease |
| `DELETE /api/leases/{path}` | signed in | release it |
| `GET /api/search` | signed in | full-text or file-name search |
| `GET /api/links/{path}` | signed in | a note's links (resolved) and backlinks |
| `GET /api/history/{path}` | signed in | a file's versions |
| `GET /api/versions/{id}/{path}` | signed in | a file as it was in a version |
| `POST /api/restore/{path}` | signed in | write an old version back |
| `POST /api/checkpoint` | signed in | commit now with a message |
| `GET /api/repo` | signed in | where the history is pushed and how the last push went |
| `GET /api/events` | signed in | every vault change, live (server-sent events) |
| `GET /api/skills` | signed in | the skills in `Skills/` and whether Claude loads each |
| `POST /api/skills/{name}/reset` | signed in | put a built-in skill back to its default text |
| `GET /api/schedule` | signed in | the schedules and their items, filtered |
| `POST /api/schedule/items/{id}` | signed in | change or tick off a deadline |
| `GET /api/sessions` | signed in | learning sessions, or the ones that touched a file |
| `GET /api/sessions/{id}` | signed in | a session and the files it touched |
| `POST /api/sessions/{id}/aliases` | signed in | name a session's files |
| `GET /api/workspace` | session only | the tabs and panes in use |
| `PUT /api/workspace` | session only | save a workspace |
| `POST /api/workspace/enter` | session only | switch to a session's workspace, or back |
| `POST /api/show/{id}/claim` | session only | open what Claude asks to show |
| `PUT /api/viewing` | session only | report what a window shows |
| `POST /mcp` | key only | the MCP endpoint for Claude |

### Sign-in and API keys

#### `POST /api/auth/signin`

Body `{"username": "…", "password": "…"}`. Response: `{"username": "…", "csrfToken": "…"}`
and an HttpOnly session cookie that lasts 30 days. A wrong username or
password gives 401. Failed sign-ins are rate limited per client address
(IPv6 by /64) and overall. While locked out the answer is 429 with
`Retry-After` and `{"error": "…", "retryAfterSeconds": 12}`, and the password
is not checked. Sessions end when the username or password changes.

#### `POST /api/auth/signout`

Ends the session and clears the cookie. Response: 204.

#### `GET /api/auth/me`

`{"username": "…", "via": "session", "csrfToken": "…"}` for a browser, or
`{"username": "…", "via": "key", "keyName": "claude", "readOnly": true}` for
an API key. A reloaded page gets its CSRF token here.

#### `GET /api/keys`, `POST /api/keys`, `DELETE /api/keys/{id}`

`GET` lists keys: `{"keys": [{"id": 1, "name": "claude", "readOnly": false,
"createdAt": "…", "lastUsedAt": null}]}`. `POST` with `{"name": "claude",
"readOnly": false}` creates one and answers 201 with `{"key": {…}, "token":
"myac_…"}`. The token is shown this once. Only its hash is kept. A name must
be 1 to 64 printable characters (400 otherwise) and not in use by another
key, ignoring case (409 `key_name_taken`). `DELETE` revokes a key: 204, or
404 if there is no such key.

### Files

#### `GET /api/files/{path}`

A **folder** (the root is `/api/files/`): the folder's Entry plus its
entries, folders first, then by name.

```json
{"path": "Fall 2026", "name": "Fall 2026", "type": "folder", "size": 0, "modified": "…",
 "entries": [{"path": "Fall 2026/CS451", "name": "CS451", "type": "folder", …}, …]}
```

A **file**: its Entry plus `hash`, `kind`, `contentType`, and for text kinds
up to 4 MiB the content as `text` (otherwise absent, so use `/api/raw/`). If
someone holds an edit lease on it, `lease` says who and until when.

```json
{"path": "Fall 2026/CS451/Q&A.md", "name": "Q&A.md", "type": "file", "size": 812, "modified": "…",
 "hash": "9f86d0…", "kind": "markdown", "contentType": "text/markdown; charset=utf-8",
 "text": "# CS451 Q&A\n…", "lease": {"holder": "web", "expiresAt": "…"}}
```

Errors: 400 `bad_path`, 404 `not_found`.

#### `PUT /api/files/{path}`

Create or replace a file with text content. Missing parent folders are
created. Body (`Content-Type: application/json`, at most 16 MiB):

```json
{"content": "# New note\n", "baseHash": "9f86d0…"}
```

Leave out `baseHash` to create (fails with 409 `exists` if the file is
there). Send the hash you read to replace. Writes are atomic: readers see the
old file or the new one, never a mix. Writing the same content again changes
nothing.

With a key, a `.md` file is checked as over MCP (see Syntax under MCP).

Response: 201 (created) or 200 with a Written.
Errors: 400 `bad_path` / `bad_syntax`, 409 `conflict` / `exists` / `is_folder` /
`not_folder`, 413 `too_large`, 423 `busy`, 507 `disk_full`.

#### `DELETE /api/files/{path}?baseHash={hash}`

Moves a file or folder into `.trash/`, keeping its path under it
(`a/b.md` goes to `.trash/a/b.md`, or `.trash/a/b (trash 2).md` if that is taken).
A file needs `baseHash`, a folder none. Deleting something inside
`.trash/` (or `.trash` itself) deletes it **for good** (committed versions
stay in history).

Response: `{"path": "a/b.md", "trashPath": ".trash/a/b.md"}`. `trashPath`
is `""` for a permanent delete.
Errors: 400, 403 `forbidden` (the root), 404, 409 `conflict`, 423 `busy`,
507 `disk_full`.

#### `POST /api/folders/{path}`

Creates a folder and any missing parents. Response: 201 with its Entry.
Errors: 400, 409 `exists` / `not_folder`, 507 `disk_full`.

#### `POST /api/move`

```json
{"from": "Fall 2026/a.md", "to": "Fall 2026/Notes/b.md", "baseHash": "9f86d0…"}
```

Renames or moves a file (needs `baseHash`) or a folder (no hash). Missing
parents of `to` are created, and `to` must not exist. Moving out of `.trash/`
restores a deleted item. The trash folder itself cannot move, and a folder
cannot move into itself. With a key, a move that makes a file a note
checks it as a new note, and a folder cannot take a name ending `.md`.

Response: 200 with the Entry at `to`.
Errors: 400 `bad_path` / `bad_syntax`, 404, 409 `conflict` / `exists` / `not_folder`, 413 `too_large`, 423 `busy`,
507 `disk_full`.

#### `GET /api/tree`

Every file and folder in the vault except `.trash/`, parents before
children, in path order: `{"entries": [Entry, …]}`. For the sidebar.

#### `GET /api/raw/{path}` (and `HEAD`)

The file's bytes, with:

- `Content-Type` from a fixed allowlist by extension (see Kinds). Anything
  else is `application/octet-stream` with `Content-Disposition: attachment`.
- `ETag: "<hash>"`, and `If-None-Match` gives 304. `Cache-Control: private, no-cache`.
- `Range` requests (206), so PDF viewers can page through a deck.
- HTML and SVG are served with a sandboxing `Content-Security-Policy`
  (`sandbox; default-src 'none'; …; frame-ancestors 'self'`) and
  `X-Frame-Options: SAMEORIGIN`: no scripts, an opaque origin, so a note
  cannot read the session or call the API. Show them in an `<iframe>`.

`` {embed}`deck.pdf#page=3` `` resolves (via `/api/links/`) to the PDF's
path. The page number is the link's `fragment`.

#### `GET /api/demo/{path}`

An HTML file of at most 1 MiB, to run in a note's frame (`{demo}` in
[syntax.md](syntax.md#demos)). The app's colours, font and form controls come
before it, in the `theme` asked for (`light` or `dark`). It is served with
`Content-Security-Policy: sandbox allow-scripts; default-src 'none'; …` and
`Connection-Allowlist: ()`, so it has an origin of its own and no network,
but for [a gap in some browsers](syntax.md#demos). Only a frame may load it:
a request whose `Sec-Fetch-Dest` says it is for anything else gets 403. 400
for a file that is not HTML, 413 for one that is too large.

#### `GET /api/download/{path}`

A file: its bytes as an attachment (same headers as raw otherwise). A
folder: a zip, streamed, with entries under the folder's name
(`CS451/Lectures.md`, …) including empty folders. The root has no download.
Use the backup.

#### `GET /api/backup`

The whole vault as a zip, streamed, named
`myacademia-backup-YYYY-MM-DD-HHMMSS.zip`, entries under `vault/`: every
file and folder including `.trash/`, without `.jj`, without anything from
`state/` (no database, keys or sessions). Unzip it into a data directory to
restore the files. The server reindexes and commits them at its next start.

#### `POST /api/upload/{folder}`

`multipart/form-data` with one or more file parts (any field name, the
part's file name is used) and optionally a `baseHashes` field: a JSON
object from file name to the hash of the file it replaces. A file name may
hold subfolders under the folder, such as `Slides/05 - Graphs.pdf`, and
missing folders are created (`/api/upload/` is the root). Up to 100 files,
each at most the server's `-max-upload-mb`. Files are streamed to disk as
they arrive, never held in memory.

All or nothing: every file is checked (name, lease, existing file and base
hash) before any is written.

```bash
curl -H "Authorization: Bearer $KEY" \
  -F "file=@05 - Graphs.pdf;filename=Slides/05 - Graphs.pdf" -F "file=@frontier.png" \
  "https://academia.example.com/api/upload/Fall%202026/CS451"
```

With an upload key, the folder in the URL must be the key's folder or
below it, and no file may land in `Skills/` or a hidden folder (403
otherwise). A file that exists is replaced only with its current hash in
`baseHashes`, which Claude reads over MCP. A refusal tells an upload key no
hash and no editor, so a leaked key cannot learn what to replace. The key
is used up when the request starts, whatever the outcome.

With any key, a `.md` file is checked as over MCP, against the version its
base hash names: one with new syntax problems fails the upload with 400
`bad_syntax`, and one over 1 MiB with 413 `too_large`, each naming the
file.

Response: 200 `{"files": [Written, …]}`.

If any file is refused, nothing is written and the response is 409 (or 423
if the first refusal is a lease, 403 if it is a protected file) with the
refused files:

```json
{"error": "some files were refused; nothing was written", "code": "upload_refused",
 "files": [{"name": "05 - Graphs.pdf", "path": "Fall 2026/CS451/Slides/05 - Graphs.pdf",
            "error": "the file already exists; send its hash as baseHash to replace it",
            "code": "exists", "currentHash": "9f86d0…"}]}
```

Other errors: 400 (bad or repeated name, a name leaving the folder, no
files, too many, `bad_syntax`), 401 (an upload key that is unknown, used or expired), 413
`too_large`, 415 (not multipart), 507 `disk_full` (nothing was written).

#### `PUT /api/leases/{path}` and `DELETE /api/leases/{path}`

`PUT` takes or renews the caller's edit lease on a file:

```json
{"path": "Fall 2026/CS451/Q&A.md", "holder": "web", "expiresAt": "…", "ttlSeconds": 120}
```

`DELETE` releases it (204, also when no lease is held).
Both give 423 `busy` if another actor holds it. The UI takes the lease on
entering edit mode, renews it while the editor is open and releases it on
leaving. If the tab dies, the lease expires on its own.

### Index

The index is a cache of the files in SQLite. Changes through the API update
it at once. Changes made on disk outside the server are picked up at
startup and on every sync tick. The text of a PDF follows a moment later,
read in the background: until then the PDF is found by its name. One that
could not be read is tried again on the next tick.

#### `GET /api/search?q={text}&kind={text|name}&limit={n}`

- `kind=text` (default): full-text search over the parts of files, one
  result per file with its best part. A note's parts are its sections, a
  PDF's its pages, and a part is also found by the file's path and title.
  Text is searched as a reader sees it: a link by its shown text, not where
  it goes. Files with every word in one part come first, each as a word
  prefix (`graph` finds "graphs"). With few of those, files with some of the
  words follow. A PDF is searched up to 5,000 pages and 4 MB of text. Common
  words (`the`, `what`) are ignored next to others, FTS operators are taken
  literally, and `Skills/` is left out.
- `kind=name`: the quick switcher. Files whose path contains every word
  (ignoring case). Matches in the file name come first, then shorter paths.

`limit` defaults to 20, at most 100. The query is never logged.

```json
{"results": [{"path": "Fall 2026/CS451/Rewritten notes/05 - Graphs.md", "title": "05 - Graphs",
              "snippet": "…with damping factor d = 0.85…", "line": 31}]}
```

`title` is a note's first `# heading`, or the file name without extension.
`snippet` is plain text, and `line` or, in a PDF, `page` is where it is.
Name search has none of the three, nor has a file whose path or title alone
matched.

#### `GET /api/links/{path}`

The `{link}` and `{embed}` calls in a note, each resolved to a vault path,
and the notes that link to (or embed) this file.

```json
{"path": "Fall 2026/CS451/Rewritten notes/05 - Graphs.md",
 "links": [{"target": "05 - Graphs.pdf", "fragment": "page=3", "embed": true,
            "resolved": "Fall 2026/CS451/Slides/05 - Graphs.pdf"},
           {"target": "Missing note", "fragment": "", "embed": false, "resolved": ""}],
 "backlinks": [{"path": "Fall 2026/CS451/Q&A.md", "title": "CS451 Q&A"}]}
```

Links are listed in order of appearance. Calls inside code and calls with
a problem are left out, and so is a link to a heading in the same note.
`target` is the path as written, without `#fragment` and shown text.
`fragment` is the part after `#` (a heading or `page=N`).
`resolved` is `""` if nothing matches. Resolution is case-insensitive,
`.md` is optional, and `` {link}`Name` `` matches any file whose path ends
with it. `./` and `../` are relative to the note. Among
several matches an exact vault path wins, then one in the note's folder,
then the shortest path. Backlinks are resolved the same way at query time,
so they stay right after renames.

### History

The vault is a jj repository (non-colocated: `.jj/` inside the vault). The
server commits it every `-sync-interval` when something changed, on clean
shutdown, and on checkpoint. A version id is a full commit id (40 lower-case
hex characters, 12 or more are accepted). Only committed versions are
listed. The file on disk is the current version.

Commit messages name who changed what, and the session it was in:

```
Sync: web, key:claude (session Graph theory)

web: edited Fall 2026/CS451/Q&A.md
key:claude (session Graph theory): created Fall 2026/CS451/Rewritten notes/06 - Trees.md
outside the app: changed Fall 2026/Schedule.md
```

#### `GET /api/history/{path}`

Committed versions in which the file changed, newest first (at most 500):

```json
{"path": "Fall 2026/CS451/Q&A.md",
 "versions": [{"id": "a297caf3f637…", "time": "2026-12-19T15:00:00Z", "path": "Fall 2026/CS451/Q&A.md",
               "title": "", "changes": [{"actor": "web", "did": "edited"}]}]}
```

`path` is where the file was in that version: history follows a file back
through renames. `title` is a checkpoint's message, empty for an automatic
commit. `changes` says who did what to this file: `created`, `edited`,
`restored`, `moved`, `deleted`, or `changed` (outside the app). A deleted
file keeps its history under its old path.

#### `GET /api/versions/{id}/{path}`

The file's bytes as they were in that version, served like `/api/raw/`
(content type, sandbox for HTML and SVG, Range, `ETag` of that content).
`?download=1` makes it an attachment. Errors: 400 `bad_version`, 404 (no
such version, or the file is not in it).

#### `POST /api/restore/{path}`

```json
{"version": "a297caf3f637…", "baseHash": "9f86d0…"}
```

Writes the file's content from that version back as a new change, wherever
the file was in it, through
the normal write path: `baseHash` is the current file's hash (leave it out
only if the file no longer exists), leases apply, and the next commit says
`restored … to version …`. History is never rewritten.

Response: `{"file": Written, "restoredFrom": "<id>"}`.
Errors: 400, 404, 409 `conflict`, 423 `busy`, 507 `disk_full`.

#### `POST /api/checkpoint`

```json
{"message": "Before the midterm"}
```

Commits now, with the message (1 to 2000 characters, no control characters
other than newline and tab) as the first line and the list of changes
below. If nothing changed since the last commit, nothing is committed.
Response: `{"committed": true, "id": "<commit id>"}` or
`{"committed": false, "id": ""}`.

#### `GET /api/repo`

Where the history is pushed (see
[configuration.md](configuration.md#pushing-the-history)):

```json
{"url": "git@github.com:you/vault.git", "commit": "<commit id>",
 "pushedAt": "2026-12-21T15:04:05Z", "problem": "…"}
```

`commit` and `pushedAt` are the last push this run. `problem`, if set, is
why the last try did not push. `{"url": ""}` means the history is not
pushed.

### Live changes

#### `GET /api/events`

A [server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html)
stream (`text/event-stream`) of every change made through the vault, by
anyone: the web app, any API key. The web app uses it to refresh open
notes, folders and the file tree. Like every route it takes a session cookie
or an API key in the `Authorization` header (read-only keys included), never
a credential in the URL. A browser's `EventSource` sends the cookie.

The stream starts with `retry: 3000` and a comment, then one event per
change, in the order they happened:

```
id: 7
event: change
data: {"op":"write","path":"Fall 2026/CS451/Q&A.md","folder":false,"hash":"9f86d0…","actor":"key:claude"}
```

| Field | |
|---|---|
| `op` | `create`, `write`, `restore`, `mkdir`, `move` or `delete` |
| `path` | the file or folder changed (for `move` and `delete`: where it was) |
| `to` | `move`: where it went. `delete`: where it went in the trash (absent when an item inside the trash is removed for good) |
| `folder` | whether `path` is a folder |
| `hash` | the file's new content hash (`create`, `write`, `restore`) |
| `actor` | `web` for the web app, `key:<name>` for an API key |

A `: ping` comment comes every 25 seconds so proxies keep the connection
open. There is no replay: `id` only counts events on this connection, and a
client that reconnects should reload what it shows. A client that reads too
slowly (256 events behind) is disconnected. At most 64 streams are open at a
time. Past that, and while the server shuts down, the answer is 503 with
`Retry-After`. Changes made to the files on disk outside the app are not
sent (the index notices them at the next sync tick).

```bash
curl -N -H "Authorization: Bearer $KEY" https://academia.example.com/api/events
```

A signed-in browser also gets a `show` event when Claude calls the `show`
tool, with only an id and the path: `data: {"id":"FFODG4…","path":"Fall 2026/CS451/Q&A.md"}`.
One that connects within 10 minutes gets it too, unless a window has
claimed it.

#### `POST /api/show/{id}/claim`

`{"offered": false}` claims what Claude asked to show, so that one window
opens it. `true` says the window offers a button in place of opening it.
Response: the place as it is now, `{"path": "…", "line": 42, "label":
"question 2"}` or `{"path": "…", "page": 7}`. 409 when another window has it
or a newer one replaced it.

#### `PUT /api/viewing`

What a window shows, for the `viewing` tool:

```json
{"window": "k3x9", "visible": true,
 "main": {"path": "Fall 2026/CS451/Slides/05 - Graphs.pdf", "page": 7},
 "side": {"path": "Sessions/CS451 questions/Notes.md", "line": 12, "to": 40},
 "panel": null,
 "selected": {"path": "Sessions/CS451 questions/Notes.md", "question": 2, "box": 1}}
```

`window` is the id the window gave its stream, `GET /api/events?window=…`: one
whose stream ended is no longer in view. `line` to `to` are the lines in view, and
`panel` is the slide panel. A page that is not a file has a `name` in place
of a path, such as `dashboard`. The last 8 windows are kept, in memory only.
Response: 204.

### Skills

#### `GET /api/skills`

The skills in the vault's `Skills/` folder, one folder each with a
`SKILL.md`, sorted by name. `/mcp` serves the same skills to Claude.

```json
{"skills": [
  {"name": "broken", "description": "", "path": "Skills/broken/SKILL.md",
   "problem": "The name in the front matter must be the folder name, broken."},
  {"name": "how-i-learn", "description": "The user's standing preferences…", "path": "Skills/how-i-learn/SKILL.md"}
]}
```

`problem` is set when Claude does not load the skill, and says why.
`builtIn` is true for a built-in skill (see below), and left out otherwise. A
`SKILL.md` starts with YAML front matter holding `name` (the folder's name:
lower-case letters, digits and single hyphens, at most 64 characters, not
`anthropic-skills`) and `description` (1 to 1024 characters: what the skill
does and when to use it). Folders starting with a dot are skipped. At most
100 skills are served, 512 files and 16 MiB each, a `SKILL.md` of at most
1 MiB.

When the server starts and the vault has no `Skills/` folder, it writes the
starter skills (`how-i-learn`, `using-the-vault`, `slide-notes`,
`schedule-and-calendar`, `vault-over-http`) and commits them to the history
as "Starter skills". They are ordinary files after that: edit or delete them.

**Built-in skills.** `session-recap` (how to keep a learning session and
its recap, see Sessions) and `session-notes` (how to write its notes) are
built in. At every start the server writes one that is missing or blank,
whether or not the starter skills were written, and commits it. Each can be
edited freely, but its `SKILL.md` cannot be
deleted, moved or saved empty (whitespace only), and neither can a folder
holding it: those give 403 `protected` on every route and tool.

#### `POST /api/skills/{name}/reset`

Writes a built-in skill's default text back over its `SKILL.md`, as the
caller. The old text stays in the history. No body. Response: 200 Written.
404 `not_found` if no built-in skill has that name.

### Schedule

Any folder may hold a `Schedule.md` (any file named so, ignoring case). The server reads every one into the index, and reads it again
whenever it changes, through the app or on disk. The format is the one the
`schedule-and-calendar` skill teaches:

- The first `# Title` names the schedule.
- Each course is a `:::{schedule:course code=CS451} Name` block (see
  [syntax.md](syntax.md)). A block the syntax check refuses, or one not
  closed, is not read.
- Its ` ```{schedule:info} ` block gives the course's links
  (`link: text | target`) and grade weights (`weight: row | share`).
- Task lines are the deadlines:
  ``- [ ] A3 Inverted Index {due}`2026-10-26` {time}`19:00` {weight}`Assignments` ``.
  `{due}` is the due date, `{time}` a time on a 24-hour clock, `{start}`
  the start date, `{weight}` the weight row it counts toward and `{done}`
  the day it was done. The rest of the line is the title. `[x]` and `[X]`
  are done, `[-]` is cancelled and counts as done. A deadline outside a
  course is read with no course.
- The rest of the block's markdown is the course's `notes`, which the
  dashboard shows as written.

An item's `id` (16 hex characters) comes from its path, course and title.
It stays the same when the item's dates,
time, done state or line change. Renaming an item gives it a new id.

```json
{"id": "3f0c9a1e5b7d2c48", "path": "Fall 2026/Schedule.md", "term": "Fall 2026", "line": 19,
 "course": "CS451", "title": "Midterm", "due": "2026-11-10", "time": "19:00", "start": "",
 "done": false, "doneDate": "", "weight": "20%", "weightRow": "Midterm"}
```

`line` counts from 1. `time` is 24-hour. Empty strings mean not set.

#### `GET /api/schedule?from={date}&to={date}&course={code}&status={open|done|all}`

Every schedule, then the items that match, soonest first (items without a
due date last). `from` and `to` are inclusive due dates (YYYY-MM-DD) and
leave out items without one. `course` ignores case.

```json
{"schedules": [{"path": "Fall 2026/Schedule.md", "term": "Fall 2026", "title": "Fall 2026 schedule",
                "hash": "9f86d0…",
                "courses": [{"code": "CS451", "name": "Data-Intensive Distributed Computing", "line": 8,
                             "links": [{"text": "Piazza", "target": "https://…"},
                                       {"text": "Lectures", "target": "CS451/Lectures", "vault": true}],
                             "weights": [{"item": "Midterm", "weight": "20%"}],
                             "notes": "- Office hours: Wed 14:00–15:00"}]}],
 "items": [Item, …]}
```

The schedule's `hash` is the `baseHash` for the route below.

#### `POST /api/schedule/items/{id}`

```json
{"baseHash": "9f86d0…", "done": true, "doneDate": "2026-11-10", "due": "2026-11-12", "time": "", "title": "…", "start": "…", "weight": "Midterm"}
```

Every field but `baseHash` is optional. A date, time or weight of `""`
removes it, and a weight must name one of the item's course's rows.
`done: true` ticks the box and adds `` {done}`date` `` with `doneDate`
(default: today on the server, in its `TZ`). `done: false` clears both.
Only that line changes, with its fields in place and any it gains in the
order start, due, time, weight, done. Response 200: `{"item": Item, "file": Written}`.

The MCP tool `add_schedule_item` adds a line such as
``- [ ] A6 Streaming {due}`2026-12-01` {time}`16:00` {weight}`Assignments` ``
to a course: before its first deadline due later, or after its last one, in
the same list style. A course with no deadlines gets a new list at the end
of its block. Nothing else in the file changes.

Both writes go through the normal write path: the `baseHash` must be the
schedule's current hash (409 `conflict` with `currentHash` otherwise),
leases apply (423 `busy`), and the change shows in the history and the live
event stream. Errors: 400 `bad_request` (a title of 1 to 300 characters
without control characters or Tasks markers, dates as YYYY-MM-DD, a time,
a weight row of the course),
404 `not_found` (no such item or course), 409, 423, 507.

#### Calendar sync

The server holds no calendar credentials. Claude syncs a calendar through
its own calendar connector, and the server keeps track of what each sync
target (such as `google-calendar`) has seen: a journal of item changes and
a cursor per target, plus the calendar event each item maps to. Target
names are 1 to 64 lower-case letters, digits and single hyphens. The
`schedule-and-calendar` skill teaches the routine.

The MCP tool `schedule_changes` gives the changes since a target's cursor, one per
item (an item added and removed since then does not appear):

```json
{"target": "google-calendar", "firstSync": false, "syncedAt": "2026-12-18T09:00:00Z",
 "since": 41, "cursor": 44,
 "changes": [{"change": "changed", "item": Item, "eventId": "abc123"},
             {"change": "removed", "item": Item, "eventId": "def456"},
             {"change": "added", "item": Item}]}
```

A target that never synced gets every item as `added`, with
`firstSync: true`. `item` is the item as it is now, or as it was when
removed.

`record_schedule_sync` records that the calendar is up to date:

```json
{"target": "google-calendar", "cursor": 44, "events": {"3f0c9a1e5b7d2c48": "abc123", "7d3de2…": ""}}
```

`cursor` is the one `schedule_changes` gave. A cursor only moves forward, so
changes made after that read stay for the next sync. `events` maps item ids
to calendar event ids (at most 2000, ids up to 1024 characters), and `""`
forgets one. The journal is pruned once every target has seen it. Response:
`{"name": "google-calendar", "cursor": 44, "syncedAt": "…", "pending": 0}`,
where `pending` is what changed after the cursor. A bad target, a cursor
past the latest change or bad events are refused as `bad_request`.

### Sessions

A **learning session** is one thread of learning with Claude: the files it
used, notes with each question in full, and a short recap to skim later. Sessions are plain files in the
vault, one folder each under `Sessions/`:

```text
Sessions/
  CS451 questions/
    session.yaml            what the session touched, kept by the server
    Notes.md                each question in full, written by Claude with the file tools
    Recap.md                the recap, the same way
    artifacts/              demos, pictures and drafts
      damping.html          a demo the notes run
  Slide rewriting/
    session.yaml            parent: CS451 questions
    Notes.md
    Recap.md
```

The folder's name is the session's **id**. It comes from the title:
`/ \ : * ? " < > |` become `-`, control characters are dropped, leading
dots and spaces are trimmed, it is cut at 80 bytes, and a name already
taken gets " (2)", " (3)" and so on. Titles are 1 to 120 characters,
course codes at most 32.

`session.yaml` is readable YAML that the server rewrites on each change
(with `baseHash`, like any write). It holds `title`, `course`, `parent`
(another session's id, for nesting), `status` (`open` or `closed`),
`started`, `updated`, and `files`: each touched file's `path`, `alias`,
`touch` and `at` (first touched). `touch` is the strongest thing done to
it: `read`, `moved`, `edited` or `created`, in that order. These rewrites
are in the history, but not in its messages or in what `status` lists. Do
not edit the file by hand. A title, course or parent typed into it gets the same limits as
one set in the app. A copy the server cannot read shows with a `problem`,
and the session cannot be changed (409 `broken`) until it is fixed or
restored from its history.

The recap is an ordinary note, `Recap.md`. Its `###` headings are the
**points** it keeps. The notes are too, `Notes.md`, with a
`:::{question}` block for each question ([syntax.md](syntax.md#questions)).
A session from before notes has none until one is written. A session is
**active** when its `session.yaml`, notes or recap last changed. Files in
`artifacts/`, such as demos, pictures and drafts, are listed with its files.
Claude keeps to that folder because its skills say so. The server does not
enforce it.

**Aliases** show a session's files under other names and folders, such as
`Decks/Graphs deck`. They exist only in `session.yaml`: the real files
never move. An alias is 1 to 200 characters, folders split by `/`. Only a
file the session touched can have one, and an empty alias removes it.

**Recording.** A session is open *for an actor*: an API key
(`key:<name>`) or the web app (`web`). `/mcp` is stateless, so it cannot
tie a session to a conversation; it ties it to the key instead.
`open_session` and `resume_session` set it for a key, and entering a
session in the web app sets it for you. The last one set wins, `close_session` ends it for every actor, and it
lapses after 12 hours without a recorded change. While one is open, these
are recorded in it:

- over `/mcp`: `read_file` (read), `write_file` and `edit_file` (created
  or edited), `move` (moved);
- over the API: `PUT /api/files`, uploads, restores and schedule item
  changes (created or edited), `POST /api/move` (moved).

Listings, searches, links, history, skills, schedule queries, deletes, and
everything a read-only key does are not recorded, nor are a session's own
`session.yaml`, `Notes.md` and `Recap.md`. A session records at most 1,000 files:
after that, files it already lists still get their stronger touch, and new
ones are left out. A move made through the app is followed by
every session that lists the file, and renaming a session's folder within
`Sessions/` keeps its children and anyone it is open for pointing at it.
Moves made on disk outside the app are not followed: the file shows as no
longer there.

**Session** (in lists):

```json
{"id": "CS451 questions", "title": "CS451 questions", "course": "CS451", "parent": "",
 "status": "open", "started": "2026-10-28T14:05:00Z", "lastActive": "2026-10-28T16:40:12Z",
 "points": 12, "fileCount": 5, "folder": "Sessions/CS451 questions",
 "recap": "Sessions/CS451 questions/Recap.md", "notes": "Sessions/CS451 questions/Notes.md"}
```

`parent` is `""` when there is none or it no longer exists. `problem` is
added when `session.yaml` cannot be read.

#### `GET /api/sessions`

Every session, most recent first: `{"sessions": [Session, …], "current":
"CS451 questions"}`. `current` is the session open for the caller, or
`""`. With `?file=Fall%202026/CS451/Q%26A.md`, only the sessions that
touched that file (400 `bad_path` for an invalid path).

#### `GET /api/sessions/{id}`

A Session plus `hash` (of `session.yaml`) and its `files`, in the order
they were first touched:

```json
{"id": "CS451 questions", …, "hash": "9f86d0…",
 "files": [{"path": "Fall 2026/CS451/Slides/05 - Graphs.pdf", "alias": "Decks/Graphs deck",
            "touch": "read", "at": "2026-10-28T14:05:00Z", "exists": true}]}
```

`exists` is false when the file is no longer in the vault. 404 `not_found`
for an unknown id.

#### `POST /api/sessions/{id}/aliases`

```json
{"aliases": [{"path": "Fall 2026/CS451/Slides/05 - Graphs.pdf", "alias": "Decks/Graphs deck"}]}
```

Response: the session as `GET /api/sessions/{id}` gives it. 400
`bad_request` for an invalid alias or a file the session did not touch,
404 `not_found`, 409 `broken`.

### Workspaces

The web app's tabs and panes. There is one **workspace** for no session
and one for each session that has been entered, and one of them is **in
use**. They live in the database, not the vault, so they have no history.
Only a signed-in browser can use these endpoints: API keys get 403.

**Workspace**:

```json
{"tabs": [{"path": "Fall 2026/CS451/Q&A.md", "line": 42},
          {"path": "Fall 2026/CS451/Slides/05 - Graphs.pdf", "page": 3}],
 "main": {"path": "Fall 2026/CS451/Q&A.md", "line": 42},
 "side": {"path": "Fall 2026/CS451/Slides/05 - Graphs.pdf", "page": 3}}
```

A **place** is a path and where you were in it: `line` (a note's source
line, from 1), `page` (a PDF's page) or `frac` (how far down, 0 to 1).
Absent means the top. `main` is the last file shown in the main pane, and
`side` is the second pane, `null` when the view is not split. There are at
most 40 tabs, each path once. Paths must be clean vault paths, and the
saved JSON is at most 64 KiB. Anything else gets 400 `bad_request`.

Paths follow the vault. A move made through the app rewrites every
workspace that names the item or a folder holding it, and a tab that would
then repeat another is dropped. A deleted file keeps its tab, so it comes
back when the file is restored. Renaming a session's folder within
`Sessions/` keeps its workspace, and so does deleting and restoring it. A
new session named like a deleted one starts with an empty workspace.

#### `GET /api/workspace`

`{"session": "", "version": 7, "workspace": Workspace}`. `session` is the
workspace in use, `""` for none. When the session in use no longer exists,
the default workspace becomes the one in use and the answer adds
`"left": "<id>"`, once.

With `?session=<id>` it is that session's workspace as it was left, without
entering it. 404 `not_found` for an unknown session.

#### `PUT /api/workspace`

```json
{"session": "", "baseVersion": 7, "workspace": Workspace}
```

Saves a workspace, which need not be the one in use. `baseVersion` is the
version you read, 0 for one never saved. Response: `{"version": 8}`. 409
`stale` when it has changed since, with the saved one as `session`,
`version` and `workspace`, so a client can redo its change on it. A save
to a session renamed since goes to its new name, and the rename changed the
version, so it gets 409 with the new name as `session`. 404 `not_found` for
an unknown session.

#### `POST /api/workspace/enter`

`{"session": "CS451 questions"}` makes that session's workspace the one in
use and records the web app's changes in the session. `{"session": ""}`
goes back to the default workspace and stops recording. Response: as `GET /api/workspace`. 404 `not_found` for an
unknown session.

## MCP endpoint

#### `POST /mcp`

A [Model Context Protocol](https://modelcontextprotocol.io) server over
Streamable HTTP, built with the official Go SDK. It is stateless: there are
no MCP sessions, every request stands alone, and responses are plain JSON,
never an event stream. `GET` and `DELETE` get 405.

**Auth.** Every request needs an API key, `Authorization: Bearer myac_…`.
A missing key gets a plain 401. An invalid or revoked key gets 401 with
`WWW-Authenticate: Bearer error="invalid_token"`. Nothing else is checked
first. Cookies do not count. There is no OAuth, and nothing is served at
`/.well-known/`. Request bodies are capped at 4 MiB (413).

**Read-only keys** get a server with the read tools only, and its
instructions say so. Calling a write tool with one is an unknown tool. The
write tools also check the key themselves.

**Instructions** tell Claude what the vault is, to search first and read
only the places found, the note syntax, how `baseHash` and conflicts work,
which skills to load (`how-i-learn`, `using-the-vault`, `session-recap`,
`session-notes`), and what `viewing`, `show` and `status` are for. For a read-write key they can end with two notes.
When a sync target is behind the schedule, one names it and how many items
changed, and asks Claude to load `schedule-and-calendar` and offer the user
a sync. When a session is open for the key, the other names it and when it
was last active, and asks Claude to resume it if the conversation goes on
with it, or else to close it. Both are added at `initialize` and
`server/discover`. The whole stays under 2,048 characters, where clients
have cut it.

**Results** are marked cacheable with scope `private` (per key).

**Tools.** Each change is made as the key (`key:<name>`) and shows in the
history and the live event stream under that name. Errors are tool errors
whose text starts with one of the API's error codes (`conflict`, `busy`,
`not_found` and so on, see Errors) and says what to do next. A conflict gives the file's
current hash. busy names who holds the lease and until when. A path that is
not there gets up to three that are named like it. Hashes are cut to 16
characters, and results leave out what is empty or what Claude sent.

| Tool | Read-only key | |
|---|---|---|
| `list_folder` | yes | each folder's path on a line ending in `/`, then its files with size and date. `recursive` lists everything under it (not `.trash`), with more than 20 images in a folder as a count. Cut off at 40 KB |
| `read_file` | yes | two blocks: JSON (`hash`, `lines` such as `71-86 of 358`, `nextOffset`, `note`, `lease`), then the text. `offset` and `limit` pick the lines, at most 2,000 and 40 KB: pass `nextOffset` as `offset` to go on. A PDF gives the text of its pages, which `offset` and `limit` then count (at most 200), and `pages` in place of `lines`. A page over 40 KB of text is cut, and says so. `version` reads an old version. PNG, JPEG, GIF and WebP up to 4 MiB come back as images. Anything else gives only the hash, and a note to use the HTTP door |
| `search` | yes | places with the words of `query`, best first, grouped by file (`limit`, 8 or up to 50) and in one folder or file with `path`. See Search below |
| `get_links` | yes | the files a note links to, each once with the headings or pages, and the notes that link to it |
| `file_history` | yes | a file's versions, newest first, up to 100, with who made each |
| `get_skill` | yes | no `name`: every skill, with any problem. A `name`: that skill's `SKILL.md` and the names of its other files. For clients that do not load served skills |
| `read_slide` | yes | one page of a PDF (`path`, `page` from 1) as two blocks: JSON (`path`, `page`, `pages`), then the page as an image. See Slides below |
| `status` | yes | what changed since the key was last here, the open session and the calendar. See Status below |
| `viewing` | yes | what the user has open: the file, slide or lines in each pane, the slide panel, and the question or box they selected, with how old the report is |
| `show` | no | open a file (`path`) in the user's browser at a `page`, a `heading` (or a question's title) or a `line`. Waits up to 2 seconds and says what happened: shown, offered as a button because the editor is open, waiting for a window out of sight, or no browser has the app open |
| `write_file` | no | create a file (no `baseHash`) or replace it (`baseHash` from your last read). Text only. A note with new syntax problems is refused, see below |
| `edit_file` | no | make `edits`, a list of `oldText`, `newText` and `replaceAll`, in order: up to 100, all or none. Each `oldText` must occur once, unless `replaceAll` is set. Needs `baseHash`. A note with new syntax problems is refused, see below |
| `move` | no | rename or move a file (`baseHash`) or a folder. A file renamed to `.md` is checked as a new note, see below |
| `delete` | no | move a file (`baseHash`) or a folder to `.trash/`. Nothing in the trash can be deleted here |
| `checkpoint` | no | commit to the history now, with a message |
| `upload_key` | no | a single-use upload key for a `folder`: JSON (`key`, `url`, `expiresAt`, `example`). `url` is `POST /api/upload/{folder}` at the address Claude connected to (from a trusted proxy, its `X-Forwarded-Host`). See Upload keys under Authentication |
| `query_schedule` | yes | today's date, each schedule's path and hash, and the items matching `from`, `to`, `course` and `status`, up to 150. `courses` adds each course's links, weight rows and notes |
| `schedule_changes` | yes | what a sync `target` has not seen yet, then what to do with it. See Calendar sync |
| `add_schedule_item` | no | add a deadline to a `course` (`title`, `due`, `time`, `start`, `weight`, `baseHash`, and `path` if several schedules have the course). Gives the item and the schedule's new hash |
| `update_schedule_item` | no | `POST /api/schedule/items/{id}`. Gives the item and the schedule's new hash |
| `record_schedule_sync` | no | record that a `target` has seen the changes up to `cursor`. See Calendar sync |
| `list_sessions` | yes | sessions most recent first (`course`, `status` `open`, `closed` or `all`, `limit` up to 100): title, course, parent, last day used, points and recap path, and which one is open for the key |
| `open_session` | no | start a session (`title`, optional `course` and `parent`): makes its folder, `session.yaml`, `Notes.md` and `Recap.md`, and opens it for the key |
| `resume_session` | no | open an existing session for the key by `name` (its title or id, case and spacing ignored). Gives its recap, the questions in its notes with their numbers and lines, both hashes and up to 100 of its files. An unknown name lists similar titles |
| `close_session` | no | close the session open for the key, or one by `name` |
| `set_aliases` | no | name the session's files (`aliases`: `path` and `alias` pairs), in the open session or one named by `session` |

**Search.** The result is text, each file's path once and then its places:

```
Fall 2026/CS451/Rewritten notes/05 - Graphs.md
  71-86 PageRank > Random jumps
    …with probability d the surfer follows a link…
Fall 2026/CS451/Slides/05 - Graphs.pdf
  p.25
    …
```

`71-86` are the lines to read, `p.25` the page. The first three files give up
to three places, the rest one, and a `path` that is one file up to `limit`.
Places with every word come first. With few of those, places with some of
them follow, and when none has all, a first line says so. Common words are
ignored and word endings are trimmed (`converging` finds "converge"). A
file found by its name alone has no place. `Skills/` is searched only when
`path` is in it.

**Syntax.** `write_file` and `edit_file` parse a `.md` file before and
after the change ([syntax.md](syntax.md)). If the new text has a
problem the old text did not, nothing is written and the error starts
`bad_syntax:`, with up to 10 problems as `line N, at "text": message`.
The old text is the version `baseHash` names: a file not at that version
is a `conflict`, checked first. A `move` that makes a file a note checks
it as a new note, with no old text. A note a key writes is at most 1 MiB
(`too_large:`). The same check covers a key's writes over HTTP.

While a session is open for the key, `read_file`, `read_slide`,
`write_file`, `edit_file` and `move` are recorded in it (see Sessions). A
read-only key can list sessions but records nothing.

**Slides.** `read_slide` runs poppler's `pdfinfo` and `pdftoppm` on the PDF
as it is now (old versions stay on the HTTP door). It sends no page text,
which `read_file` gives: extracted text is often out of order, and has no
diagrams or formulas. The image is a PNG whose longest side is 1568 px, the most a
standard-resolution Claude model keeps, so a slide costs about 1,600 to
2,400 image tokens. A PNG over 1 MiB is sent as a JPEG (quality 85). The
file is opened like every other vault file, so a symlink or a path out of
the vault is `not_found` or `bad_path`, and poppler gets only the open
file, never a path. There is no shell, the tools get an empty environment,
their messages are discarded, the runs share a 30 second deadline, each
one's output is capped, and at most two pages are read at once. Errors:
`not_pdf` (not a `.pdf`), `bad_page` (gives the page count), `bad_pdf`
(damaged, not a PDF, or needs a password), `too_large` (over 1 MiB even as
a JPEG), `timeout`, and `unavailable` when the server has no
poppler-utils.

**Status.** `status` takes no arguments. *Last here* is the key's latest
MCP connect (`initialize` or `server/discover`) before its current visit.
Connects less than 10 minutes apart are one visit, so a client that
reconnects mid-conversation keeps its window. Before a key's second visit
it is when the key was created. The result is JSON, then a short summary
in words:

```json
{"lastHere": "2026-12-18T17:02:11-05:00", "since": "your previous visit",
 "changes": 37, "files": 12, "byActor": {"web": 30, "outside the app": 5, "key:phone": 2},
 "latest": [{"path": "Fall 2026/CS451/Q&A.md", "change": "edited", "at": "…", "times": 14, "by": ["web"]},
            {"path": "Fall 2026/CS451/old.md", "change": "moved", "to": "Fall 2026/CS451/new.md", "at": "…", "times": 1, "by": ["web"]}],
 "note": "…", "session": {…}, "calendar": [{"name": "google-calendar", "pending": 4, …}]}
```

`since` is `your previous visit`, `this key was created`, or `the start of
the change log`. The key's own changes are left out. `latest` has a line
per path, newest first, up to 50 (and 20 KB), with its latest change:
`created`, `edited`, `restored`, `created folder`, `moved`, `moved to the
trash`, `deleted for good` or `changed outside the app`. `note` counts the
rest. Changes made in the app are logged as they happen. Changes made
outside it are found by the next history commit, within the sync
interval. The log keeps 90 days. For a read-write key `session` is the
session open for it, and the summary ends with the same calendar and
session notes as the instructions at connect time. A read-only key gets
the changes and `calendar` only.

**Skills.** The server offers the skills extension
(`io.modelcontextprotocol/skills`): `skills/list` and `skills/get` describe
each loadable skill in `Skills/` (see `GET /api/skills`), and
`resources/read` reads its files at `skill://<name>/<path>`, such as
`skill://how-i-learn/SKILL.md`. Each file is listed with a `sha256:` digest
and its size. Only files of skills that load can be read this way. A
skill with a problem is left out until it is fixed.

The SDK's own log is discarded, because its messages can quote request
bodies. The request log records `/mcp` like every route: method, path,
status, size, duration, IP and actor, never the key or the body. A panic
in a handler is logged with its stack and answered as an internal error,
so one bad request does not stop the server.

```bash
claude mcp add --transport http --scope user myacademia https://academia.example.com/mcp \
  --header "Authorization: Bearer myac_…"
```
