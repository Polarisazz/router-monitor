#!/bin/sh
# router-monitor 手动更新器
#
#   sh /data/router-monitor/update.sh
#   sh /data/router-monitor/update.sh --check
#   sh /data/router-monitor/update.sh --force
#   sh /data/router-monitor/update.sh --base http://192.168.31.2:8000
#
# 更新源目录必须包含：
#   VERSION
#   SHA256SUMS
#   router-monitor
#   update.sh
#   router-monitor-start.sh
#   web/index.html
#
# 新文件全部先下载并校验到 /tmp，确认可用后才停服替换；
# 启动或健康检查失败会自动恢复到上一版本。
set -u

PATH="/usr/sbin:/usr/bin:/sbin:/bin:/opt/bin:/opt/usr/bin:$PATH"
export PATH

DEST="${ROUTER_MONITOR_DIR:-/data/router-monitor}"
START="${ROUTER_MONITOR_START:-/data/router-monitor-start.sh}"
BIN="$DEST/router-monitor"
CONF="$DEST/update.conf"
DEFAULT_UPDATE_BASE="https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest"
LOCAL_VER=""
REMOTE_VER=""
BASE=""
CLI_BASE=""
CANDIDATE_BASES=""
ACTION="update"
FORCE=0
WORK=""
SERVICE_STOPPED=0
INSTALL_STARTED=0

say() { echo "[router-monitor] $*"; }
warn() { echo "[router-monitor] 警告：$*" >&2; }
die() { echo "[router-monitor][错误] $*" >&2; exit 1; }

append_candidate_base() {
    [ -n "$1" ] || return 0
    case " $CANDIDATE_BASES " in
        *" $1 "*) return 0 ;;
    esac
    CANDIDATE_BASES="${CANDIDATE_BASES:+$CANDIDATE_BASES }$1"
}

migrate_update_conf() {
    [ -f "$CONF" ] || return 0
    grep -Eq '^UPDATE_BASE="https://(gcore|cdn)\.jsdelivr\.net/gh/Polarisazz/router-monitor@(main|latest)"' "$CONF" 2>/dev/null || return 0
    TMP="$CONF.migrate.$$"
    if sed -e 's#https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@main#https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest#' \
        -e 's#https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@latest#https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest#' \
        -e 's#https://cdn.jsdelivr.net/gh/Polarisazz/router-monitor@main#https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest#' \
        -e 's#https://cdn.jsdelivr.net/gh/Polarisazz/router-monitor@latest#https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest#' \
        "$CONF" >"$TMP" 2>/dev/null \
        && chmod 600 "$TMP" 2>/dev/null \
        && mv -f "$TMP" "$CONF" 2>/dev/null; then
        say "更新源已切换到 fastly.jsdelivr.net 的 @latest。"
    else
        rm -f "$TMP" 2>/dev/null || true
        warn "无法自动迁移 $CONF，请把 UPDATE_BASE 改为 $DEFAULT_UPDATE_BASE"
    fi
}

usage() {
    cat <<EOF
用法：sh $0 [选项]

  --check          只检查更新，不安装
  --force          即使版本号相同也重新安装
  --base URL       临时指定更新源（覆盖 update.conf / RM_UPDATE_BASE）
  -h, --help       显示帮助

更新源也可写入 $CONF：
  UPDATE_BASE="$DEFAULT_UPDATE_BASE"
EOF
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --check) ACTION="check" ;;
        --force) FORCE=1 ;;
        --base)
            shift
            [ "$#" -gt 0 ] || die "--base 后缺少 URL"
            CLI_BASE="$1"
            ;;
        --base=*) CLI_BASE="${1#--base=}" ;;
        -h|--help) usage; exit 0 ;;
        *) die "未知参数：$1（使用 --help 查看用法）" ;;
    esac
    shift
done

if [ "$DEST" = "/data/router-monitor" ] \
    && [ "$(id -u 2>/dev/null || echo 1)" != "0" ]; then
    die "请使用 root 运行更新器"
fi
[ -d "$DEST" ] || die "找不到安装目录 $DEST"
[ -x "$BIN" ] || die "找不到可执行文件 $BIN"
[ -f "$DEST/config.json" ] || die "找不到配置 $DEST/config.json"

migrate_update_conf

LOCAL_VER="$("$BIN" --version 2>/dev/null | head -n 1 | tr -d '\r\n')"
[ -n "$LOCAL_VER" ] || die "无法读取本机版本号：$BIN --version"

