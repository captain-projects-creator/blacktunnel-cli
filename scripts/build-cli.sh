#!/usr/bin/env bash
# Reproducible build of the BLACKTUNNEL CLI for all release targets.
#   scripts/build-cli.sh VERSION OUT_DIR
# Environment (optional):
#   BLACKTUNNEL_DEFAULT_GATEWAY  default gateway URL compiled in (default wss://connect.blacktunnel.online)
#   BLACKTUNNEL_COPYRIGHT_YEAR   year in the Windows version resource (default: current year)
#   BLACKTUNNEL_ICON             .ico for the Windows exe (default: assets/icon.ico)
#   BLACKTUNNEL_SRC              folder with cli/ and gateway/ (default: this repository)
# Same inputs + same Go version => byte-identical binaries (-trimpath, -buildvcs=false, no cgo).
set -euo pipefail
VERSION="${1:?usage: build-cli.sh VERSION OUT_DIR}"
OUT="${2:?usage: build-cli.sh VERSION OUT_DIR}"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || { echo "invalid version: $VERSION" >&2; exit 1; }
# BLACKTUNNEL_SRC: folder that contains cli/ and gateway/ (default: this repository).
REPO="${BLACKTUNNEL_SRC:-$(cd "$(dirname "$0")/.." && pwd)}"
GATEWAY="${BLACKTUNNEL_DEFAULT_GATEWAY:-wss://connect.blacktunnel.online}"
YEAR="${BLACKTUNNEL_COPYRIGHT_YEAR:-$(date +%Y)}"
ICON="${BLACKTUNNEL_ICON:-$REPO/assets/icon.ico}"
WINRES_VERSION=v0.3.3

export CGO_ENABLED=0 GOFLAGS="-trimpath -buildvcs=false" GOTELEMETRY=off
mkdir -p "$OUT"; OUT="$(cd "$OUT" && pwd)"

# Windows version resource (product name, version, description, icon). go-winres is pinned.
GOBIN_DIR="${GOBIN:-$(go env GOPATH)/bin}"
WINRES="$GOBIN_DIR/go-winres"
[[ -x "$WINRES" || -x "$WINRES.exe" ]] || GOBIN="$GOBIN_DIR" go install "github.com/tc-hib/go-winres@$WINRES_VERSION"
trap 'rm -f "$REPO"/cli/cmd/blacktunnel/rsrc_windows_*.syso' EXIT
(cd "$REPO/cli" && "$WINRES" simply --arch amd64 --out cmd/blacktunnel/rsrc --manifest cli \
  --product-name BLACKTUNNEL --file-description "BLACKTUNNEL command-line agent" \
  --product-version "$VERSION" --file-version "$VERSION" --original-filename blacktunnel.exe \
  --copyright "Copyright (c) $YEAR BLACKTUNNEL" --icon "$ICON")

for target in windows/amd64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os="${target%/*}"; arch="${target#*/}"; ext=""; [[ "$os" == windows ]] && ext=".exe"
  (cd "$REPO/cli" && GOOS="$os" GOARCH="$arch" go build \
    -ldflags "-s -w -X main.Version=$VERSION -X github.com/blacktunnel/cli/internal/config.DefaultGateway=$GATEWAY" \
    -o "$OUT/blacktunnel-$os-$arch$ext" ./cmd/blacktunnel)
done
{
  echo "version=$VERSION"
  echo "go=$(go env GOVERSION)"
  echo "goflags=$GOFLAGS"
  echo "cgo=$CGO_ENABLED"
  echo "default_gateway=$GATEWAY"
  echo "go_winres=$WINRES_VERSION"
  echo "copyright_year=$YEAR"
} > "$OUT/BUILDINFO"
# Text-mode format ("<hash>  <name>") on every OS; Git Bash on Windows would otherwise write "<hash> *<name>".
(cd "$OUT" && sha256sum blacktunnel-* | sed 's/ \*/  /' > UNSIGNED-SHA256SUMS)
echo "built $VERSION into $OUT"
