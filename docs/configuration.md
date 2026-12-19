# Configuration

## Toolchain

`nix develop` gives Go, Node, jj and poppler, pinned by `flake.lock`.
`nix flake update` moves them to the latest nixpkgs. Poppler is a slim
build, compiled from source once per update.

Without Nix:

- jj is required.
- poppler-utils (`pdfinfo`, `pdftoppm`) is optional, for the slides tool.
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
| `-max-upload-mb` | `256` | largest upload, in MiB |
| `-plain-http` | off | cookie without TLS, local only |
| `-trusted-proxies` | none | proxy IPs or CIDRs whose `X-Forwarded-For` is trusted |

## Environment

| Variable | |
|---|---|
| `ACADEMIA_USERNAME` | sign-in name |
| `ACADEMIA_PASSWORD` | password |
| `TZ` | time zone for deadline dates, such as `America/New_York` |

Changing the username or password signs out every browser. API keys keep
working.

## Docker

`docker compose pull` gets the published image. `docker compose up -d
--build` builds it here.

The image holds the server, the web app, jj, poppler, a font, time zones
and busybox. It has no package manager and runs as uid 10001 with a
read-only root and no capabilities, on 127.0.0.1:8080.

Put a reverse proxy with TLS in front that passes `Host` through. For
Claude desktop the server must be public over HTTPS on port 443. Data lives
in the `academia-data` volume. A bind mount must be owned by uid 10001.