CONFIG_BASE=""
if [ -f "$CONF" ]; then
    # update.conf 由 root 管理，仅保存 UPDATE_BASE 等简单 shell 变量。
    . "$CONF"
    CONFIG_BASE="${UPDATE_BASE:-}"
fi

BASE="${CLI_BASE:-${RM_UPDATE_BASE:-${CONFIG_BASE:-$DEFAULT_UPDATE_BASE}}}"
BASE="${BASE%/}"
case "$BASE" in
    http://*|https://*) : ;;
    *) die "更新源地址必须以 http:// 或 https:// 开头（当前：$BASE）" ;;
esac
case "$BASE" in
    *REPLACE_ME*|*OWNER/REPO*)
        die "尚未配置 GitHub 仓库地址，请编辑 $CONF 或使用 --base URL"
        ;;
esac
case "$BASE" in
    http://*) warn "当前使用未加密的 HTTP 更新源：$BASE" ;;
esac
CANDIDATE_BASES="$BASE"

WORK="/tmp/router-monitor-update.$$"
[ ! -e "$WORK" ] || die "临时目录已存在：$WORK"
mkdir -p "$WORK/web" || die "无法创建临时目录 $WORK"

cleanup() {
    [ -n "$WORK" ] && [ -d "$WORK" ] && rm -rf "$WORK"
}
trap cleanup 0 1 2 15

fetch_file() {
    REL="$1"
    OUT="$2"
    case "$BASE" in
        *\?*) URL="$BASE/$REL&rm=$(date +%s 2>/dev/null || echo 0)" ;;
        *) URL="$BASE/$REL?rm=$(date +%s 2>/dev/null || echo 0)" ;;
    esac

    rm -f "$OUT"
    DOWNLOAD_OK=0
    if command -v curl >/dev/null 2>&1; then
        if curl -fsSL --http1.1 --retry 2 --retry-delay 1 \
            --connect-timeout 10 --max-time 120 \
            -A "router-monitor-updater/$LOCAL_VER" -o "$OUT" "$URL"; then
            DOWNLOAD_OK=1
        fi
    fi
    if [ "$DOWNLOAD_OK" != "1" ] && command -v wget >/dev/null 2>&1; then
        rm -f "$OUT"
        if wget -q -T 20 -O "$OUT" "$URL"; then
            DOWNLOAD_OK=1
        fi
    fi
    if [ "$DOWNLOAD_OK" != "1" ]; then
        rm -f "$OUT"
        command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 \
            || die "路由器缺少 curl 或 wget，无法下载更新"
        return 1
    fi

    if [ ! -s "$OUT" ]; then
        rm -f "$OUT"
        return 1
    fi
    return 0
}

http_get() {
    if command -v wget >/dev/null 2>&1; then
        wget -q -O - "$1" 2>/dev/null
    elif command -v curl >/dev/null 2>&1; then
        curl -fsS --connect-timeout 5 --max-time 10 "$1" 2>/dev/null
    fi
}

HASH_MODE=""
if command -v sha256sum >/dev/null 2>&1; then
    HASH_MODE="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
    HASH_MODE="shasum"
elif command -v openssl >/dev/null 2>&1; then
    HASH_MODE="openssl"
else
    die "缺少 SHA-256 校验工具（sha256sum/shasum/openssl），已中止更新"
fi

hash_file() {
    FILE="$1"
    case "$HASH_MODE" in
        sha256sum) sha256sum "$FILE" 2>/dev/null | awk '{print $1}' ;;
        shasum) shasum -a 256 "$FILE" 2>/dev/null | awk '{print $1}' ;;
        openssl) openssl dgst -sha256 "$FILE" 2>/dev/null | sed 's/^.*= //' ;;
    esac | tr 'A-F' 'a-f'
}

expected_hash() {
    TARGET="$1"
    awk -v target="$TARGET" '
        {
            f=$2
            sub(/^\*/, "", f)
            if (f == target) {
                print $1
                exit
            }
        }
    ' "$WORK/SHA256SUMS"
}

download_plain() {
    REL="$1"
    OUT="$2"
    for CANDIDATE in $CANDIDATE_BASES; do
        BASE="$CANDIDATE"
        if fetch_file "$REL" "$OUT"; then
            return 0
        fi
        warn "下载失败，尝试下一个节点：$BASE/$REL"
    done
    return 1
}

