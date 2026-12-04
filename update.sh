#!/bin/sh
# router-monitor 手动更新 / 回滚器
#
#   sh /data/router-monitor/update.sh
#   sh /data/router-monitor/update.sh --check
#   sh /data/router-monitor/update.sh --list-backups
#   sh /data/router-monitor/update.sh --rollback
#   sh /data/router-monitor/update.sh --rollback --backup 20261203-012345-1.5.4-to-1.5.5
#
# 更新源目录必须包含：
#   VERSION
#   SHA256SUMS
#   router-monitor
#   update.sh
#   router-monitor-start.sh
#   web/index.html
#
# 更新前会把当前版本持久化备份到 $DEST/backups/，至少保留：
#   router-monitor、web/index.html、update.sh、
#   router-monitor-start.sh、VERSION
#
# 新文件先下载并校验到 /tmp，确认可用后才停服替换；
# 启动或健康检查失败会自动恢复到持久化备份。
set -u

PATH="/usr/sbin:/usr/bin:/sbin:/bin:/opt/bin:/opt/usr/bin:$PATH"
export PATH
umask 022

DEST="${ROUTER_MONITOR_DIR:-/data/router-monitor}"
START="${ROUTER_MONITOR_START:-/data/router-monitor-start.sh}"
BIN="$DEST/router-monitor"
CONF="$DEST/update.conf"
VERSION_FILE="$DEST/VERSION"
BACKUP_ROOT="$DEST/backups"
HISTORY_FILE="$DEST/update-history.jsonl"
DEFAULT_UPDATE_BASE="https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest"

LOCAL_VER=""
REMOTE_VER=""
BASE=""
CLI_BASE=""
CONFIG_BASE=""
CANDIDATE_BASES=""
ACTION="update"
BACKUP_SELECT=""
FORCE=0
WORK=""
HASH_MODE=""
PERSIST_BACKUP=""
PERSIST_BACKUP_EPHEMERAL=0
SERVICE_STOPPED=0
HEALTH_PORT=""

say() { echo "[router-monitor] $*"; }
warn() { echo "[router-monitor] 警告：$*" >&2; }
die() { echo "[router-monitor][错误] $*" >&2; exit 1; }

