#!/bin/sh
# SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
# SPDX-License-Identifier: MIT
# demo.sh: re-renders demo.gif, the README's demo. Builds the GUI in Wails
# server mode and origin-fake with a survey sky (SKY, default
# CDS/P/DSS2/color; network needed), drives the frontend in headless Chrome
# (scripts/demo.mjs; CHROME=path if needed), and encodes the screenshots
# with ffmpeg and gifsicle. TILE_WAIT is the seconds allowed for the
# target's survey tile (default 50: CDS's timeout, then ESA's mirror). Run
# from the module root.
set -eu
FAKE=127.0.0.1:18190
APP=127.0.0.1:18191
mkdir -p dist
CGO_ENABLED=0 go build -tags server -o dist/app-server ./app
go build -o dist/origin-fake ./cmd/origin-fake
tmp=$(mktemp -d)
mkdir "$tmp/home"
dist/origin-fake -listen "$FAKE" -announce 0 -live 1s -sky "${SKY:-CDS/P/DSS2/color}" >"$tmp/fake.log" 2>&1 &
fake=$!
HOME="$tmp/home" XDG_CONFIG_HOME="$tmp/home/.config" WAILS_SERVER_HOST=127.0.0.1 WAILS_SERVER_PORT=18191 \
  dist/app-server >"$tmp/app.log" 2>&1 &
app=$!
trap 'kill $fake $app 2>/dev/null; rm -rf "$tmp"' EXIT
sleep 2
APP=$APP FAKE=$FAKE OUT="$tmp/frames" node scripts/demo.mjs || { echo "--- fake log"; tail -20 "$tmp/fake.log"; exit 1; }
grep 'sky survey' "$tmp/fake.log" | tail -3
ffmpeg -loglevel error -y -framerate 0.8 -i "$tmp/frames/f%03d.png" \
  -vf "scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=192:stats_mode=full[p];[b][p]paletteuse=dither=sierra2_4a" \
  -loop 0 "$tmp/demo.gif"
gifsicle -O3 --lossy=30 "$tmp/demo.gif" -o demo.gif
ls -l demo.gif