download_verified() {
    REL="$1"
    OUT="$2"
    EXPECT="$(expected_hash "$REL")"
    [ -n "$EXPECT" ] || die "SHA256SUMS 中没有 $REL"
    for CANDIDATE in $CANDIDATE_BASES; do
        BASE="$CANDIDATE"
        if ! fetch_file "$REL" "$OUT"; then
            warn "下载失败，尝试下一个节点：$BASE/$REL"
            continue
        fi
        ACTUAL="$(hash_file "$OUT")"
        if [ -n "$ACTUAL" ] && [ "$ACTUAL" = "$EXPECT" ]; then
            say "校验通过：$REL（$BASE）"
            return 0
        fi
        warn "SHA-256 校验失败，尝试下一个节点：$BASE/$REL
     期望：$EXPECT
     实际：${ACTUAL:-无法计算}"
    done
    return 1
}

version_is_newer() {
    awk -v a="$1" -v b="$2" '
        BEGIN {
            sub(/^v/, "", a); sub(/^v/, "", b)
            na=split(a, A, "."); nb=split(b, B, ".")
            n=(na>nb?na:nb)
            for (i=1; i<=n; i++) {
                ai=A[i]+0; bi=B[i]+0
                if (ai > bi) exit 0
                if (ai < bi) exit 1
            }
            exit 1
        }
    '
}

probe_update_mirrors() {
    case "$BASE" in
        https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest|https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@latest|https://cdn.jsdelivr.net/gh/Polarisazz/router-monitor@latest|https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@main|https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@main|https://cdn.jsdelivr.net/gh/Polarisazz/router-monitor@main) ;;
        https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@*|https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@*|https://cdn.jsdelivr.net/gh/Polarisazz/router-monitor@*)
            FIXED_VER="${BASE##*@}"
            case "$FIXED_VER" in
                latest|main) ;;
                *)
                    CANDIDATE_BASES=""
                    append_candidate_base "https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@$FIXED_VER"
                    append_candidate_base "https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@$FIXED_VER"
                    append_candidate_base "https://cdn.jsdelivr.net/gh/Polarisazz/router-monitor@$FIXED_VER"
                    append_candidate_base "https://raw.githubusercontent.com/Polarisazz/router-monitor/$FIXED_VER"
                    BASE="https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@$FIXED_VER"
                    return 0
                    ;;
            esac
            ;;
        *) [ -n "${RM_UPDATE_MIRRORS:-}" ] || return 0 ;;
    esac

    MIRRORS="${RM_UPDATE_MIRRORS:-https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@latest https://cdn.jsdelivr.net/gh/Polarisazz/router-monitor@latest}"
    BEST_VER=""
    BEST_BASE=""
    STAMP="$(date +%s 2>/dev/null || echo 0)"
    for MIRROR in $MIRRORS; do
        MIRROR="${MIRROR%/}"
        MIRROR_VER="$(http_get "$MIRROR/VERSION?rm=$STAMP" | head -n 1 | tr -d ' \t\r\n')"
        [ -n "$MIRROR_VER" ] || continue
        case "$MIRROR_VER" in
            *[!0-9A-Za-z._-]*) continue ;;
        esac
        if [ -z "$BEST_VER" ] || version_is_newer "$MIRROR_VER" "$BEST_VER"; then
            BEST_VER="$MIRROR_VER"
            BEST_BASE="${MIRROR%@*}@$MIRROR_VER"
        fi
    done

    if [ -n "$BEST_BASE" ]; then
        CANDIDATE_BASES=""
        for MIRROR in $MIRRORS; do
            append_candidate_base "${MIRROR%@*}@$BEST_VER"
        done
        append_candidate_base "https://raw.githubusercontent.com/Polarisazz/router-monitor/$BEST_VER"
        BASE="$BEST_BASE"
        say "更新节点已选定：$BASE（远端版本 $BEST_VER）"
    else
        warn "无法从 jsDelivr 多节点读取版本，回退到 $BASE"
    fi
}

say "本机版本：$LOCAL_VER"
probe_update_mirrors
say "更新源：$BASE"
download_plain "VERSION" "$WORK/VERSION" \
    || die "下载失败：VERSION
     已尝试：$CANDIDATE_BASES
     请检查路由器 DNS、ShellCrash 分流或代理节点。"
REMOTE_VER="$(head -n 1 "$WORK/VERSION" | tr -d '\r\n ')"
[ -n "$REMOTE_VER" ] || die "远端 VERSION 文件为空"
say "远端版本：$REMOTE_VER"