valid_backup_name() {
    case "$1" in
        ''|.|..) return 1 ;;
        */*|*\\*|*' '*|*[!A-Za-z0-9._-]*) return 1 ;;
    esac
    return 0
}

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

  --check                  只检查更新，不安装
  --force                  即使版本号相同也重新安装
  --base URL               临时指定更新源（覆盖 update.conf / RM_UPDATE_BASE）
  --rollback               回滚到最近一次持久化备份
  --rollback --backup NAME 回滚到指定备份
  --backup NAME            等价于 --rollback --backup NAME
  --list-backups           列出本机持久化备份
  -h, --help               显示帮助

更新源也可写入 $CONF：
  UPDATE_BASE="$DEFAULT_UPDATE_BASE"

持久化备份目录：
  $BACKUP_ROOT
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
        --rollback) ACTION="rollback" ;;
        --rollback=*)
            ACTION="rollback"
            BACKUP_SELECT="${1#--rollback=}"
            ;;
        --backup)
            shift
            [ "$#" -gt 0 ] || die "--backup 后缺少备份名称"
            ACTION="rollback"
            BACKUP_SELECT="$1"
            ;;
        --backup=*)
            ACTION="rollback"
            BACKUP_SELECT="${1#--backup=}"
            ;;
        --list-backups) ACTION="list-backups" ;;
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

list_backup_names() {
    [ -d "$BACKUP_ROOT" ] || return 0
    for DIR in "$BACKUP_ROOT"/*; do
        [ -d "$DIR" ] || continue
        [ -f "$DIR/router-monitor" ] || continue
        [ -f "$DIR/VERSION" ] || continue
        basename "$DIR"
    done | sort -r
}

if [ "$ACTION" = "list-backups" ]; then
    NAMES="$(list_backup_names)"
    if [ -z "$NAMES" ]; then
        say "暂无持久化备份。"
        exit 0
    fi
    for NAME in $NAMES; do
        VER="$(head -n 1 "$BACKUP_ROOT/$NAME/VERSION" 2>/dev/null | tr -d '\r\n ')"
        [ -n "$VER" ] || VER="unknown"
        printf '%s\t%s\n' "$NAME" "$VER"
    done
    exit 0
fi

[ -f "$DEST/config.json" ] || die "找不到配置 $DEST/config.json"
[ -f "$START" ] || die "找不到启动脚本 $START"

read_local_version() {
    V=""
    if [ -x "$BIN" ]; then
        V="$("$BIN" --version 2>/dev/null | head -n 1 | tr -d '\r\n')"
    fi
    if [ -z "$V" ] && [ -f "$VERSION_FILE" ]; then
        V="$(head -n 1 "$VERSION_FILE" 2>/dev/null | tr -d '\r\n ')"
    fi
    printf '%s' "$V"
}

LOCAL_VER="$(read_local_version)"
[ -n "$LOCAL_VER" ] || die "无法读取本机版本号"

if [ "$ACTION" = "update" ] || [ "$ACTION" = "check" ]; then
    [ -x "$BIN" ] || die "找不到可执行文件 $BIN"
fi

WORK="/tmp/router-monitor-update.$$"
[ ! -e "$WORK" ] || die "临时目录已存在：$WORK"
mkdir -p "$WORK/web" || die "无法创建临时目录 $WORK"

cleanup() {
    [ -n "$WORK" ] && [ -d "$WORK" ] && rm -rf "$WORK"
}
trap cleanup 0 1 2 15

http_get() {
    URL="$1"
    if command -v curl >/dev/null 2>&1; then
        BODY="$(curl -fsS --http1.1 --connect-timeout 5 --max-time 12 \
            -A "router-monitor-updater/$LOCAL_VER" "$URL" 2>/dev/null)" && {
            printf '%s' "$BODY"
            return 0
        }
    fi
    if command -v wget >/dev/null 2>&1; then
        wget -q -T 12 -O - "$URL" 2>/dev/null
    fi
}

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
            --connect-timeout 10 --max-time 180 \
            -A "router-monitor-updater/$LOCAL_VER" -o "$OUT" "$URL" 2>/dev/null; then
            DOWNLOAD_OK=1
        fi
    fi
    if [ "$DOWNLOAD_OK" != "1" ] && command -v wget >/dev/null 2>&1; then
        rm -f "$OUT"
        if wget -q -T 30 -O "$OUT" "$URL" 2>/dev/null; then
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

detect_hash_tool() {
    if command -v sha256sum >/dev/null 2>&1; then
        HASH_MODE="sha256sum"
    elif command -v shasum >/dev/null 2>&1; then
        HASH_MODE="shasum"
    elif command -v openssl >/dev/null 2>&1; then
        HASH_MODE="openssl"
    else
        HASH_MODE=""
    fi
}

hash_file() {
    FILE="$1"
    [ -n "$HASH_MODE" ] || return 1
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
            sub(/^\.\//, "", f)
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
    case "$EXPECT" in
        *[!0-9a-fA-F]*|'') die "SHA256SUMS 中 $REL 的哈希格式不合法" ;;
    esac
    [ "${#EXPECT}" -eq 64 ] || die "SHA256SUMS 中 $REL 的哈希长度不合法"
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

max_version() {
    MAX_VER=""
    for CAND_VER in "$@"; do
        [ -n "$CAND_VER" ] || continue
        case "$CAND_VER" in
            *[!0-9A-Za-z._-]*) continue ;;
        esac
        if [ -z "$MAX_VER" ] || version_is_newer "$CAND_VER" "$MAX_VER"; then
            MAX_VER="$CAND_VER"
        fi
    done
    printf '%s' "$MAX_VER"
}

next_patch_version() {
    awk -v v="$1" '
        BEGIN {
            sub(/^v/, "", v)
            n=split(v, A, ".")
            if (n != 3) exit 1
            for (i=1; i<=3; i++) {
                if (A[i] !~ /^[0-9]+$/) exit 1
            }
            printf "%d.%d.%d\n", A[1], A[2], A[3]+1
        }
    '
}

discover_latest_version() {
    STAMP="$(date +%s 2>/dev/null || echo 0)"
    JSON="$(http_get "https://data.jsdelivr.com/v1/package/gh/Polarisazz/router-monitor?rm=$STAMP")"
    [ -n "$JSON" ] || return 1
    VERSIONS="$(printf '%s' "$JSON" | tr -d '\r\n' \
        | sed -n 's/.*"versions"[[:space:]]*:[[:space:]]*\[\([^]]*\)\].*/\1/p' \
        | tr ',' '\n' | tr -d '" \t')"
    BEST_DISCOVERED=""
    for VERSION in $VERSIONS; do
        case "$VERSION" in
            ''|*[!0-9A-Za-z._-]*) continue ;;
        esac
        if [ -z "$BEST_DISCOVERED" ] \
            || version_is_newer "$VERSION" "$BEST_DISCOVERED"; then
            BEST_DISCOVERED="$VERSION"
        fi
    done
    [ -n "$BEST_DISCOVERED" ] || return 1
    printf '%s' "$BEST_DISCOVERED"
}

