# syntax=docker/dockerfile:1

# Every tool comes from flake.nix, pinned by flake.lock: the toolchain that
# builds the web app and the server, and the runtime the image ships (jj,
# poppler, a font). nix flake update moves them all to the latest.
ARG NIX_VERSION=2.36.1

# ---- build the web app and the server (pure Go, cross-compiled for the target) ----
FROM --platform=$BUILDPLATFORM nixos/nix:${NIX_VERSION} AS build
ARG TARGETOS TARGETARCH
ENV NIX_CONFIG="experimental-features = nix-command flakes"
COPY flake.nix flake.lock /flake/
RUN nix develop /flake#build --command true
WORKDIR /src
COPY go.mod go.sum ./
RUN nix develop /flake#build --command go mod download
COPY web/package.json web/package-lock.json web/
RUN cd web && nix develop /flake#build --command npm ci --ignore-scripts
COPY cmd cmd
COPY internal internal
COPY web web
RUN cd web && nix develop /flake#build --command sh -c 'npm run check && npm run build'
RUN nix develop /flake#build --command env GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/academia ./cmd/academia

# ---- the runtime's files and everything they need, for the target ----
FROM nixos/nix:${NIX_VERSION} AS runtime
ENV NIX_CONFIG="experimental-features = nix-command flakes"
COPY flake.nix flake.lock /flake/
# Seccomp filtering fails under the emulation used to build other platforms.
RUN nix build --option filter-syscalls false /flake#runtime --out-link /runtime \
 && mkdir -p /rootfs/nix/store /rootfs/tmp /data \
 && cp -a $(nix-store -qR /runtime) /rootfs/nix/store/ \
 && cp -a /runtime/. /rootfs/ \
 && chmod 1777 /rootfs/tmp

# ---- final image: no package manager, only what the server runs ----
FROM scratch
COPY --from=runtime /rootfs /
COPY --from=runtime --chown=10001:10001 /data /data
COPY --from=build /out/academia /usr/local/bin/academia
COPY --from=build /src/web/dist /app/web
ENV PATH=/usr/local/bin:/usr/bin
USER 10001:10001
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=60s --timeout=5s --start-period=10s \
  CMD ["wget", "-qO", "/dev/null", "http://127.0.0.1:8080/api/health"]
# ACADEMIA_USERNAME and ACADEMIA_PASSWORD come from the environment.
# Extra flags (for example -trusted-proxies) can be appended as the command.
ENTRYPOINT ["academia", "-listen", ":8080", "-data", "/data", "-frontend", "/app/web"]