if [ "$ACTION" = "check" ]; then
    if [ "$REMOTE_VER" = "$LOCAL_VER" ]; then
        say "已是最新版本，无需更新。"
    elif version_is_newer "$REMOTE_VER" "$LOCAL_VER"; then
        say "发现新版本：$LOCAL_VER -> $REMOTE_VER"
        say "执行更新：sh $DEST/update.sh"
    else
        say "远端版本低于本机（$LOCAL_VER -> $REMOTE_VER）。"
    fi
    exit 0
fi

if [ "$REMOTE_VER" = "$LOCAL_VER" ] && [ "$FORCE" != "1" ]; then
    say "已是最新版本（$LOCAL_VER），无需更新。"
    say "如需强制重装：sh $DEST/update.sh --force"
    exit 0
fi
if ! version_is_newer "$REMOTE_VER" "$LOCAL_VER" && [ "$FORCE" != "1" ]; then
    die "远端版本 $REMOTE_VER 不高于本机 $LOCAL_VER；如确认降级，请加 --force"
fi

say "下载并校验更新文件..."
download_plain "SHA256SUMS" "$WORK/SHA256SUMS" \
    || die "下载失败：SHA256SUMS
     已尝试：$CANDIDATE_BASES"
for REL in router-monitor update.sh router-monitor-start.sh web/index.html; do
    download_verified "$REL" "$WORK/$REL" \
        || die "下载或校验失败：$REL
     已尝试：$CANDIDATE_BASES"
done

chmod 755 "$WORK/router-monitor"
NEW_VER="$("$WORK/router-monitor" --version 2>/dev/null | head -n 1 | tr -d '\r\n')"
[ "$NEW_VER" = "$REMOTE_VER" ] \
    || die "下载的二进制版本不一致：VERSION=$REMOTE_VER，binary=$NEW_VER"

if ! "$WORK/router-monitor" --config "$DEST/config.json" \
        --web-dir "$WORK/web" --check >"$WORK/check.log" 2>&1; then
    cat "$WORK/check.log" >&2
    die "新版本自检失败，未改动正在运行的版本"
fi
sh -n "$WORK/update.sh" 2>/dev/null || die "下载的 update.sh 语法校验失败"
sh -n "$WORK/router-monitor-start.sh" 2>/dev/null \
    || die "下载的 router-monitor-start.sh 语法校验失败"
say "新版本自检通过。"

BACKUP="$WORK/backup"
mkdir -p "$BACKUP/web" || die "无法创建回滚目录"
cp -p "$BIN" "$BACKUP/router-monitor" || die "无法备份当前二进制"
cp -p "$DEST/web/index.html" "$BACKUP/web/index.html" || die "无法备份当前网页"
cp -p "$START" "$BACKUP/router-monitor-start.sh" 2>/dev/null || true
cp -p "$DEST/update.sh" "$BACKUP/update.sh" 2>/dev/null || true

OLD_HASH="$(hash_file "$BIN")"
BACKUP_HASH="$(hash_file "$BACKUP/router-monitor")"
[ -n "$OLD_HASH" ] && [ "$OLD_HASH" = "$BACKUP_HASH" ] \
    || die "当前二进制备份校验失败，未改动正在运行的版本"