discover_github_tags() {
    API_JSON="$(http_get "https://api.github.com/repos/Polarisazz/router-monitor/tags?per_page=30&rm=$STAMP")"
    [ -n "$API_JSON" ] || return 1
    TAGS="$(printf '%s' "$API_JSON" | tr ',' '\n' \
        | sed -n 's/.*"name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')"
    [ -n "$TAGS" ] || return 1
    printf '%s\n' "$TAGS"
}

probe_fixed_version() {
    PROBE_VER="$1"
    for PROBE_MIRROR in $LOOK_MIRRORS; do
        PROBE_BASE="${PROBE_MIRROR%@*}@$PROBE_VER"
        PROBE_RESULT="$(http_get "$PROBE_BASE/VERSION?rm=$STAMP" \
            | head -n 1 | tr -d ' \t\r\n')"
        [ "$PROBE_RESULT" = "$PROBE_VER" ] || continue
        BEST_VER="$PROBE_VER"
        BEST_BASE="$PROBE_BASE"
        return 0
    done
    return 1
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
    LOOK_MIRRORS="$MIRRORS"
    BEST_VER=""
    BEST_BASE=""
    STAMP="$(date +%s 2>/dev/null || echo 0)"

    # @latest 在 jsDelivr 上可能长时间命中旧缓存。先查 jsDelivr 的
    # 版本目录；它只用于发现版本，实际文件仍从不可变的 @<版本号> 下载。
    if [ -z "${RM_UPDATE_MIRRORS:-}" ]; then
        DISCOVERED_VER="$(discover_latest_version || true)"
        if [ -n "$DISCOVERED_VER" ]; then
            BEST_VER="$DISCOVERED_VER"
            BEST_BASE="https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@$DISCOVERED_VER"
        fi
    fi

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

    if [ -z "${RM_UPDATE_MIRRORS:-}" ]; then
        RAW_VER="$(http_get "https://raw.githubusercontent.com/Polarisazz/router-monitor/main/VERSION?rm=$STAMP" \
            | head -n 1 | tr -d ' \t\r\n')"
        case "$RAW_VER" in
            ''|*[!0-9A-Za-z._-]*) : ;;
            *)
                if [ -z "$BEST_VER" ] || version_is_newer "$RAW_VER" "$BEST_VER"; then
                    BEST_VER="$RAW_VER"
                    BEST_BASE="https://raw.githubusercontent.com/Polarisazz/router-monitor/main"
                fi
                ;;
        esac
    fi

    # jsDelivr 的版本目录和 GitHub raw 都可能被 CDN 缓存旧版本。
    # GitHub 标签/Atom 只在尚未发现高于本机的版本时查询，减少慢网络下的请求。
    NEED_MORE_VERSION_SOURCES=0
    if [ -z "$BEST_VER" ] || ! version_is_newer "$BEST_VER" "$LOCAL_VER"; then
        NEED_MORE_VERSION_SOURCES=1
    fi

    if [ -z "${RM_UPDATE_MIRRORS:-}" ] && [ "$NEED_MORE_VERSION_SOURCES" = "1" ]; then
        GITHUB_TAGS="$(discover_github_tags || true)"
        for GITHUB_VER in $GITHUB_TAGS; do
            GITHUB_VER="${GITHUB_VER#v}"
            case "$GITHUB_VER" in
                ''|*[!0-9A-Za-z._-]*) continue ;;
            esac
            if [ -z "$BEST_VER" ] || version_is_newer "$GITHUB_VER" "$BEST_VER"; then
                BEST_VER="$GITHUB_VER"
                BEST_BASE="https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@$GITHUB_VER"
            fi
        done
    fi

    if [ -z "${RM_UPDATE_MIRRORS:-}" ] && [ "$NEED_MORE_VERSION_SOURCES" = "1" ]; then
        for ATOM_URL in \
            "https://github.com/Polarisazz/router-monitor/tags.atom?rm=$STAMP" \
            "https://github.com/Polarisazz/router-monitor/releases.atom?rm=$STAMP"
        do
            ATOM_XML="$(http_get "$ATOM_URL")"
            [ -n "$ATOM_XML" ] || continue
            ATOM_VERS="$(printf '%s' "$ATOM_XML" | tr '<' '\n' \
                | sed -n 's#^title>\(v\{0,1\}[0-9][0-9A-Za-z._-]*\).*#\1#p')"
            for ATOM_VER in $ATOM_VERS; do
                ATOM_VER="${ATOM_VER#v}"
                case "$ATOM_VER" in
                    ''|*[!0-9A-Za-z._-]*) continue ;;
                esac
                if [ -z "$BEST_VER" ] || version_is_newer "$ATOM_VER" "$BEST_VER"; then
                    BEST_VER="$ATOM_VER"
                    BEST_BASE="https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@$ATOM_VER"
                fi
            done
        done
    fi

    # jsDelivr 的 @latest、版本目录和 GitHub 元数据可能同时命中旧缓存。
    # 从当前已知版本或本机版本之后探测不可变的补丁标签；一旦探测失败就停止，
    # 避免网络不可用时产生大量超时请求。
    if [ -n "$BEST_VER" ] && ! version_is_newer "$BEST_VER" "$LOCAL_VER"; then
        LOOK_VER="$(max_version "$BEST_VER" "$LOCAL_VER")"
        LOOK_COUNT=0
        while [ "$LOOK_COUNT" -lt 8 ]; do
            NEXT_VER="$(next_patch_version "$LOOK_VER" || true)"
            [ -n "$NEXT_VER" ] || break
            LOOK_VER="$NEXT_VER"
            LOOK_COUNT=$((LOOK_COUNT + 1))
            if ! probe_fixed_version "$NEXT_VER"; then
                break
            fi
        done
    fi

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
        CANDIDATE_BASES=""
        for MIRROR in $MIRRORS; do
            append_candidate_base "$MIRROR"
        done
        append_candidate_base "https://raw.githubusercontent.com/Polarisazz/router-monitor/main"
    fi
}

