# myacademia

**Ask more, write less.** A DIY Obsidian for learning with Claude.

![Claude answering a CS370 question on the left, the notes it wrote on the right](docs/images/claude.png)

Claude is a great tool to learn with, but chats are terrible at organization.
Note apps like Notion and Obsidian are great at it, but they can feel bloated,
their plugins don't work together as one experience, and they aren't organized
for learning.

In my experience, writing notes is useless. What works is reading, asking
questions and seeing examples, then having a summary of the important details to
help me recall them later.

myacademia bridges this gap. Claude answers your questions and writes the notes,
in an interface you can build the way you want, with everything saved to git.

- **Learn by asking**: your questions, examples and a recap, kept in one session
- **Organized for courses**: slides, notes and deadlines in one place
- **Easy to upload**: ask Claude to upload files from your device
- **Saved to git**: every change is committed, with automatic pushes to your own repo
- **Yours to change**: small and simple, so your AI can build what you're missing
- **Easy to host**: one server for one user, and Claude connects over MCP

## Sessions

Ask a run of questions and Claude keeps them in a session. The notes have every
question in full, with diagrams you can step through and demos you can play with.
The recap is the short version for when you come back.

Say "show me" and Claude opens the exact slide or note on your screen, with a
button to go back to where you were.

| Notes | Recap |
|---|---|
| ![What is Forward Euler, explained with its formula and code](docs/images/notes.png) | ![The recap of a session](docs/images/recap.png) |

## Schedule

Put a `Schedule.md` in any folder and its deadlines show up on your dashboard.
Claude can fill it in from a syllabus and sync it to your calendar.

| Dashboard | Schedule.md |
|---|---|
| ![What is due this week](docs/images/dashboard.png) | ![A schedule with its courses](docs/images/schedule.png) |

## Git-backed

Every change is a commit, with who made it: you or Claude. Look back at any
version, restore it, and automatically push the whole thing to a private repo as
a backup. A new server with an empty vault restores itself from it.

![The versions of a note, and what Claude changed in one](docs/images/history.png)

## Also in there

- **Split view and tabs** that remember where you were
- **Search** over notes and the text inside PDFs
- **Skills**: notes that tell Claude how you like to learn, edited in the app

## Run it

```bash
cp .env.example .env    # set a username and password
docker compose up -d
```

Open http://127.0.0.1:8080 and sign in, then go to Settings, Connect Claude to
get a key and the setup command.

To try it from source with some sample notes:

```bash
nix develop
make web sample
ACADEMIA_USERNAME=me ACADEMIA_PASSWORD='a long passphrase' go run ./cmd/academia -plain-http
```

## Everything is local

It's a very simple app. Run it on any machine: it runs in Docker, with no
external dependencies and no external database. Everything is saved in one
mounted folder, and you can optionally add a git repository to back it up.

Feel free to host it on your own server with a domain. That lets you reach it
from any device, and use it with Claude on the web. This repository doesn't show
you how though, just make sure it's behind HTTPS.

## Docs

[Guide](docs/guide.md) · [Note syntax](docs/syntax.md) · [Configuration](docs/configuration.md) · [API](docs/api.md) · [Development](docs/development.md)