rollback() {
    REASON="$1"
    echo "[router-monitor][错误] $REASON" >&2

    if [ "$SERVICE_STOPPED" = "1" ] || [ "$INSTALL_STARTED" = "1" ]; then
        say "正在回滚到 $LOCAL_VER ..."
        sh "$START" stop >/dev/null 2>&1 || true

        # 先删掉可能写入一半的新二进制，给 /data 腾出恢复空间。
        rm -f "$BIN.new" "$DEST/router-monitor.new" 2>/dev/null || true
        if [ -f "$BACKUP/router-monitor" ]; then
            rm -f "$BIN" 2>/dev/null || true
            if ! cp -p "$BACKUP/router-monitor" "$BIN"; then
                echo "[router-monitor][错误] 回滚失败：无法恢复旧二进制" >&2
                return 1
            fi
            chmod 755 "$BIN" 2>/dev/null || true
        fi
        if [ -f "$BACKUP/web/index.html" ]; then
            cp -p "$BACKUP/web/index.html" "$DEST/web/index.html.new" \
                && mv -f "$DEST/web/index.html.new" "$DEST/web/index.html"
        fi
        if [ -f "$BACKUP/router-monitor-start.sh" ]; then
            cp -p "$BACKUP/router-monitor-start.sh" "$START.new" \
                && mv -f "$START.new" "$START"
            chmod 755 "$START" 2>/dev/null || true
        fi
        if [ -f "$BACKUP/update.sh" ]; then
            cp -p "$BACKUP/update.sh" "$DEST/update.sh.new" \
                && mv -f "$DEST/update.sh.new" "$DEST/update.sh"
            chmod 755 "$DEST/update.sh" 2>/dev/null || true
        fi
        printf '%s\n' "$LOCAL_VER" > "$DEST/VERSION" 2>/dev/null || true

        if sh "$START" start >/dev/null 2>&1; then
            PORT="$("$BIN" --config "$DEST/config.json" --print-port 2>/dev/null || echo 8091)"
            case "$PORT" in ''|*[!0-9]*) PORT=8091 ;; esac
            N=0
            while [ "$N" -lt 12 ]; do
                if http_get "http://127.0.0.1:$PORT/api/health" | grep -q '"ok"'; then
                    say "已回滚到 $LOCAL_VER，服务已恢复。"
                    exit 1
                fi
                N=$((N + 1))
                sleep 1
            done
        fi
        echo "[router-monitor][错误] 回滚后服务仍未通过自检，请查看 $DEST/monitor.log" >&2
        tail -n 40 "$DEST/monitor.log" 2>/dev/null >&2 || true
    fi
    exit 1
}

say "停止当前服务..."
if ! sh "$START" stop; then
    die "停止当前服务失败，未改动已安装文件"
fi
SERVICE_STOPPED=1
INSTALL_STARTED=1

say "安装新二进制..."
rm -f "$BIN" || rollback "无法移除旧二进制"
if ! cp "$WORK/router-monitor" "$DEST/router-monitor.new"; then
    rollback "复制新二进制失败（可能是 /data 空间不足）"
    exit 1
fi
chmod 755 "$DEST/router-monitor.new" || rollback "设置新二进制权限失败"
mv -f "$DEST/router-monitor.new" "$BIN" || rollback "替换新二进制失败"

cp "$WORK/web/index.html" "$DEST/web/index.html.new" \
    || rollback "复制新网页失败"
chmod 644 "$DEST/web/index.html.new" || rollback "设置新网页权限失败"
mv -f "$DEST/web/index.html.new" "$DEST/web/index.html" \
    || rollback "替换新网页失败"

cp "$WORK/router-monitor-start.sh" "$START.new" \
    || rollback "复制新启动脚本失败"
chmod 755 "$START.new" || rollback "设置新启动脚本权限失败"
mv -f "$START.new" "$START" || rollback "替换新启动脚本失败"

printf '%s\n' "$REMOTE_VER" > "$DEST/VERSION" || rollback "写入 VERSION 失败"
sync 2>/dev/null || true

say "启动新版本..."
if ! sh "$START" start; then
    rollback "新版本启动失败"
    exit 1
fi

PORT="$("$BIN" --config "$DEST/config.json" --print-port 2>/dev/null || echo 8091)"
case "$PORT" in ''|*[!0-9]*) PORT=8091 ;; esac

OK=0
N=0
while [ "$N" -lt 15 ]; do
    BODY="$(http_get "http://127.0.0.1:$PORT/api/health" || true)"
    if echo "$BODY" | grep -q '"ok"'; then
        OK=1
        break
    fi
    N=$((N + 1))
    sleep 1
done
if [ "$OK" != "1" ]; then
    rollback "新版本未通过健康检查"
    exit 1
fi

say "健康检查通过：http://127.0.0.1:$PORT/api/health"

if cp "$WORK/update.sh" "$DEST/update.sh.new" \
    && chmod 755 "$DEST/update.sh.new" \
    && mv -f "$DEST/update.sh.new" "$DEST/update.sh"; then
    say "更新器自身已升级。"
else
    warn "程序已更新，但 update.sh 自升级失败；下次仍可使用旧更新器。"
    rm -f "$DEST/update.sh.new" 2>/dev/null || true
fi

if [ -f "$DEST/update.conf" ]; then
    chmod 600 "$DEST/update.conf" 2>/dev/null || true
fi

say "更新完成：$LOCAL_VER -> $REMOTE_VER"
say "浏览器刷新 http://<路由器IP>:$PORT/ 即可。"