stop_service() {
    if ! sh "$START" stop; then
        return 1
    fi
    SERVICE_STOPPED=1
    return 0
}

copy_current_to() {
    OUT="$1"
    mkdir -p "$OUT/web" || return 1
    [ -f "$BIN" ] && { cp -p "$BIN" "$OUT/router-monitor" || return 1; }
    [ -f "$DEST/web/index.html" ] && { cp -p "$DEST/web/index.html" "$OUT/web/index.html" || return 1; }
    [ -f "$DEST/update.sh" ] && { cp -p "$DEST/update.sh" "$OUT/update.sh" || return 1; }
    [ -f "$START" ] && { cp -p "$START" "$OUT/router-monitor-start.sh" || return 1; }
    if [ -f "$VERSION_FILE" ]; then
        cp -p "$VERSION_FILE" "$OUT/VERSION" || return 1
    else
        printf '%s\n' "$LOCAL_VER" > "$OUT/VERSION" || return 1
    fi
    return 0
}

free_space_kb() {
    FREE_KB_VALUE="$(df -Pk "$1" 2>/dev/null | awk 'NR==2 {print $4; exit}')"
    if [ -z "$FREE_KB_VALUE" ]; then
        FREE_KB_VALUE="$(df -k "$1" 2>/dev/null | awk 'NR==2 {print $4; exit}')"
    fi
    printf '%s' "$FREE_KB_VALUE"
}

