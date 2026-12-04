#!/bin/sh
# router-monitor 免 Python 静态版安装脚本（在路由器上运行）
#
#   sh install.sh
#   RM_PORT=8091 sh install.sh
#
# 安装到 /data/router-monitor，并通过防火墙 include 实现开机自启。
set -eu

PATH="/usr/sbin:/usr/bin:/sbin:/bin:/opt/bin:/opt/usr/bin:$PATH"
export PATH

SRC="${1:-$(cd "$(dirname "$0")" && pwd)}"
DEST="/data/router-monitor"
START="/data/router-monitor-start.sh"
BIN="$DEST/router-monitor"
RM_PORT="${RM_PORT:-8091}"

say() { echo "[router-monitor] $*"; }
die() { echo "[router-monitor][错误] $*" >&2; exit 1; }

[ "$(id -u 2>/dev/null || echo 1)" = "0" ] || die "请使用 root 运行安装脚本"
[ -d /data ] || die "/data 不存在，这个固件的持久化目录结构可能不同"

case "$RM_PORT" in
    ''|*[!0-9]*) die "RM_PORT 必须是 1..65535 的数字（当前：$RM_PORT）" ;;
esac
[ "$RM_PORT" -ge 1 ] && [ "$RM_PORT" -le 65535 ] \
    || die "RM_PORT 必须是 1..65535 的数字（当前：$RM_PORT）"

ARCH="$(uname -m 2>/dev/null || echo unknown)"
case "$ARCH" in
    aarch64|arm64) : ;;
    *) die "当前系统架构为 $ARCH，本安装包只包含 Linux ARM64 (aarch64) 二进制" ;;
esac

[ -f "$SRC/router-monitor" ] || die "找不到 $SRC/router-monitor"
[ -f "$SRC/web/index.html" ] || die "找不到 $SRC/web/index.html"
[ -f "$SRC/router-monitor-start.sh" ] || die "找不到 $SRC/router-monitor-start.sh"
[ -f "$SRC/update.sh" ] || die "找不到 $SRC/update.sh"
[ -f "$SRC/VERSION" ] || die "找不到 $SRC/VERSION"

PKG_VERSION="$(head -n 1 "$SRC/VERSION" 2>/dev/null | tr -d '\r\n ')"
[ -n "$PKG_VERSION" ] || die "$SRC/VERSION 内容为空"
say "安装包 v$PKG_VERSION"
say "架构：$ARCH（Go 静态二进制，无需 Python / Python3 / opkg）"

# 停止旧版（包括之前 Python 版可能留下的守护进程）
if [ -f "$START" ] && grep -q 'router-monitor-go-start' "$START" 2>/dev/null; then
    sh "$START" stop >/dev/null 2>&1 || true
fi
if [ -f "$START" ] && ! grep -q 'router-monitor-go-start' "$START" 2>/dev/null; then
    if command -v pkill >/dev/null 2>&1; then
        pkill -f "$START" 2>/dev/null || true
    fi
fi
if [ -f "$DEST/monitor.pid" ]; then
    OLD_PID="$(cat "$DEST/monitor.pid" 2>/dev/null || true)"
    [ -n "$OLD_PID" ] && kill "$OLD_PID" 2>/dev/null || true
fi
if command -v pkill >/dev/null 2>&1; then
    pkill -f 'router-monitor\.py' 2>/dev/null || true
fi
rm -f "$DEST/monitor.pid" "$DEST/child.pid" "$DEST/stop.flag"

# 安装程序文件
mkdir -p "$DEST/web"
cp -f "$SRC/router-monitor" "$DEST/router-monitor.new"
chmod 755 "$DEST/router-monitor.new"
mv -f "$DEST/router-monitor.new" "$BIN"
cp -f "$SRC/web/index.html" "$DEST/web/index.html"
chmod 644 "$DEST/web/index.html"
cp -f "$SRC/config.example.json" "$DEST/config.example.json"
cp -f "$SRC/LICENSE" "$DEST/LICENSE" 2>/dev/null || true
cp -f "$SRC/enable-ui.sh" "$DEST/enable-ui.sh"
cp -f "$SRC/disable-ui.sh" "$DEST/disable-ui.sh"
cp -f "$SRC/uninstall.sh" "$DEST/uninstall.sh"
cp -f "$SRC/update.sh" "$DEST/update.sh"
printf '%s\n' "$PKG_VERSION" > "$DEST/VERSION"
chmod 755 "$DEST/enable-ui.sh" "$DEST/disable-ui.sh" "$DEST/uninstall.sh" "$DEST/update.sh"
rm -f "$DEST/router-monitor.py" "$DEST/py.path"

