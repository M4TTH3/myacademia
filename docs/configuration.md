# Configuration

## Toolchain

`flake.nix` holds the toolchain, pinned by `flake.lock`. `nix develop` gives
Go 1.27, Node 26, [jj](https://jj-vcs.github.io/jj/) and poppler-utils, with
`CGO_ENABLED=0`. `nix flake update` moves it all to the latest nixpkgs. When
nixpkgs lags a Go patch release, Go fetches the one `go.mod` names.
poppler is a slim build without cairo, glib, curl or nss, so it compiles
from source once per nixpkgs update, in about a minute.

Without Nix, install those yourself:

- jj is required. The server refuses to start without it.
- poppler-utils (`pdfinfo`, `pdftoppm`) is for Claude's slides tool.
  Without it the server logs a warning and the tool says it cannot read
  PDFs.
- Node 26 builds the web app. The server and its tests do not need it.
- Cgo is never used. Build with `CGO_ENABLED=0`, which the Makefile sets.

| Command | |
|---|---|
| `make web` | install the frontend from the lockfile, check it, build `web/dist` |
| `make sample` | copy the sample vault into `./data/vault` if it is empty |
| `make check` | Go vet, tests and build |
| `make web-check` | the web app's typecheck and tests |

## Flags

| Flag | Default | |
|---|---|---|
| `-listen` | `127.0.0.1:8080` | address to listen on |
| `-data` | `./data` | data directory: `vault/` and `state/` |
| `-frontend` | `./web/dist` | the built web app |
| `-sync-interval` | `5m` | how often the index catches up with the files and changes are committed to jj |
| `-max-upload-mb` | `256` | largest file an upload or write may create, in MiB |
| `-plain-http` | off | session cookie without TLS, for local development only |
| `-trusted-proxies` | none | comma-separated IPs or CIDRs of reverse proxies whose `X-Forwarded-For` is trusted |

## Environment

| Variable | |
|---|---|
| `ACADEMIA_USERNAME` | the sign-in name. Changing it signs out every browser |
| `ACADEMIA_PASSWORD` | the password. Changing it signs out every browser |
| `TZ` | the server's time zone, such as `America/New_York`. It decides the date a deadline ticked off by Claude or the API is marked done |

API keys keep working until you revoke them in Settings.

## Docker

`docker compose pull` gets the image GitHub Actions publishes from `main`.
`docker compose up -d --build` builds it here.

The image is built with Nix from the same `flake.nix`. It holds only the
server, the web app, and the Nix closure of jj, the slim poppler, a fallback
font, time zones and busybox (for the health check). It has no package
manager and runs as uid 10001. Building the arm64 image under emulation
compiles poppler far more slowly, so CI keeps that layer in its cache.

The compose file publishes port 8080 on 127.0.0.1 only, with a read-only
root filesystem and no capabilities. Put a reverse proxy with TLS in front
that passes the `Host` header through. Claude's desktop connectors call the
server from Anthropic's cloud, so for them it must be public over HTTPS on
port 443.

The compose file trusts `X-Forwarded-For` from Docker's networks, so sign-in
rate limiting sees real client addresses. The server warns once if it gets
the header from anyone else. Data lives in the `academia-data` volume. A
bind mount works too if the directory is owned by uid 10001.
