#!/bin/sh
# Builds ambot for $GOOS/$GOARCH and packs it with the README and the license
# into am4bot-$TAG-$GOOS-$GOARCH.tar.gz (.zip for Windows) in the current
# directory. Used by .github/workflows/release.yaml.
set -eu

: "${TAG:?}" "${GOOS:?}" "${GOARCH:?}"

pkg=github.com/prometheus/common/version
name="am4bot-${TAG}-${GOOS}-${GOARCH}"
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

binary=am4bot
if [ "$GOOS" = windows ]; then
    binary=am4bot.exe
fi

go build -v -o "$dir/$binary" -ldflags "\
    -X $pkg.Version=${TAG} \
    -X $pkg.Branch=${TAG} \
    -X $pkg.Revision=$(git rev-parse HEAD) \
    -X $pkg.BuildUser=$(id -un)@$(hostname) \
    -X $pkg.BuildDate=$(date -u '+%Y-%m-%dT%H:%M:%SZ')" ./cmd/ambot

cp LICENSE README.md "$dir"

if [ "$GOOS" = windows ]; then
    rm -f "$name.zip"
    (cd "$dir" && zip -q - LICENSE README.md "$binary") > "$name.zip"
else
    tar -czf "$name.tar.gz" -C "$dir" --owner=0 --group=0 LICENSE README.md "$binary"
fi
