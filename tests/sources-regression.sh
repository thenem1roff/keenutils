#!/bin/sh
# Source allowlist, cached fallback and delegated upstream menu smoke tests.
set -eu
awk '
    /^source_url_allowed\(\) \{/ {inside=1}
    /^repo_add\(\) \{/ {inside=0}
    inside {print}
' install >/tmp/keenutils-sources-functions.sh
# shellcheck disable=SC1091
. /tmp/keenutils-sources-functions.sh
say() { printf '%s\n' "$*"; }
err() { printf '%s\n' "$*" >&2; }
have() { command -v "$1" >/dev/null 2>&1; }
ensure_mktemp() { :; }
BASE_URL=https://raw.githubusercontent.com/thenem1roff/keenutils/main
SOURCES_CACHE=/opt/etc/keenutils/sources.conf
SOURCES_READY=0
mkdir -p /opt/etc/keenutils
sources_validate ./sources.conf
# Every source is mandatory, including Flashkeen.
sed '/^flashkeen|/d' ./sources.conf >/tmp/keenutils-missing-flashkeen
if sources_validate /tmp/keenutils-missing-flashkeen; then
    echo 'Accepted a catalog without the required Flashkeen source' >&2
    exit 1
fi
cp ./sources.conf /tmp/keenutils-valid-sources
# A host outside the official repo must not be accepted.
sed 's|https://raw.githubusercontent.com/rndnaame/nfqws-menu/main/nfqws-menu.sh|https://evil.example/installer.sh|' \
    ./sources.conf >/tmp/keenutils-bad-sources
if sources_validate /tmp/keenutils-bad-sources; then exit 1; fi
# Duplicate and missing keys are rejected.
cat ./sources.conf ./sources.conf > /tmp/keenutils-duplicate-sources
if sources_validate /tmp/keenutils-duplicate-sources; then exit 1; fi
# Rejected downloads cannot poison a valid on-disk snapshot.
cp ./sources.conf "$SOURCES_CACHE"
wget() { cp /tmp/keenutils-bad-sources "$3"; }
curl() { return 1; }
sources_refresh
cmp -s ./sources.conf "$SOURCES_CACHE"
source_get nfqws_menu
[ "$SOURCE_URL" = "https://raw.githubusercontent.com/rndnaame/nfqws-menu/main/nfqws-menu.sh" ]
# GitHub unavailable: use last valid cache without modifying it.
SOURCES_READY=0
wget() { return 1; }
sources_refresh
source_get keenkit
[ -n "$SOURCE_URL" ]
# If no good local catalog and the network fails, refuse the operation.
SOURCES_READY=0
printf 'invalid\n' > "$SOURCES_CACHE"
if sources_refresh; then
    echo 'accepted invalid offline sources' >&2
    exit 1
fi
# Entrypoint 4 runs the installed upstream menu without downloading it.
# The delegated process must create hostlists/blobs readable by nfqws
# (runs as nobody), even though KeenUtils itself uses umask 077.
cat >/opt/nfqws-menu.sh <<'MOCK_MENU'
#!/bin/sh
printf 'UPSTREAM NFQWS MENU OPENED\n'
printf 'UPSTREAM UMASK=%s\n' "$(umask)"
printf 'example.org\n' >/opt/etc/keenutils-test-nfqws.list
printf 'fake blob\n' >/opt/etc/keenutils-test-nfqws.bin
selection=''
IFS= read -r selection || :
printf 'UPSTREAM EXIT=%s\n' "$selection"
exit 0
MOCK_MENU
chmod 755 /opt/nfqws-menu.sh
rm -f /opt/bin/menu
# 00 in nfqws-menu, Enter at KeenUtils pause, then 00 exits KeenUtils.
printf '4\n00\n\n00\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-nfqws-menu.log
grep -Fq 'UPSTREAM NFQWS MENU OPENED' /tmp/keenutils-nfqws-menu.log
grep -Fq 'UPSTREAM EXIT=00' /tmp/keenutils-nfqws-menu.log
# Batch queue must install or verify nfqws-menu without running its UI.
printf '77\n4\n\n00\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-nfqws-batch-present.log
grep -Fq 'nfqws-menu установлен и проверен. Автозапуск меню пропущен.' /tmp/keenutils-nfqws-batch-present.log
if grep -Fq 'UPSTREAM NFQWS MENU OPENED' /tmp/keenutils-nfqws-batch-present.log; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi
grep -Fq 'Очередь завершена без обнаруженных ошибок.' /tmp/keenutils-nfqws-batch-present.log
grep -Fq '  4. nfqws-menu' /tmp/keenutils-nfqws-menu.log
grep -Fq '  8. TorrServer' /tmp/keenutils-nfqws-menu.log
grep -Fq 'Выход.' /tmp/keenutils-nfqws-menu.log
grep -Fq 'UPSTREAM UMASK=0022' /tmp/keenutils-nfqws-menu.log
# /opt/etc can have a default ACL on CI hosts; check actual nobody access
# rather than hard-coding the numeric mode (which ACL inheritance can alter).
su -s /bin/sh nobody -c 'test -r /opt/etc/keenutils-test-nfqws.list && test -r /opt/etc/keenutils-test-nfqws.bin'
# Enter in upstream menu also returns to KeenUtils (without exiting it).
printf '4\n\n\n00\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-nfqws-menu-enter.log
grep -Fq 'UPSTREAM EXIT=' /tmp/keenutils-nfqws-menu-enter.log
grep -Fq 'Выход.' /tmp/keenutils-nfqws-menu-enter.log
# The parent's mask remains strict after the delegated call finishes.
awk '/^launch_nfqws_menu\(\) \{/ {copy=1}
     /^install_keenkit\(\) \{/ {copy=0}
     copy {print}' install >/tmp/keenutils-launch-nfqws-test.sh
. /tmp/keenutils-launch-nfqws-test.sh
umask 077
launch_nfqws_menu </dev/null >/tmp/keenutils-nfqws-direct.log
[ "$(umask)" = 0077 ]
rm -f /opt/etc/keenutils-test-nfqws.list /opt/etc/keenutils-test-nfqws.bin
# First run: fetch catalog + install only the original menu from its repository.
rm -f /opt/nfqws-menu.sh "$SOURCES_CACHE"
cp ./sources.conf /tmp/keenutils-ci-sources
cat >/opt/bin/wget <<'MOCK_DOWNLOAD'
#!/bin/sh
[ "$1" = '-q' ] && [ "$2" = '-O' ] || exit 1
case "$4" in
    */sources.conf) cp /tmp/keenutils-ci-sources "$3" ;;
    */nfqws-menu.sh)
        cat >"$3" <<'FIRST_INSTALL_MENU'
#!/bin/sh
printf 'UPSTREAM FIRST INSTALL OK\n'
printf 'FIRST INSTALL UMASK=%s\n' "$(umask)"
printf 'example.org\n' >/opt/etc/keenutils-first-install.list
FIRST_INSTALL_MENU
        ;;
    *) exit 1 ;;
