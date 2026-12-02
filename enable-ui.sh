#!/bin/sh
# 把面板挂到现有 nginx 的 80 端口 /router-monitor/ 路径下。
# 面板仍监听 127.0.0.1，由 nginx 反向代理，不单独暴露 8091。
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
BK="/tmp/router-monitor-ui.$$"

say() { echo "[router-monitor] $*"; }
die() { echo "[router-monitor][错误] $*" >&2; exit 1; }

[ -x "$BIN" ] || die "请先运行 install.sh 安装免 Python 版本"
[ -f "$START" ] || die "缺少启动器 $START"
command -v nginx >/dev/null 2>&1 || die "未找到 nginx 命令"
[ -f "$REAL" ] || die "没找到 $REAL，当前固件的 nginx 结构可能不同"

PORT="$("$BIN" --config "$DEST/config.json" --print-port 2>/dev/null || true)"
case "$PORT" in
    ''|*[!0-9]*) die "无法读取面板端口" ;;
esac

mkdir -p "$BK"
REAL_EXISTED=0
INC_EXISTED=0
BIND_EXISTED=0
[ -f "$REAL" ] && REAL_EXISTED=1 && cp -f "$REAL" "$BK/real"
[ -f "$INC" ] && INC_EXISTED=1 && cp -f "$INC" "$BK/inc"
[ -f "$BIND_FILE" ] && BIND_EXISTED=1 && cp -f "$BIND_FILE" "$BK/bind"

restore_files() {
    if [ "$REAL_EXISTED" = "1" ]; then
        cp -f "$BK/real" "$REAL"
    fi
    if [ "$INC_EXISTED" = "1" ]; then
        cp -f "$BK/inc" "$INC"
    else
        rm -f "$INC"
    fi
    if [ "$BIND_EXISTED" = "1" ]; then
        cp -f "$BK/bind" "$BIND_FILE"
    else
        rm -f "$BIND_FILE"
    fi
    nginx -t >/tmp/rm-nginx-restore.log 2>&1 \
        && { nginx -s reload >/dev/null 2>&1 || /etc/init.d/nginx reload >/dev/null 2>&1 || true; } \
        || true
}

cleanup() {
    rm -rf "$BK"
}
fail() {
    MSG="$1"
    restore_files
    sh "$START" restart >/dev/null 2>&1 || true
    cleanup
    die "$MSG"
}

cat > "$INC" <<EOF
location /router-monitor/ {
    proxy_pass http://127.0.0.1:$PORT/;
    proxy_http_version 1.1;
    proxy_set_header Host \$host;
    proxy_set_header X-Real-IP \$remote_addr;
    proxy_read_timeout 30s;
}
EOF

if ! grep -q 'router-monitor-locations.conf' "$REAL" 2>/dev/null; then
    printf "\ninclude 'router-monitor-locations.conf';\n" >> "$REAL"
fi

if ! nginx -t >/tmp/rm-nginx-t.log 2>&1; then
    cat /tmp/rm-nginx-t.log >&2 || true
    fail "nginx 配置检查失败，已回滚，线上 nginx 未改动"
fi

printf '127.0.0.1\n' > "$BIND_FILE"
chmod 600 "$BIND_FILE" 2>/dev/null || true
sh "$START" restart >/dev/null 2>&1 || true
sleep 1

http_get() {
    if command -v wget >/dev/null 2>&1; then
        wget -qO- "$1" 2>/dev/null
    elif command -v curl >/dev/null 2>&1; then
        curl -fsS "$1" 2>/dev/null
    fi
}

if ! http_get "http://127.0.0.1:$PORT/api/health" | grep -q '"ok"'; then
    fail "面板未能在 127.0.0.1:$PORT 启动，已恢复独立端口"
fi

if ! nginx -s reload >/dev/null 2>&1; then
    /etc/init.d/nginx reload >/dev/null 2>&1 || fail "nginx 重载失败，已恢复原配置"
fi

OK=0
i=0
while [ "$i" -lt 5 ]; do
    if http_get "http://127.0.0.1/router-monitor/api/health" | grep -q '"ok"'; then
        OK=1
        break
    fi
    i=$((i + 1))
    sleep 1
done
if [ "$OK" != "1" ]; then
    fail "nginx 反代自检失败，已恢复原配置"
fi

cleanup
say "已挂载：http://<路由器IP>/router-monitor/"
say "面板只监听 127.0.0.1:$PORT，外部端口不再直接开放"
