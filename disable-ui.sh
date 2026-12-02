#!/bin/sh
# 取消 nginx /router-monitor/ 挂载，恢复独立端口。
set -eu

PATH="/usr/sbin:/usr/bin:/sbin:/bin:$PATH"
export PATH

DEST="/data/router-monitor"
BIN="$DEST/router-monitor"
START="/data/router-monitor-start.sh"
BIND_FILE="$DEST/bind.override"
NGX="/etc/nginx"
INC="$NGX/router-monitor-locations.conf"
REAL="$NGX/80-real-locations.conf"
TMP="$REAL.rmtmp.$$"

say() { echo "[router-monitor] $*"; }

if [ -f "$REAL" ] && grep -q 'router-monitor-locations.conf' "$REAL" 2>/dev/null; then
    grep -v 'router-monitor-locations.conf' "$REAL" > "$TMP" && cp -f "$TMP" "$REAL"
    rm -f "$TMP"
    say "已从 $REAL 移除 include"
fi
rm -f "$INC"

if command -v nginx >/dev/null 2>&1; then
    if nginx -t >/tmp/rm-nginx-t.log 2>&1; then
        nginx -s reload >/dev/null 2>&1 || /etc/init.d/nginx reload >/dev/null 2>&1 || true
        say "nginx 已重载"
    else
        say "警告：nginx 配置检查未通过，请查看 /tmp/rm-nginx-t.log"
    fi
fi

rm -f "$BIND_FILE"
if [ -x "$BIN" ] && [ -f "$START" ]; then
    sh "$START" restart >/dev/null 2>&1 || true
    PORT="$("$BIN" --config "$DEST/config.json" --print-port 2>/dev/null || echo 8091)"
    say "已恢复独立端口：http://<路由器IP>:$PORT/"
else
    say "程序未安装或启动器缺失，仅清理了 nginx 挂载"
fi