esac
MOCK_DOWNLOAD
chmod 755 /opt/bin/wget
printf '4\n\n\n00\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-first-menu.log
grep -q 'UPSTREAM FIRST INSTALL OK' /tmp/keenutils-first-menu.log
# New upstream menu installation from the queue must download and save
# the same file without executing it.
rm -f /opt/nfqws-menu.sh
printf '77\n4\n\n\n00\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-nfqws-batch-first.log
test -s /opt/nfqws-menu.sh
grep -Fq 'nfqws-menu установлен и проверен. Автозапуск меню пропущен.' /tmp/keenutils-nfqws-batch-first.log
if grep -Fq 'UPSTREAM FIRST INSTALL OK' /tmp/keenutils-nfqws-batch-first.log; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi
grep -Fq 'Очередь завершена без обнаруженных ошибок.' /tmp/keenutils-nfqws-batch-first.log
test "$(readlink /opt/bin/menu)" = /opt/nfqws-menu.sh
# A foreign command must not be overwritten.
rm -f /opt/bin/menu
printf '#!/bin/sh\necho FOREIGN\n' >/opt/bin/menu
chmod 755 /opt/bin/menu
printf '77\n4\n\n00\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-menu-alias-conflict.log
grep -Fq 'Команда menu занята другим файлом' /tmp/keenutils-menu-alias-conflict.log
grep -Fq '4. nfqws-menu: Ошибка' /tmp/keenutils-menu-alias-conflict.log
grep -Fq 'FOREIGN' /opt/bin/menu
rm -f /opt/bin/menu
grep -Fq 'Выход.' /tmp/keenutils-first-menu.log
grep -Fq 'FIRST INSTALL UMASK=0022' /tmp/keenutils-first-menu.log
[ -s /opt/nfqws-menu.sh ]
su -s /bin/sh nobody -c 'test -r /opt/etc/keenutils-first-install.list'
rm -f /opt/etc/keenutils-first-install.list
sources_validate "$SOURCES_CACHE"
# A cached source catalog symlink must not be followed or overwritten.
printf 'external data stays\n' >/tmp/keenutils-source-canary
rm -f "$SOURCES_CACHE"
ln -s /tmp/keenutils-source-canary "$SOURCES_CACHE"
SOURCES_READY=0
if sources_refresh >/tmp/keenutils-source-link.log 2>&1; then
    echo 'Accepted symbolic-link sources.conf' >&2
    exit 1
fi
grep -Fxq 'external data stays' /tmp/keenutils-source-canary
test -L "$SOURCES_CACHE"
rm -f "$SOURCES_CACHE"

# New opkg feed files must be created atomically and must not follow links.
awk '/^repo_add\(\) \{/ {copy=1}
     /^fetch_and_run\(\) \{/ {copy=0}
     copy {print}' install >/tmp/keenutils-test-repo-add.sh
. /tmp/keenutils-test-repo-add.sh
mkdir -p /opt/etc/opkg
rm -f /opt/etc/opkg/keenutils-audit.conf
ln -s /tmp/keenutils-source-canary /opt/etc/opkg/keenutils-audit.conf
if repo_add keenutils-audit https://example.org/repo >/tmp/keenutils-feed-link.log 2>&1; then
    echo 'Repo feed overwrote symlink' >&2
    exit 1
fi
grep -Fxq 'external data stays' /tmp/keenutils-source-canary
rm -f /opt/etc/opkg/keenutils-audit.conf
repo_add keenutils-audit https://example.org/repo
grep -Fxq 'src/gz keenutils-audit https://example.org/repo' /opt/etc/opkg/keenutils-audit.conf
rm -f /opt/etc/opkg/keenutils-audit.conf

# Do not execute an unrelated script behind a symlink named nfqws-menu.
printf '#!/bin/sh\nprintf "FOREIGN MENU RAN\\n"\n' >/tmp/keenutils-foreign-menu
rm -f /opt/nfqws-menu.sh
ln -s /tmp/keenutils-foreign-menu /opt/nfqws-menu.sh
if launch_nfqws_menu </dev/null >/tmp/keenutils-menu-symlink.log 2>&1; then
    echo 'Executed foreign nfqws-menu symlink' >&2
    exit 1
fi
test -L /opt/nfqws-menu.sh
if grep -Fq 'FOREIGN MENU RAN' /tmp/keenutils-menu-symlink.log; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi
rm -f /opt/nfqws-menu.sh

echo 'Source catalog, symlink-safe feeds and nfqws-menu delegation tests passed.'