backup_size_kb() {
    TOTAL_BYTES=0
    for FILE in "$BIN" "$DEST/web/index.html" "$DEST/update.sh" "$START" "$VERSION_FILE"; do
        [ -f "$FILE" ] || continue
        SIZE="$(wc -c < "$FILE" 2>/dev/null | tr -d ' ')"
        case "$SIZE" in
            ''|*[!0-9]*) continue ;;
        esac
        TOTAL_BYTES=$((TOTAL_BYTES + SIZE))
    done
    echo $((TOTAL_BYTES / 1024 + 512))
}

prepare_backup_space() {
    NEED_KB="$(backup_size_kb)"
    FREE_KB="$(free_space_kb "$DEST")"
    case "$NEED_KB" in ''|*[!0-9]*) return 0 ;; esac
    case "$FREE_KB" in ''|*[!0-9]*) return 0 ;; esac
    [ "$FREE_KB" -ge "$NEED_KB" ] && return 0

    for NAME in $(list_backup_names); do
        [ "$FREE_KB" -ge "$NEED_KB" ] && break
        warn "空间不足（剩余 ${FREE_KB} KB，需要约 ${NEED_KB} KB），删除旧备份：$NAME"
        rm -rf "$BACKUP_ROOT/$NAME" 2>/dev/null || return 1
        FREE_KB="$(free_space_kb "$DEST")"
        case "$FREE_KB" in ''|*[!0-9]*) FREE_KB=0 ;; esac
    done
    [ "$FREE_KB" -ge "$NEED_KB" ] && return 0
    warn "持久化备份空间仍不足（需要约 ${NEED_KB} KB，剩余 ${FREE_KB} KB），改用 /tmp 临时回滚备份。"
    return 2
}

backup_to() {
    TARGET="$1"
    NOTE="${2:-更新前自动备份}"
    rm -rf "$TARGET" 2>/dev/null || true
    mkdir "$TARGET" || return 1
    mkdir "$TARGET/web" || return 1
    chmod 700 "$TARGET" 2>/dev/null || true
    if ! copy_current_to "$TARGET"; then
        rm -rf "$TARGET" 2>/dev/null || true
        return 1
    fi
    for REL in router-monitor web/index.html update.sh router-monitor-start.sh VERSION; do
        if [ ! -f "$TARGET/$REL" ]; then
            warn "当前版本缺少 $DEST/$REL，无法创建完整回滚备份"
            rm -rf "$TARGET" 2>/dev/null || true
            return 1
        fi
    done
    NOW="$(date +%s 2>/dev/null || echo 0)"
    cat > "$TARGET/manifest.json" <<EOF
{"time":$NOW,"from":"$LOCAL_VER","to":"$REMOTE_VER","note":"$NOTE"}
EOF
    chmod 600 "$TARGET/manifest.json" 2>/dev/null || true
    sync 2>/dev/null || true
    return 0
}

backup_current() {
    [ -d "$BACKUP_ROOT" ] || mkdir -p "$BACKUP_ROOT" || return 1
    chmod 700 "$BACKUP_ROOT" 2>/dev/null || true

    prepare_backup_space
    SPACE_STATUS=$?
    if [ "$SPACE_STATUS" = "2" ]; then
        TARGET="/tmp/router-monitor-backup.$$"
        if backup_to "$TARGET" "更新前临时备份（/data 空间不足）"; then
            PERSIST_BACKUP="$TARGET"
            PERSIST_BACKUP_EPHEMERAL=1
            warn "临时回滚备份：$TARGET（路由器重启后会丢失）"
            return 0
        fi
        return 1
    fi
    [ "$SPACE_STATUS" = "0" ] || return 1

    STAMP="$(date +%Y%m%d-%H%M%S 2>/dev/null || date +%s 2>/dev/null || echo 0)"
    case "$STAMP" in
        ''|*[!0-9A-Za-z-]*) STAMP="$(date +%s 2>/dev/null || echo 0)" ;;
    esac
    BASE_NAME="$STAMP-$LOCAL_VER-to-$REMOTE_VER"
    NAME="$BASE_NAME"
    N=1
    while [ -e "$BACKUP_ROOT/$NAME" ]; do
        NAME="$BASE_NAME-$N"
        N=$((N + 1))
    done
    TARGET="$BACKUP_ROOT/$NAME"
    backup_to "$TARGET" || return 1
    PERSIST_BACKUP="$TARGET"
    return 0
}

