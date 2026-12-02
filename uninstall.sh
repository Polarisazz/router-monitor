#!/bin/sh
# router-monitor 卸载脚本
#   sh uninstall.sh           停止并移除自启，保留程序与配置
#   sh uninstall.sh --purge   连 /data/router-monitor 一起删除
set -eu

PATH="/usr/sbin:/usr/bin:/sbin:/bin:$PATH"
export PATH

DEST="/data/router-monitor"
START="/data/router-monitor-start.sh"
NGX="/etc/nginx"
INC="$NGX/router-monitor-locations.conf"
REAL="$NGX/80-real-locations.conf"
SRC="$(cd "$(dirname "$0")" && pwd)"

say() { echo "[router-monitor] $*"; }

if [ -f "$INC" ] || [ -f "$DEST/bind.override" ]; then
    if [ -x "$SRC/disable-ui.sh" ]; then
        sh "$SRC/disable-ui.sh" >/dev/null 2>&1 || true
    elif [ -f "$REAL" ]; then
        TMP="$REAL.rmtmp.$$"
        if grep -q 'router-monitor-locations.conf' "$REAL" 2>/dev/null; then
            grep -v 'router-monitor-locations.conf' "$REAL" > "$TMP" && cp -f "$TMP" "$REAL"
            rm -f "$TMP"
        fi
        rm -f "$INC"
        if command -v nginx >/dev/null 2>&1 && nginx -t >/dev/null 2>&1; then
            nginx -s reload >/dev/null 2>&1 || true
        fi
    fi
fi

if [ -f "$START" ] && grep -q 'router-monitor-go-start' "$START" 2>/dev/null; then
    sh "$START" stop >/dev/null 2>&1 || true
fi
if command -v pkill >/dev/null 2>&1; then
    pkill -f 'router-monitor\.py' 2>/dev/null || true
fi
rm -f "$DEST/monitor.pid" "$DEST/child.pid" "$DEST/stop.flag"

if command -v uci >/dev/null 2>&1; then
    uci -q delete firewall.router_monitor 2>/dev/null || true
    uci commit firewall
    say "已移除防火墙 include：firewall.router_monitor"
fi
rm -f "$START"

say "已停止服务并移除开机自启。"
if [ "${1:-}" = "--purge" ]; then
    case "$DEST" in
        /data/router-monitor) rm -rf "$DEST" ;;
        *) echo "[router-monitor][错误] 拒绝删除异常路径 $DEST" >&2; exit 1 ;;
    esac
    say "已删除 $DEST"
else
    say "程序与配置保留在 $DEST（加 --purge 可一并删除）"
fi
