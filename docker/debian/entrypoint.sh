#!/bin/sh

TTYD_MODE=$(printf '%s' "$TTYD" | tr '[:upper:]' '[:lower:]')
if [ "$TTYD_MODE" = "true" ]; then
    THEME_JSON="{\"background\":\"${BACKGROUND:-#1e1e2e}\",\"foreground\":\"${FOREGROUND:-#cdd6f4}\"}"
    TTYD_OPTIONS=(
        -W
        -p "${PORT:-5555}"
        -t "theme=${THEME_JSON}"
        -t "fontSize=${FONT_SIZE:-14}"
    )

    TTYD_USER=$(printf '%s' "$USERNAME" | tr -d '[:space:]')
    TTYD_PASS=$(printf '%s' "$PASSWORD" | tr -d '[:space:]')
    if [ -n "$TTYD_USER" ] && [ -n "$TTYD_PASS" ]; then
        TTYD_OPTIONS+=(-c "${TTYD_USER}:${TTYD_PASS}")
    fi

    if [ -f "$CERT" ] && [ -f "$KEY" ]; then
        TTYD_OPTIONS+=(-S -C "$CERT" -K "$KEY")
    fi
    
    exec ttyd "${TTYD_OPTIONS[@]}" lazyjournal "$@"
else
    exec lazyjournal "$@"
fi