prune_backups() {
    [ -d "$BACKUP_ROOT" ] || return 0
    COUNT=0
    for NAME in $(list_backup_names); do
        COUNT=$((COUNT + 1))
        [ "$COUNT" -le 1 ] && continue
        rm -rf "$BACKUP_ROOT/$NAME" 2>/dev/null || true
    done
}

install_file() {
    SRC="$1"
    DST="$2"
    MODE="$3"
    [ -f "$SRC" ] || return 1
    rm -f "$DST.new" 2>/dev/null || true
    cp -p "$SRC" "$DST.new" || return 1
    chmod "$MODE" "$DST.new" || return 1
    mv -f "$DST.new" "$DST" || return 1
}

install_binary() {
    SRC="$1"
    [ -f "$SRC" ] || return 1
    rm -f "$BIN" 2>/dev/null || true
    cp -p "$SRC" "$BIN" || return 1
    chmod 755 "$BIN" || return 1
}

install_components() {
    SRC_DIR="$1"
    [ -f "$SRC_DIR/router-monitor" ] || return 1
    [ -f "$SRC_DIR/web/index.html" ] || return 1
    [ -f "$SRC_DIR/update.sh" ] || return 1
    [ -f "$SRC_DIR/router-monitor-start.sh" ] || return 1
    [ -f "$SRC_DIR/VERSION" ] || return 1

    mkdir -p "$DEST/web" || return 1
    install_binary "$SRC_DIR/router-monitor" || return 1
    install_file "$SRC_DIR/web/index.html" "$DEST/web/index.html" 644 || return 1
    install_file "$SRC_DIR/router-monitor-start.sh" "$START" 755 || return 1
    install_file "$SRC_DIR/update.sh" "$DEST/update.sh" 755 || return 1
    install_file "$SRC_DIR/VERSION" "$VERSION_FILE" 644 || return 1
    sync 2>/dev/null || true
    return 0
}

ensure_autostart() {
    [ -f "$START" ] || return 0
    command -v uci >/dev/null 2>&1 || return 0
    uci -q delete firewall.router_monitor 2>/dev/null || true
    uci set firewall.router_monitor=include || return 1
    uci set firewall.router_monitor.type='script' || return 1
    uci set firewall.router_monitor.path="$START" || return 1
    uci set firewall.router_monitor.enabled='1' || return 1
    uci set firewall.router_monitor.reload='1' || return 1
    uci commit firewall || return 1
    return 0
}

start_and_check() {
    HEALTH_PORT=""
    if ! sh "$START" start; then
        return 1
    fi
    PORT="$("$BIN" --config "$DEST/config.json" --print-port 2>/dev/null || echo 8091)"
    case "$PORT" in ''|*[!0-9]*) PORT=8091 ;; esac
    N=0
    while [ "$N" -lt 15 ]; do
        BODY="$(http_get "http://127.0.0.1:$PORT/api/health" || true)"
        if echo "$BODY" | grep -q '"ok"'; then
            HEALTH_PORT="$PORT"
            return 0
        fi
        N=$((N + 1))
        sleep 1
    done
    return 1
}

