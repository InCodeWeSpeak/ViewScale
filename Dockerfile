# The app server, its pages and the daemon's builds, all built from source
# here: nothing the host needs but this file's builder. It sits at the
# repository root because the build needs web/ and vsmachine/ beside app-server/:
#
#   docker build -t viewscale .
#
# compose.example.yaml runs it, and lists its settings. Everything it keeps
# lives on the /data volume, the pages are in /web and the daemon's builds in
# /downloads. The release is the repository's VERSION, baked into the app
# server and every daemon build, so the version a Device is told and the one
# it runs agree. Each app server signs its own builds at start, with a key it
# makes in /data.
#
# The tools stay in the build stages; the image is the app server, the pages
# and the builds.

ARG GO_IMAGE=docker.io/library/golang:1.26

# The app server, for whatever this host runs.
FROM ${GO_IMAGE} AS app-server
WORKDIR /src
COPY app-server/go.mod app-server/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY app-server/ .
COPY VERSION /VERSION
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common.Version=$(cat /VERSION)" \
      -o /out/app-server . && mkdir /out/data

# The daemon's source, shared by its builds.
FROM ${GO_IMAGE} AS vsmachine-src
WORKDIR /src
COPY vsmachine/go.mod vsmachine/go.sum ./
# grdp is a patched copy in the tree (third_party/grdp/VIEWSCALE.md), named by
# a replace line, so its go.mod is needed before the download.
COPY vsmachine/third_party/grdp/go.mod third_party/grdp/go.mod
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY vsmachine/ .
COPY VERSION /VERSION

# Windows: no C, so Go cross-compiles both from anywhere. Each build links
# the resource made for its architecture first: the icon, the manifest and
# versioninfo.json, with the version from VERSION, which Properties shows.
FROM vsmachine-src AS vsmachine-windows
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -eu; v=$(cat /VERSION); mkdir /out; \
    major=${v%%.*}; rest=${v#*.}; minor=${rest%%.*}; patch=${rest#*.}; \
    go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.4.1; \
    for arch in amd64 arm64; do \
      if [ "$arch" = arm64 ]; then target="-arm -64"; else target=-64; fi; \
      goversioninfo $target -o resource_windows_$arch.syso \
        -ver-major "$major" -ver-minor "$minor" -ver-patch "$patch" -ver-build 0 \
        -product-ver-major "$major" -product-ver-minor "$minor" -product-ver-patch "$patch" -product-ver-build 0 \
        -file-version "$v" -product-version "$v" versioninfo.json; \
      CGO_ENABLED=0 GOOS=windows GOARCH=$arch go build -trimpath \
        -ldflags "-s -w -H windowsgui -X main.version=$v" -o /out/vsmachine-windows-$arch.exe .; \
    done

# Linux: the daemon links libpipewire through cgo for Wayland screen capture,
# so each build needs a C compiler and PipeWire's headers for its
# architecture: this host's own, and for the other a cross compiler and that
# architecture's headers through Debian's multiarch.
FROM vsmachine-src AS vsmachine-linux
RUN set -eu; here=$(dpkg --print-architecture); \
    case $here in amd64) other=arm64 cross=gcc-aarch64-linux-gnu ;; arm64) other=amd64 cross=gcc-x86-64-linux-gnu ;; \
      *) echo "cannot build the Linux daemon on $here" >&2; exit 1 ;; esac; \
    dpkg --add-architecture "$other" && apt-get update && \
    apt-get install -y --no-install-recommends gcc libc6-dev pkg-config libpipewire-0.3-dev \
      "$cross" "libc6-dev:$other" "libpipewire-0.3-dev:$other" && \
    rm -rf /var/lib/apt/lists/*
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -eu; v=$(cat /VERSION); here=$(dpkg --print-architecture); mkdir /out; \
    for arch in amd64 arm64; do ( \
      if [ "$arch" != "$here" ]; then \
        case $arch in arm64) triple=aarch64-linux-gnu ;; amd64) triple=x86_64-linux-gnu ;; esac; \
        export CC=$triple-gcc PKG_CONFIG_LIBDIR=/usr/lib/$triple/pkgconfig:/usr/share/pkgconfig; \
      fi; \
      CGO_ENABLED=1 GOOS=linux GOARCH=$arch go build -trimpath \
        -ldflags "-s -w -X main.version=$v" -o /out/vsmachine-linux-$arch . ); \
    done

FROM gcr.io/distroless/static-debian12:nonroot
# GitHub shows the image on the repository it names.
LABEL org.opencontainers.image.source=https://github.com/InCodeWeSpeak/ViewScale
COPY --from=app-server /out/app-server /app-server
COPY web /web
# The license travels with the program.
COPY LICENSE /LICENSE
COPY vsmachine/downloads/join.sh vsmachine/downloads/join.ps1 /downloads/
COPY --from=vsmachine-windows /out/ /downloads/
COPY --from=vsmachine-linux /out/ /downloads/
COPY --from=app-server --chown=nonroot:nonroot /out/data /data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/app-server"]
