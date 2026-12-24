# Configuration

## Toolchain

`nix develop` gives Go, Node, jj and poppler, pinned by `flake.lock`.
`nix flake update` moves them to the latest nixpkgs. Poppler is a slim
build, compiled from source once per update.

Without Nix:

- jj is required.
- poppler-utils (`pdfinfo`, `pdftoppm`, `pdftotext`) is optional, for
  searching inside PDFs and for Claude to read slides.
- Node 26 only builds the web app.
- Build Go with `CGO_ENABLED=0`. The Makefile sets it.

| Command | |
|---|---|
| `make web` | build the web app into `web/dist` |
| `make sample` | copy the sample vault into `./data/vault` |
| `make check` | Go vet, tests and build |
| `make web-check` | web typecheck and tests |

## Flags

| Flag | Default | |
|---|---|---|
| `-listen` | `127.0.0.1:8080` | listen address |
| `-data` | `./data` | data directory |
| `-frontend` | `./web/dist` | the built web app |
| `-sync-interval` | `5m` | how often the index catches up and jj commits |
| `-max-upload-mb` | `256`, or `100` with a repository | largest file, in MiB |
| `-plain-http` | off | cookie without TLS, local only |
| `-trusted-proxies` | none | proxy IPs or CIDRs whose `X-Forwarded-For` is trusted |

## Environment

| Variable | |
|---|---|
| `ACADEMIA_USERNAME` | sign-in name |
| `ACADEMIA_PASSWORD` | password |
| `TZ` | time zone for deadline dates, such as `America/New_York` |
| `ACADEMIA_REPO_URL` | an SSH address to push the history to, such as `git@github.com:you/vault.git` |
| `ACADEMIA_REPO_KEY` | the deploy key's private key file |
| `ACADEMIA_REPO_KNOWN_HOSTS` | a known_hosts file, for a host other than GitHub |

Changing the username or password signs out every browser. API keys keep
working.

## Docker

`docker compose pull` gets the published image. `docker compose up -d
--build` builds it here.

The image holds the server, the web app, jj, git, ssh, poppler, a font,
time zones, CA certificates and busybox. It has no package manager and runs as uid 10001 with a
read-only root and no capabilities, on 127.0.0.1:8080.

Put a reverse proxy with TLS in front that passes `Host` through. For
Claude desktop the server must be public over HTTPS on port 443. Data lives
in the `academia-data` volume. A bind mount must be owned by uid 10001.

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

## Pushing the history

With `ACADEMIA_REPO_URL` set, the server pushes the vault's history to the
`main` branch of a git repository after each commit, as an offsite copy you
can clone. It pushes with `jj git push`, through a remote named `origin` and
a `main` bookmark in the vault's jj repository. A new address replaces the
remote.

1. Make an empty private repository, with no README.
2. Make a key for it alone:
   `ssh-keygen -t ed25519 -N "" -C myacademia -f repo-key`.
3. Add `repo-key.pub` to the repository as a deploy key with write access.
   On GitHub that is the repository's Settings, Deploy keys.
4. Give the private key to the user the server runs as:
   `sudo chown 10001 repo-key && sudo chmod 600 repo-key`.
5. Mount it read-only, as in `docker-compose.yml`, and set
   `ACADEMIA_REPO_URL` and `ACADEMIA_REPO_KEY` in `.env`.

A deploy key opens that one repository, where a personal SSH key or token
opens all of yours. Only SSH addresses are taken, so no token sits in the
address. ssh reads no other key, config or agent, and trusts only GitHub's
published host keys, which are built in. Another host needs
`ACADEMIA_REPO_KNOWN_HOSTS`.

Settings shows the last push, or why the last one did not happen. A push
that fails is tried again every sync interval. Pushes run in the
background and never hold up a change.

The server never pushes:

- to a GitHub repository anyone can read. It asks GitHub before each push.
- a file over `-max-upload-mb`. With a repository it defaults to 100, and
  the server does not start with more than 100 for GitHub, which refuses
  bigger files. No commit holds a file over the limit. A file put in the
  vault outside the app over the limit, or grown past it there, stays out
  of the history until it is under it, and the log names a grown one. If
  the history already holds a bigger file, from before a lower limit,
  Settings names it and nothing is pushed.
- over other commits. A repository whose `main` has commits the vault does
  not is refused, never overwritten.

The first push sends the whole history, and GitHub takes at most 2 GiB in
one push.