append_history() {
    FROM="$1"
    TO="$2"
    RESULT="$3"
    NOTE="$4"
    NOW="$(date +%s 2>/dev/null || echo 0)"
    NOTE="$(printf '%s' "$NOTE" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' | tr '\r\n' '  ')"
    LINE="$(printf '{"time":%s,"from":"%s","to":"%s","result":"%s","note":"%s"}' \
        "$NOW" "$FROM" "$TO" "$RESULT" "$NOTE")"
    [ -n "$HISTORY_FILE" ] || return 0
    {
        printf '%s\n' "$LINE" >> "$HISTORY_FILE" || return 1
        chmod 600 "$HISTORY_FILE" 2>/dev/null || true
        TMP="$HISTORY_FILE.tmp"
        tail -n 200 "$HISTORY_FILE" > "$TMP" 2>/dev/null \
            && mv -f "$TMP" "$HISTORY_FILE" 2>/dev/null
    } 2>/dev/null
    return 0
}

auto_rollback() {
    REASON="$1"
    echo "[router-monitor][错误] $REASON" >&2
    say "正在自动回滚到 $LOCAL_VER ..."
    sh "$START" stop >/dev/null 2>&1 || true

    if [ -n "$PERSIST_BACKUP" ] \
        && install_components "$PERSIST_BACKUP" \
        && start_and_check; then
        append_history "$LOCAL_VER" "$REMOTE_VER" "failed" "自动回滚：$REASON" || true
        prune_backups
        say "已恢复到 $LOCAL_VER，服务健康检查通过。"
        if [ "$PERSIST_BACKUP_EPHEMERAL" = "1" ]; then
            rm -rf "$PERSIST_BACKUP" 2>/dev/null || true
            say "更新未完成；已从临时备份回滚。"
        else
            say "更新未完成；备份位置：$PERSIST_BACKUP"
        fi
        exit 1
    fi

    append_history "$LOCAL_VER" "$REMOTE_VER" "failed" "自动回滚失败：$REASON" || true
    echo "[router-monitor][错误] 自动回滚后服务仍未通过健康检查，请查看 $DEST/monitor.log" >&2
    tail -n 60 "$DEST/monitor.log" 2>/dev/null >&2 || true
    exit 1
}

if [ "$ACTION" = "rollback" ]; then
    NAMES="$(list_backup_names)"
    [ -n "$NAMES" ] || die "没有可用的持久化备份"
    if [ -n "$BACKUP_SELECT" ]; then
        valid_backup_name "$BACKUP_SELECT" || die "备份名称不合法：$BACKUP_SELECT"
        TARGET_DIR="$BACKUP_ROOT/$BACKUP_SELECT"
        [ -d "$TARGET_DIR" ] || die "找不到备份：$BACKUP_SELECT"
    else
        for NAME in $NAMES; do
            TARGET_DIR="$BACKUP_ROOT/$NAME"
            BACKUP_SELECT="$NAME"
            break
        done
    fi
    [ -f "$TARGET_DIR/router-monitor" ] || die "备份缺少 router-monitor：$BACKUP_SELECT"
    [ -f "$TARGET_DIR/web/index.html" ] || die "备份缺少 web/index.html：$BACKUP_SELECT"
    TARGET_VER="$(head -n 1 "$TARGET_DIR/VERSION" 2>/dev/null | tr -d '\r\n ')"
    [ -n "$TARGET_VER" ] || TARGET_VER="unknown"

    say "当前版本：$LOCAL_VER"
    say "目标备份：$BACKUP_SELECT（版本 $TARGET_VER）"
    PRE="$WORK/pre-rollback"
    copy_current_to "$PRE" || die "无法备份回滚前版本，未改动正在运行的文件"

    stop_service || die "停止当前服务失败，未执行回滚"
    if ! install_components "$TARGET_DIR"; then
        say "回滚文件写入失败，正在恢复回滚前版本..."
        install_components "$PRE" || true
        sh "$START" start >/dev/null 2>&1 || true
        append_history "$LOCAL_VER" "$TARGET_VER" "failed" "手动回滚写入失败" || true
        die "回滚失败，已尝试恢复原版本"
    fi

    if start_and_check; then
        append_history "$LOCAL_VER" "$TARGET_VER" "success" "手动回滚：$BACKUP_SELECT" || true
        say "回滚完成：$LOCAL_VER -> $TARGET_VER"
        say "健康检查通过：http://127.0.0.1:$HEALTH_PORT/api/health"
        say "浏览器刷新 http://<路由器IP>:$HEALTH_PORT/ 即可。"
        exit 0
    fi

    echo "[router-monitor][错误] 目标备份未通过健康检查，正在恢复回滚前版本..." >&2
    sh "$START" stop >/dev/null 2>&1 || true
    if install_components "$PRE" && start_and_check; then
        append_history "$LOCAL_VER" "$TARGET_VER" "failed" "手动回滚健康检查失败，已恢复原版本" || true
        say "已恢复回滚前版本 $LOCAL_VER，服务健康检查通过。"
    else
        append_history "$LOCAL_VER" "$TARGET_VER" "failed" "手动回滚失败且恢复原版本失败" || true
        tail -n 60 "$DEST/monitor.log" 2>/dev/null >&2 || true
        echo "[router-monitor][错误] 恢复原版本后仍未通过健康检查，请查看 $DEST/monitor.log" >&2
    fi
    exit 1
