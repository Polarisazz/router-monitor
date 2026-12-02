#!/bin/sh
# router-monitor-go-start
# 持久化启动器 / 守护循环（无 Python）
PATH="/usr/sbin:/usr/bin:/sbin:/bin:${PATH:-}"
export PATH

DEST="${ROUTER_MONITOR_DIR:-/data/router-monitor}"
BIN="$DEST/router-monitor"
CFG="$DEST/config.json"
LOG="$DEST/monitor.log"
PIDF="$DEST/monitor.pid"
CHILDF="$DEST/child.pid"
STOPF="$DEST/stop.flag"
BIND_FILE="$DEST/bind.override"
ACTION="${1:-start}"

pid_of() {
    [ -f "$1" ] || return 1
    cat "$1" 2>/dev/null
}

is_alive() {
    [ -n "$1" ] && kill -0 "$1" 2>/dev/null
}

rotate_log() {
    [ -f "$LOG" ] || return 0
    SIZE="$(wc -c < "$LOG" 2>/dev/null || echo 0)"
    case "$SIZE" in ''|*[!0-9]*) return 0 ;; esac
    if [ "$SIZE" -gt 524288 ]; then
        tail -n 200 "$LOG" > "$LOG.tmp" 2>/dev/null && mv -f "$LOG.tmp" "$LOG"
    fi
}

stop_all() {
    [ -d "$DEST" ] || mkdir -p "$DEST"
    touch "$STOPF"
    for F in "$CHILDF" "$PIDF"; do
        P="$(pid_of "$F" || true)"
        is_alive "$P" && kill "$P" 2>/dev/null || true
    done

    N=0
    while [ "$N" -lt 5 ]; do
        ANY=0
        for F in "$CHILDF" "$PIDF"; do
            P="$(pid_of "$F" || true)"
            is_alive "$P" && ANY=1 || true
        done
        [ "$ANY" = "0" ] && break
        sleep 1
        N=$((N + 1))
    done

    for F in "$CHILDF" "$PIDF"; do
        P="$(pid_of "$F" || true)"
        is_alive "$P" && kill -9 "$P" 2>/dev/null || true
    done
    rm -f "$CHILDF" "$PIDF" "$STOPF"
}

case "$ACTION" in
    start)
        [ -d "$DEST" ] || mkdir -p "$DEST"
        OLD_PID="$(pid_of "$PIDF" || true)"
        if is_alive "$OLD_PID"; then
            exit 0
        fi
        rm -f "$STOPF" "$PIDF" "$CHILDF"
        rotate_log

        (
            CHILD=""
            cleanup() {
                [ -n "$CHILD" ] && kill "$CHILD" 2>/dev/null || true
                rm -f "$CHILDF"
                exit 0
            }
            trap cleanup HUP INT TERM

            while [ ! -f "$STOPF" ]; do
                rotate_log
                set --
                USE_OVERRIDE=0
                if [ -s "$BIND_FILE" ] \
                    && [ -f /etc/nginx/router-monitor-locations.conf ] \
                    && grep -q 'router-monitor-locations.conf' /etc/nginx/80-real-locations.conf 2>/dev/null; then
                    USE_OVERRIDE=1
                fi
                if [ "$USE_OVERRIDE" = "1" ]; then
                    BIND="$(head -n 1 "$BIND_FILE" 2>/dev/null | tr -d '\r\n')"
                    case "$BIND" in
                        ""|*[!0-9A-Fa-f:.]*)
                            echo "[$(date 2>/dev/null)] 忽略无效的 bind.override" >>"$LOG"
                            ;;
                        *)
                            set -- --bind "$BIND"
                            ;;
                    esac
                elif [ -s "$BIND_FILE" ]; then
                    echo "[$(date 2>/dev/null)] nginx 挂载不存在，忽略已失效的 bind.override" >>"$LOG"
                fi

                "$BIN" --config "$CFG" "$@" >>"$LOG" 2>&1 &
                CHILD=$!
                echo "$CHILD" > "$CHILDF"
                wait "$CHILD"
                RC=$?
                CHILD=""
                rm -f "$CHILDF"
                [ -f "$STOPF" ] && break
                echo "[$(date 2>/dev/null)] router-monitor 退出 rc=$RC，5 秒后重启" >>"$LOG"
                sleep 5
            done
            rm -f "$CHILDF"
        ) >>"$LOG" 2>&1 &

        echo $! > "$PIDF"
        sleep 1
        NEW_PID="$(pid_of "$PIDF" || true)"
        if ! is_alive "$NEW_PID"; then
            echo "[router-monitor] 启动失败，请查看 $LOG" >&2
            exit 1
        fi
        ;;
    stop)
        stop_all
        ;;
    restart)
        stop_all
        sleep 1
        exec "$0" start
        ;;
    status)
        P="$(pid_of "$PIDF" || true)"
        C="$(pid_of "$CHILDF" || true)"
        if is_alive "$P"; then
            echo "router-monitor 运行中（守护 PID $P，进程 PID ${C:-?}）"
            exit 0
        fi
        echo "router-monitor 未运行"
        exit 1
        ;;
    update)
        shift
        if [ ! -f "$DEST/update.sh" ]; then
            echo "找不到更新器 $DEST/update.sh，请先重新安装 v1.3.0 或更高版本" >&2
            exit 1
        fi
        exec sh "$DEST/update.sh" "$@"
        ;;
    *)
        echo "用法：sh $0 {start|stop|restart|status|update [--check|--force|--rollback|--list-backups]}" >&2
        exit 2
        ;;
esac
