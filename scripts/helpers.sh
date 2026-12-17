TERM=xterm-256color

start() {
    WIDTH=180
    HEIGHT=50
    case "$1" in
        ''|*[!0-9]*) ;;
        *) WIDTH="$1"; shift ;;
    esac
    case "$1" in
        ''|*[!0-9]*) ;;
        *) HEIGHT="$1"; shift ;;
    esac
    tmux new-session -d -s "$TERM" -x "$WIDTH" -y "$HEIGHT" "$*"
}

show() {
    flags="-pe"
    delay=""
    for arg in "$@"; do
        case "$arg" in
            false|0) flags="-p" ;;
            ''|*[!0-9.]*) ;;
            *) delay="$arg" ;;
        esac
    done
    [ -n "$delay" ] && sleep "$delay"
    tmux capture-pane -t "$TERM" "$flags" 2>/dev/null || true
}

send() {
    tmux send-keys -t "$TERM" "$@"
}

wait_for() {
    PATTERN="$1"
    TIMEOUT="${2:-100}"
    counter=0
    while ! show false | grep -Eq "$PATTERN"; do
        counter=$((counter + 1))
        [ "$counter" -ge "$TIMEOUT" ] && {
            echo "Waiting timeout: $PATTERN" >&2
            exit 1
        }
        sleep 0.1
    done
}

stop() {
    tmux kill-session -t "$TERM" 2>/dev/null || true
}