fi

migrate_update_conf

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

say "本机版本：$LOCAL_VER"
probe_update_mirrors
say "更新源：$BASE"
download_plain "VERSION" "$WORK/VERSION" \
    || die "下载失败：VERSION
     已尝试：$CANDIDATE_BASES
     请检查路由器 DNS、ShellCrash 分流或代理节点。"
REMOTE_VER="$(head -n 1 "$WORK/VERSION" | tr -d '\r\n ')"
[ -n "$REMOTE_VER" ] || die "远端 VERSION 文件为空"
case "$REMOTE_VER" in
    *[!0-9A-Za-z._-]*) die "远端 VERSION 格式不合法：$REMOTE_VER" ;;
esac
say "远端版本：$REMOTE_VER"

if [ "$ACTION" = "check" ]; then
    if [ "$REMOTE_VER" = "$LOCAL_VER" ]; then
        say "已是最新版本，无需更新。"
    elif version_is_newer "$REMOTE_VER" "$LOCAL_VER"; then
        say "发现新版本：$LOCAL_VER -> $REMOTE_VER"
        say "执行更新：sh $DEST/update.sh"
    else
        say "远端版本低于本机（$LOCAL_VER -> $REMOTE_VER）；已尝试多个更新源，可能是 CDN 缓存尚未刷新。"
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

detect_hash_tool
[ -n "$HASH_MODE" ] \
    || die "缺少 SHA-256 校验工具（sha256sum/shasum/openssl），已中止更新"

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

say "创建回滚备份..."
backup_current || die "无法创建回滚备份，未改动正在运行的版本"
say "备份已保存：$PERSIST_BACKUP"

say "停止当前服务..."
stop_service || die "停止当前服务失败，未改动已安装文件"

say "安装新版本..."
install_components "$WORK" || auto_rollback "写入新版本文件失败"

if ensure_autostart; then
    say "开机自启已确认：firewall.router_monitor"
else
    warn "未能注册 firewall.router_monitor，开机自启可能失效；可重新执行 install.sh 修复"
fi

say "启动新版本..."
start_and_check || auto_rollback "新版本启动或健康检查失败"

if [ "$PERSIST_BACKUP_EPHEMERAL" = "1" ] && [ -n "$PERSIST_BACKUP" ]; then
    rm -rf "$PERSIST_BACKUP" 2>/dev/null || true
fi
append_history "$LOCAL_VER" "$REMOTE_VER" "success" "更新成功" || true
prune_backups

if [ -f "$DEST/update.conf" ]; then
    chmod 600 "$DEST/update.conf" 2>/dev/null || true
fi

say "更新完成：$LOCAL_VER -> $REMOTE_VER"
say "健康检查通过：http://127.0.0.1:$HEALTH_PORT/api/health"
if [ "$PERSIST_BACKUP_EPHEMERAL" = "1" ]; then
    say "提示：/data 空间不足，本次未保留持久化回滚备份。"
else
    say "回滚备份：$PERSIST_BACKUP"
fi
say "手动回滚：sh $DEST/update.sh --rollback"
say "浏览器刷新 http://<路由器IP>:$HEALTH_PORT/ 即可。"
