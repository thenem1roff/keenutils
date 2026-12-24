#!/bin/sh
# No Entware or root access required: only isolated mock downloads, real checksum
# verification/decompression, real local x86_64 menu cancellation, and mock dispatch.
set -eu
ROOT=$(pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
mkdir "$TMP/bin"
# Source only the new independent function block and actual submenu.
awk '/^# TorrBench: independent local disk test/ {copy=1}
     /^# End TorrBench integration\./ {copy=0}
     copy {print}' install >"$TMP/functions.sh"
awk '/^torrserver_menu\(\)/ {copy=1}
     /^# Menu 88: removal/ {copy=0}
     copy {print}' install >"$TMP/menu.sh"
. "$TMP/functions.sh"
. "$TMP/menu.sh"
TORRBENCH_BIN_DIR="$TMP/bin"
TB_TEST_ARCH=x86_64
TB_TEST_MODE=good
TB_TEST_FREE=999999
TB_TRACE="$TMP/downloads"
: >"$TB_TRACE"
say() { printf '%s\n' "$*"; }
err() { printf 'ERROR: %s\n' "$*" >&2; }
have() { [ "$1" != "sha256sum" ] || [ "$TB_TEST_MODE" != "no-sha" ] || return 1; command -v "$1" >/dev/null 2>&1; }
clean_up() { for tb_item in $TMP_FILES; do [ ! -f "$tb_item" ] || rm -f "$tb_item"; done; }
uname() { printf '%s\n' "$TB_TEST_ARCH"; }
df() { printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\ncloud 1000000 1 %s 1%% /mock\n' "$TB_TEST_FREE"; }
curl() {
    printf 'curl\n' >>"$TB_TRACE"
    out=''
    url=''
    while [ "$#" -gt 0 ]; do
        if [ "$1" = -o ]; then shift; out=$1; fi
        url=$1; shift
    done
    test -n "$out"
    case "$TB_TEST_MODE" in
      offline|wget) return 7 ;;
      corrupt) printf 'not a gzip binary' >"$out"; return 0 ;;
    esac
    case "$url" in
        */torrbench-linux-amd64.gz) cp "$ROOT/torrbench/assets/v0.2.0/torrbench-linux-amd64.gz" "$out" ;;
        *) echo "Unexpected download destination: $url" >&2; return 1 ;;
    esac
}
wget() {
    printf 'wget\n' >>"$TB_TRACE"
    [ "$TB_TEST_MODE" = wget ] || return 7
    out=''
    while [ "$#" -gt 0 ]; do
        if [ "$1" = -O ]; then shift; out=$1; fi
        shift
    done
    cp "$ROOT/torrbench/assets/v0.2.0/torrbench-linux-amd64.gz" "$out"
}
check_clean() {
    # No extra temporary packs or executable staging files.
    test -z "$(find "$TMP/bin" -type f \( -name '.keenutils-torrbench-pack.*' -o -name '.keenutils-torrbench-download.*' \) -print)"
}
torrbench_asset_info x86_64
BENCH="$TB_LOCAL"
# ARM64 asset verified without executing arm64 on x86_64.
torrbench_asset_info aarch64
torrbench_sha_matches "$ROOT/torrbench/assets/v0.2.0/$TB_ASSET" "$TB_PACK_SHA"
gzip -dc "$ROOT/torrbench/assets/v0.2.0/$TB_ASSET" >"$TMP/arm64-elf"
torrbench_sha_matches "$TMP/arm64-elf" "$TB_SHA"
# A true x86_64 binary opens the actual menu and exits without load on Enter.
# Go cancellation is exit 0; no work beyond displaying the menu occurs.
rc=0
printf '\n' | run_torrbench >"$TMP/first.log" 2>&1 || rc=$?
test "$rc" = 0
grep -Fq '1. HDD' "$TMP/first.log"
grep -Fq '2. SSD' "$TMP/first.log"
grep -Fq 'отменено' "$TMP/first.log"
torrbench_asset_info x86_64
torrbench_valid_file "$BENCH" "$TB_SHA"
"$BENCH" --version | grep -Fq '0.2.0-core-candidate'
"$BENCH" --help >"$TMP/help.log" 2>&1
grep -Fq 'core — официальное ядро TorrServer' "$TMP/help.log"
grep -Fq 'default "core"' "$TMP/help.log"
grep -Fq 'film-gb' "$TMP/help.log"
grep -Fq 'film-minutes' "$TMP/help.log"
grep -Fq 'piece-mib' "$TMP/help.log"
test "$(wc -l <"$TB_TRACE")" -eq 1
check_clean
printf '%s\n' "$BENCH" >"$TMP/expected"
torrbench_owned_cache_files >"$TMP/owned"
cmp "$TMP/owned" "$TMP/expected"
# Upgrade leaves the previous verified cache intact; self-uninstall can find
# both versions, but never names a foreign file for deletion.
LEGACY="$TMP/bin/.keenutils-torrbench-0.1.0-amd64"
gzip -dc "$ROOT/torrbench/assets/v0.1.0/torrbench-linux-amd64.gz" >"$LEGACY"
chmod 700 "$LEGACY"
torrbench_owned_cache_files >"$TMP/owned-both"
grep -Fxq "$BENCH" "$TMP/owned-both"
grep -Fxq "$LEGACY" "$TMP/owned-both"
printf 'unknown' >"$LEGACY"
test "$(torrbench_owned_cache_files)" = "$BENCH"
rm "$LEGACY"
# Cached binary runs while completely offline without download or decompression.
TB_TEST_MODE=offline
rc=0
printf '\n' | run_torrbench >"$TMP/offline.log" 2>&1 || rc=$?
test "$rc" -eq 0
grep -Fq '1. HDD' "$TMP/offline.log"
test "$(wc -l <"$TB_TRACE")" -eq 1
# Refuse to overwrite unknown or symlinked binary paths.
printf 'foreign' >"$BENCH"
chmod 700 "$BENCH"
if run_torrbench >"$TMP/foreign.log" 2>&1; then exit 1; fi
grep -Fq 'не перезаписываю' "$TMP/foreign.log"
test "$(cat "$BENCH")" = foreign
test -z "$(torrbench_owned_cache_files)"
rm "$BENCH"
printf 'unrelated' >"$TMP/target"
ln -s "$TMP/target" "$BENCH"
if run_torrbench >"$TMP/symlink.log" 2>&1; then exit 1; fi
test "$(cat "$TMP/target")" = unrelated
test -L "$BENCH"
rm "$BENCH"
# Tampered archive: refuse before decompress or execution, clean both temps.
TB_TEST_MODE=corrupt
if run_torrbench >"$TMP/corrupt.log" 2>&1; then exit 1; fi
grep -Fq 'SHA256 архива не совпадает' "$TMP/corrupt.log"
test ! -e "$BENCH"; check_clean
# Both download methods failing must not leave partial executable.
TB_TEST_MODE=offline
if run_torrbench >"$TMP/failed.log" 2>&1; then exit 1; fi
test ! -e "$BENCH"; check_clean
# Fallback to wget if curl is unavailable/fails.
TB_TEST_MODE=wget
rc=0
printf '\n' | run_torrbench >"$TMP/wget.log" 2>&1 || rc=$?
test "$rc" -eq 0
grep -Fq '1. HDD' "$TMP/wget.log"
check_clean
rm "$BENCH"
# Low-space, missing hash tool, unsupported arch all reject before downloader.
before=$(wc -l <"$TB_TRACE")
TB_TEST_FREE=0
TB_TEST_MODE=good
if run_torrbench >"$TMP/low.log" 2>&1; then exit 1; fi
grep -Fq '64 МиБ' "$TMP/low.log"
TB_TEST_FREE=999999
TB_TEST_MODE=no-sha
if run_torrbench >"$TMP/nohash.log" 2>&1; then exit 1; fi
grep -Fq 'Нет sha256sum' "$TMP/nohash.log"
TB_TEST_MODE=good
TB_TEST_ARCH=mips
if run_torrbench >"$TMP/arch.log" 2>&1; then exit 1; fi
grep -Fq 'только Linux aarch64 и x86_64' "$TMP/arch.log"
test "$(wc -l <"$TB_TRACE")" -eq "$before"
test ! -e "$BENCH"; check_clean
# Real submenu dispatch: no install/update/watchdog/cache functions invoked.
DISPATCH="$TMP/dispatch"
: >"$DISPATCH"
run_torrbench() { printf 'test\n' >>"$DISPATCH"; return 0; }
pause_menu() { IFS= read -r ignored || :; }
install_torrserver_wizard() { echo unexpected-install >>"$DISPATCH"; }
update_torrserver() { echo unexpected-update >>"$DISPATCH"; }
install_watchdog() { echo unexpected-watchdog >>"$DISPATCH"; }
setup_torr_cache() { echo unexpected-cache-config >>"$DISPATCH"; }
printf '5\n\n0\n' | torrserver_menu >"$TMP/menu.log"
grep -Fq '5. Тест диска (HDD/SSD)' "$TMP/menu.log"
test "$(cat "$DISPATCH")" = test
printf 'TorrBench regression tests passed (checksum, gzip, cache/offline, refusal, cleanup, submenu).\n'
