#!/bin/sh
# 把 miwifi-wol 1.2.0 的 config + devices.conf 迁移到 router-monitor 的 wol.json。
#
# 用法：
#   sh migrate-miwifi-wol.sh                 # 自动查找旧插件目录
#   sh migrate-miwifi-wol.sh /mnt/usb-xxxx/WOL
#
# 只依赖 sh / sed / grep / cp / mv / date，不需要 Python、jq。

set -u

DEST_DIR="${ROUTER_MONITOR_DIR:-/data/router-monitor}"
OUT="$DEST_DIR/wol.json"
START="${ROUTER_MONITOR_START:-/data/router-monitor-start.sh}"
SRC="${1:-}"

say() { printf '[migrate-wol] %s\n' "$*"; }
warn() { printf '[migrate-wol][警告] %s\n' "$*" >&2; }
die() { printf '[migrate-wol][错误] %s\n' "$*" >&2; exit 1; }

find_src() {
    [ -n "$SRC" ] && { printf '%s' "$SRC"; return 0; }
    for DIR in /mnt/usb-*/WOL /mnt/*/WOL /mnt/*/miwifi-wol \
        /etc/miwifi-wol /data/miwifi-wol /etc/config/miwifi-wol; do
        [ -f "$DIR/config" ] || continue
        [ -f "$DIR/devices.conf" ] || continue
        printf '%s' "$DIR"
        return 0
    done
    return 1
}

conf_get() {
    KEY="$1"
    sed -n "s/^[[:space:]]*${KEY}[[:space:]]*=[[:space:]]*//p" "$SRC/config" 2>/dev/null \
        | tail -n 1 | tr -d '\r' \
        | sed 's/^"//; s/"$//; s/^[[:space:]]*//; s/[[:space:]]*$//'
}

json_escape() {
    printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'
}

SRC="$(find_src || true)"
[ -n "$SRC" ] || die "找不到旧插件目录。请执行：sh $0 /mnt/usb-xxxx/WOL"
[ -f "$SRC/config" ] || die "缺少 $SRC/config"
[ -f "$SRC/devices.conf" ] || die "缺少 $SRC/devices.conf"

say "旧插件目录：$SRC"

IFACE="$(conf_get WOL_IFACE)"; [ -n "$IFACE" ] || IFACE="br-lan"
DEF_PORT="$(conf_get WOL_PORT)"; case "$DEF_PORT" in ''|*[!0-9]*) DEF_PORT=9 ;; esac
UID_VALUE="$(conf_get BEMFA_UID | tr 'A-F' 'a-f')"
SERVER="$(conf_get BEMFA_SERVER)"; [ -n "$SERVER" ] || SERVER="bemfa.com"
BPORT="$(conf_get BEMFA_PORT)"; case "$BPORT" in ''|*[!0-9]*) BPORT=8344 ;; esac

BEMFA="false"
case "$(conf_get BEMFA_ENABLED)" in
    1|true|TRUE|yes|YES|on|ON) BEMFA="true" ;;
esac
if [ "$BEMFA" = "true" ]; then
    case "$UID_VALUE" in
        ''|*[!0-9a-f]*) warn "BEMFA_ENABLED=1 但私钥为空或不是十六进制，已改为不启用巴法云" ;;
        *) [ "${#UID_VALUE}" -eq 32 ] || warn "巴法云私钥不是 32 位，已改为不启用巴法云" ;;
    esac
    case "$UID_VALUE" in
        ''|*[!0-9a-f]*) BEMFA="false" ;;
        *) [ "${#UID_VALUE}" -eq 32 ] || BEMFA="false" ;;
    esac
fi

mkdir -p "$DEST_DIR" || die "无法创建 $DEST_DIR"
TMP="$DEST_DIR/.wol.json.migrate.$$"
trap 'rm -f "$TMP"' EXIT HUP INT TERM

{
    printf '{\n  "version": 1,\n  "settings": {\n'
    printf '    "interface": "%s",\n' "$(json_escape "$IFACE")"
    printf '    "port": %s,\n' "$DEF_PORT"
    printf '    "bemfa_enabled": %s,\n' "$BEMFA"
    printf '    "bemfa_uid": "%s",\n' "$(json_escape "$UID_VALUE")"
    printf '    "bemfa_server": "%s",\n' "$(json_escape "$SERVER")"
    printf '    "bemfa_port": %s\n' "$BPORT"
    printf '  },\n  "devices": ['

    COUNT=0
    while read -r NAME MAC TOPIC BCAST PORT REST || [ -n "${NAME:-}" ]; do
        NAME="$(printf '%s' "$NAME" | tr -d '\r')"
        case "$NAME" in ''|'#'*) continue ;; esac
        MAC="$(printf '%s' "$MAC" | tr -d '\r')"
        printf '%s' "$MAC" | grep -Eq '^[0-9A-Fa-f]{2}([:-][0-9A-Fa-f]{2}){5}$' || {
            warn "跳过 MAC 格式不正确的行：$NAME $MAC"
            continue
        }
        [ "$TOPIC" = "-" ] && TOPIC=""
        [ "$BCAST" = "-" ] && BCAST=""
        case "$PORT" in ''|*[!0-9]*) PORT="$DEF_PORT" ;; esac

        COUNT=$((COUNT + 1))
        [ "$COUNT" -gt 1 ] && printf ','
        printf '\n    {\n'
        printf '      "id": "mig-%s",\n' "$COUNT"
        printf '      "name": "%s",\n' "$(json_escape "$NAME")"
        printf '      "mac": "%s",\n' "$(json_escape "$MAC")"
        printf '      "broadcast": "%s",\n' "$(json_escape "$BCAST")"
        printf '      "port": %s,\n' "$PORT"
        printf '      "topic": "%s",\n' "$(json_escape "$TOPIC")"
        printf '      "enabled": true\n'
        printf '    }'
    done < "$SRC/devices.conf"

    printf '\n  ]\n}\n'
} > "$TMP" || die "生成 $TMP 失败"

[ -s "$TMP" ] || die "生成的 wol.json 为空"
chmod 600 "$TMP" 2>/dev/null || true

if [ -f "$OUT" ]; then
    BAK="$OUT.bak.$(date +%Y%m%d-%H%M%S)"
    cp -p "$OUT" "$BAK" || die "备份现有 $OUT 失败"
    say "已备份现有配置：$BAK"
fi
mv -f "$TMP" "$OUT" || die "写入 $OUT 失败"
trap - EXIT HUP INT TERM

say "已写入：$OUT（设备 $COUNT 台，巴法云 $([ "$BEMFA" = "true" ] && echo 启用 || echo 未启用)）"

if [ -x "$START" ] || [ -f "$START" ]; then
    say "重启监控服务..."
    if sh "$START" restart; then
        say "完成。刷新网页的 WOL 页即可看到迁移后的设备和设置。"
    else
        warn "服务重启失败，请执行：sh $START restart"
    fi
else
    warn "未找到 $START，请手动重启 router-monitor"
fi
