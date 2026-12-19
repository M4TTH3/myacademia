---
name: vault-over-http
description: Upload, download and bulk work in the MyAcademia vault over plain HTTP with curl, for PDFs, images, zips and many files at once. Use from a shell when the MCP tools cannot move a binary file.
---

# The vault over HTTP

The MCP tools handle text. For binary files and bulk work, use the vault's JSON API with the same API key, from a shell (Claude Code).

## Setup

The server's address and key come from two environment variables:

```bash
echo "$MYACADEMIA_URL"          # such as https://academia.example.com
test -n "$MYACADEMIA_KEY" && echo "key is set"
```

If either is missing, ask the user to add both to the `env` section of `~/.claude/settings.json` (Settings, Connect Claude in the app shows the lines), then restart Claude Code. Never ask for the key in chat, never print it, and never write it into a file in the vault.

Every request sends the key as a header:

```bash
H="Authorization: Bearer $MYACADEMIA_KEY"
```

In a URL, percent-encode each path segment: `Fall%202026/CS451/Q%26A.md`.

## Common jobs

Upload one or more files into a folder (it is created if missing):

```bash
curl -sS -H "$H" -F "file=@05 - Graphs.pdf" -F "file=@frontier.png" \
  "$MYACADEMIA_URL/api/upload/Fall%202026/CS451/Slides"
```

An upload that would replace a file is refused with `exists`. To replace it, send its current hash: `-F 'baseHashes={"05 - Graphs.pdf":"<hash>"}'`.

Download a file, or a folder as a zip:

```bash
curl -sS -H "$H" -o "05 - Graphs.pdf" "$MYACADEMIA_URL/api/raw/Fall%202026/CS451/Slides/05%20-%20Graphs.pdf"
curl -sS -H "$H" -o CS451.zip "$MYACADEMIA_URL/api/download/Fall%202026/CS451"
```

Read a slide's text and its speaker notes from a downloaded deck:

```bash
pdftotext -f 7 -l 7 "05 - Graphs.pdf" -
```

List everything, or search:

```bash
curl -sS -H "$H" "$MYACADEMIA_URL/api/tree"
curl -sS -H "$H" "$MYACADEMIA_URL/api/search?q=pagerank&limit=20"
```

## Rules

- Changes need the hash they are based on, as with the MCP tools. A `409` is a conflict: read the file again. A `423` means the user is editing it: wait.
- A read-only key can download and search but not upload or change anything (`403`).
- Downloaded files are working copies. Put results back with an upload, never leave them as the only copy.