if [ -f "$DEST/config.json" ]; then
    say "保留已有配置：$DEST/config.json"
else
    cat > "$DEST/config.json" <<EOF
{
  "bind": "0.0.0.0",
  "port": $RM_PORT,
  "token": "",
  "interval": 1.0,
  "probe_target": "223.5.5.5:443",
  "probe_dns_name": "www.baidu.com",
  "probe_interval_seconds": 20,
  "alert_temp_c": 85,
  "alert_disk_percent": 90,
  "alert_conntrack_percent": 90,
  "telegram_token": "",
  "telegram_chat_id": "",
  "ntfy_url": "",
  "webhook_url": ""
}
EOF
    say "已生成配置：$DEST/config.json（端口 $RM_PORT）"
fi
chmod 600 "$DEST/config.json" 2>/dev/null || true

if [ -f "$DEST/update.conf" ]; then
    say "保留已有更新源配置：$DEST/update.conf"
elif [ -n "${RM_UPDATE_BASE:-}" ]; then
    printf 'UPDATE_BASE="%s"\n' "$RM_UPDATE_BASE" > "$DEST/update.conf"
    chmod 600 "$DEST/update.conf" 2>/dev/null || true
    say "已写入更新源：$RM_UPDATE_BASE"
elif [ -f "$SRC/update.conf" ]; then
    cp -f "$SRC/update.conf" "$DEST/update.conf"
    chmod 600 "$DEST/update.conf" 2>/dev/null || true
    say "已安装 GitHub 更新源配置：$DEST/update.conf"
fi
if [ -f "$SRC/update.conf.example" ]; then
    cp -f "$SRC/update.conf.example" "$DEST/update.conf.example"
fi

cp -f "$SRC/router-monitor-start.sh" "$START"
chmod 755 "$START"

say "校验二进制与配置文件..."
"$BIN" --version >/dev/null 2>&1 || die "该 ARM64 二进制无法在本机运行（CPU 或内核不兼容）"
"$BIN" --config "$DEST/config.json" --check || die "配置或网页文件校验失败，请检查 $DEST/config.json"

# 防火墙 include 自启（/data 持久化，/etc 重启还原也不受影响）
if command -v uci >/dev/null 2>&1; then
    uci -q delete firewall.router_monitor 2>/dev/null || true
    uci set firewall.router_monitor=include
    uci set firewall.router_monitor.type='script'
    uci set firewall.router_monitor.path="$START"
    uci set firewall.router_monitor.enabled='1'
    uci set firewall.router_monitor.reload='1'
    uci commit firewall
    say "已配置开机自启：firewall.router_monitor"
else
    say "警告：未找到 uci，无法配置开机自启；可手动执行 $START"
fi

say "启动服务..."
sh "$START" start
sleep 1

PORT="$("$BIN" --config "$DEST/config.json" --print-port 2>/dev/null || echo "$RM_PORT")"
case "$PORT" in ''|*[!0-9]*) PORT="$RM_PORT" ;; esac

http_get() {
    if command -v wget >/dev/null 2>&1; then
        wget -qO- "$1" 2>/dev/null
    elif command -v curl >/dev/null 2>&1; then
        curl -fsS "$1" 2>/dev/null
    fi
}

OK=0
i=0
while [ "$i" -lt 8 ]; do
    if http_get "http://127.0.0.1:$PORT/api/health" | grep -q '"ok"'; then
        OK=1
        break
    fi
    i=$((i + 1))
    sleep 1
done

if [ "$OK" = "1" ]; then
    say "安装完成，本机自检通过。"
    say "浏览器打开：http://<路由器IP>:$PORT/"
else
    say "安装未通过自检，诊断信息如下："
    sh "$START" status 2>/dev/null || true
    tail -n 60 "$DEST/monitor.log" 2>/dev/null || true
    say "日志：$DEST/monitor.log"
    exit 1
fi

say "运行状态：sh $START status"
say "重启：sh $START restart    停止：sh $START stop"
say "检查更新：sh $START update --check"
say "手动更新：sh $START update"
say "挂到现有 80 端口：sh $DEST/enable-ui.sh"
say "卸载：sh $DEST/uninstall.sh"
