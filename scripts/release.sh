#!/bin/sh
set -e
cd "$(dirname "$0")/.."
OUT=${1:-dist}
GOOS=${GOOS:-linux}
GOARCH=${GOARCH:-amd64}
CGO_ENABLED=${CGO_ENABLED:-0}
GOWORK=${GOWORK:-off}
export GOOS GOARCH CGO_ENABLED GOWORK
suffix=
[ "$GOOS" = windows ] && suffix=.exe
mkdir -p "$OUT"
go build -trimpath -ldflags='-s -w' -o "$OUT/bot$suffix" ./cmd/bot
go build -trimpath -ldflags='-s -w' -o "$OUT/emoji-pick$suffix" ./cmd/emoji-pick
echo "release artifacts in $OUT ($GOOS/$GOARCH cgo=$CGO_ENABLED)"
