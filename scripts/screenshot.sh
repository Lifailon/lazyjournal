#!/bin/sh
set -e

TERM=xterm-256color
SESSION=lazyjournal
COLS=180
LINES=50
INPUT_BACKGROUND="#151515"
OUTPUT_BACKGROUND="#21252B"
FILENAME="demo.png"

if ! command -v termshot >/dev/null 2>&1; then
    go install github.com/homeport/termshot/cmd/termshot@latest
fi
if ! command -v convert >/dev/null 2>&1; then
    sudo apt-get update && sudo apt-get install -y imagemagick
fi

start() {
    tmux new-session -d -s "$SESSION" -x "$COLS" -y "$LINES" "lazyjournal"
}

show() {
  clear
  tmux capture-pane -t "$SESSION" -pe 2>/dev/null
}

send() {
  tmux send-keys -t "$SESSION" "$@"
}

wait_for() {
  pattern="$1"
  timeout="${2:-100}"
  counter=0
  while ! show | grep -Eq "$pattern"; do
    counter=$((counter + 1))
    [ "$counter" -ge "$timeout" ] && {
        echo "Waiting timeout: $pattern" >&2
        exit 1
    }
    sleep 0.1
  done
  show
}

stop() {
    tmux kill-session -t "$SESSION" 2>/dev/null || true
}

cleanup() {
  stop
  rm -f terminal.ansi screenshot.png
}

trap cleanup EXIT

start
wait_for "log"
send C-t
send "log"
send Tab Tab Tab Right
wait_for "logporter"
send Enter
wait_for "time|level"
send BTab BTab BTab BSpace BSpace BSpace Tab Tab Tab M-Down Tab Up Up
send "duration=\S+"
show

sleep 5
show > terminal.ansi
termshot --raw-read terminal.ansi --filename screenshot.png
convert screenshot.png -fuzz 3% -fill "$OUTPUT_BACKGROUND" -opaque "$INPUT_BACKGROUND" "$FILENAME"