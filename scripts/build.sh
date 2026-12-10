#!/bin/sh
set -eu
: "${VERSION:=dev}" "${COMMIT:=unknown}" "${BUILD_DATE:=unknown}" "${REPO:=}"
case "$VERSION" in ''|*[!a-zA-Z0-9._+-]*) echo "Invalid VERSION" >&2; exit 1;; esac
case "$COMMIT" in ''|*[!a-zA-Z0-9._+-]*) echo "Invalid COMMIT" >&2; exit 1;; esac
case "$BUILD_DATE" in ''|*[!a-zA-Z0-9._:+-]*) echo "Invalid BUILD_DATE" >&2; exit 1;; esac
case "$REPO" in *[!a-zA-Z0-9._/-]*) echo "Invalid REPO" >&2; exit 1;; esac
[ "$#" -eq 1 ] || { echo "Usage: build.sh output" >&2; exit 1; }
CGO_ENABLED=0 go build -trimpath -tags release \
  -ldflags "-s -w -X solana-trader/internal/version.Version=$VERSION -X solana-trader/internal/version.Commit=$COMMIT -X solana-trader/internal/version.BuildDate=$BUILD_DATE -X solana-trader/internal/version.Repository=$REPO" \
  -o "$1" ./cmd/server
