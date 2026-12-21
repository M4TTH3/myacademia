---
name: vault-over-http
description: Upload, download and bulk work in the myacademia vault over plain HTTP with curl, for PDFs, images, zips and many files a program changed at once. Use from a shell when the MCP tools would mean retyping a file.
---

# The vault over HTTP

## MCP or HTTP

Use the MCP tools for anything you write or edit as text: notes, edits, the schedule and sessions. Use HTTP from a shell (Claude Code) only for bytes you don't type: binary files such as PDFs and images, and files a program on your machine made, such as a bulk conversion or an import. Sending those through `write_file` would mean retyping them, which is slow and can change them by accident. Never use HTTP just to avoid typing a note.

## Uploading

Uploads need no setup. Call the `upload_key` tool with the vault folder the files go in. It returns a single-use `key` and the `url` to send them to. The key works for one request of up to 100 files, lasts 10 minutes, and writes only in that folder or below it, never in `Skills/` or hidden folders. Get a new key for each request.

```bash
KEY='<key from upload_key>'
URL='<url from upload_key>'
curl -sS --fail-with-body -H "Authorization: Bearer $KEY" \
  -F "file=@./05 - Graphs.pdf;filename=Slides/05 - Graphs.pdf" \
  -F "file=@./frontier.png;filename=Images/frontier.png" \
  "$URL"
```

- `filename=` is the file's path under the folder. Missing folders are created.
- A request is all or nothing. For more than 100 files, get a new key for each batch of 100.
- To replace a file, send the hash `read_file` gives for it (`limit` 1 reads little else): `-F 'baseHashes={"Notes/a.md":"<hash>"}'`, named as in `filename=`. Without it a file that exists is refused with `exists`. A stale hash is a `conflict`: read the file again. Either way nothing in that request is written.
- A note is checked as with `write_file`: one that adds syntax problems fails with `bad_syntax`, and one over 1 MiB with `too_large`.
- Before changing many files at once, tell the user what will change.
- If a local name holds `,` or `;`, wrap it in double quotes: `-F 'file=@"a;b.pdf"'`.
- Don't print the key or save it in a file. A used or expired key gets `401`: get a new one.
- If `upload_key` is missing from your tools, the connector has an old tool list. Ask the user to reconnect it.

## Downloading, searching and replacing

These use an API key. The server's address and key come from two environment variables:

```bash
echo "$MYACADEMIA_URL"          # such as https://academia.example.com
test -n "$MYACADEMIA_KEY" && echo "key is set"
```

If either is missing, ask the user to add both to the `env` section of `~/.claude/settings.json` (Settings, Connect Claude in the app shows the lines), then restart Claude Code. Never ask for the key in chat, never print it, and never write it into a file in the vault.

```bash
H="Authorization: Bearer $MYACADEMIA_KEY"
```

In a URL, percent-encode each path segment: `Fall%202026/CS451/Q%26A.md`.

Download a file, or a folder as a zip:

```bash
curl -sS -H "$H" -o "05 - Graphs.pdf" "$MYACADEMIA_URL/api/raw/Fall%202026/CS451/Slides/05%20-%20Graphs.pdf"
curl -sS -H "$H" -o CS451.zip "$MYACADEMIA_URL/api/download/Fall%202026/CS451"
```

To see one slide, use the `read_slide` tool instead.

List everything, or search:

```bash
curl -sS -H "$H" "$MYACADEMIA_URL/api/tree"
curl -sS -H "$H" "$MYACADEMIA_URL/api/search?q=pagerank&limit=20"
```

Replace a file by sending its current hash: `-F 'baseHashes={"05 - Graphs.pdf":"<hash>"}'` with the upload, using `$H` and `$MYACADEMIA_URL/api/upload/<folder>`.

## Rules

- Changes need the hash they are based on, as with the MCP tools. A `409` is a conflict: read the file again. A `423` means the user is editing it: wait.
- A read-only key can download and search but not upload or change anything (`403`).
- Downloaded files are working copies. Put results back with an upload, never leave them as the only copy.
