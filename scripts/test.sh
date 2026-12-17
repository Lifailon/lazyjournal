#!/bin/sh
set -e

. "$(dirname "$0")/helpers.sh"

cleanup() {
    stop
}

trap cleanup EXIT

start lazyjournal -p $(pwd)
wait_for "log"
send "colo"
send Tab Tab Right
wait_for "color"
send Enter
wait_for "debug, verbose, level, status, shutdown"
send BTab BTab BSpace BSpace BSpace BSpace
show 2