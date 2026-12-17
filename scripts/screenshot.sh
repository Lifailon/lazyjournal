#!/bin/sh
set -e

. "$(dirname "$0")/helpers.sh"

cleanup() {
    stop
    rm -f terminal.ansi screenshot.png
}

trap cleanup EXIT

start lazyjournal
wait_for "log"
send C-t
send "log"
send Tab Tab Tab Right
wait_for "logporter"
send Enter
wait_for "time|level"
send BTab BTab BTab BSpace BSpace BSpace Tab Tab Tab M-Down Tab Up Up
send "duration=\S+"
show 3 > terminal.ansi
cat terminal.ansi

if ! command -v termshot >/dev/null 2>&1; then
    go install github.com/homeport/termshot/cmd/termshot@latest
fi
if ! command -v convert >/dev/null 2>&1; then
    sudo apt-get update && sudo apt-get install -y imagemagick
fi

INPUT_BACKGROUND="#151515"
OUTPUT_BACKGROUND="#21252B"

termshot --raw-read terminal.ansi --filename screenshot.png
convert screenshot.png -fuzz 3% -fill "$OUTPUT_BACKGROUND" -opaque "$INPUT_BACKGROUND" demo.png