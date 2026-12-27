#!/bin/sh
# CI-only integration test with fake Entware service, process, GitHub and API.
# Must not be run on an actual router.
set -eu
mkdir -p /opt/bin /opt/sbin /opt/etc/init.d

cat >/opt/bin/opkg <<'MOCK_OPKG'
#!/bin/sh
case "$1" in
    list-installed) printf '%s - test\n' "$2" ;;
    *) echo "Unexpected opkg action: $*" >&2; exit 90 ;;
esac
MOCK_OPKG
# Simulate an Entware jq build without ONIGURUMA. This wrapper refuses
# jq regex functions, while all supported JSON operations still work.
cat >/opt/bin/jq <<'MOCK_NO_ONIGURUMA_JQ'
#!/bin/sh
case "$*" in
    *'test('*|*'match('*|*'sub('*)
        echo 'jq: compiled without ONIGURUMA regex library' >&2
        exit 3 ;;
esac
exec /usr/bin/jq "$@"
MOCK_NO_ONIGURUMA_JQ
chmod 755 /opt/bin/jq
cat >/opt/bin/uname <<'MOCK_UNAME'
#!/bin/sh
[ "$1" = '-m' ] && { echo aarch64; exit 0; }
exec /usr/bin/uname "$@"
MOCK_UNAME
cat >/opt/bin/date <<'MOCK_DATE'
#!/bin/sh
[ "$1" = '+%S' ] && {
    if [ -f /tmp/keenutils-ts-invalid-clock ]; then echo invalid; exit 0; fi
    echo 03
    exit 0
}
exec /usr/bin/date "$@"
MOCK_DATE
cat >/opt/bin/sleep <<'MOCK_SLEEP'
#!/bin/sh
exit 0
MOCK_SLEEP
cat >/opt/bin/pgrep <<'MOCK_PGREP'
#!/bin/sh
[ "$1" = '-x' ] && [ "$2" = torrserver ] || exit 2
test -f /tmp/keenutils-ts-running && cat /tmp/keenutils-ts-test-pid
MOCK_PGREP
cat >/opt/bin/curl <<'MOCK_CURL'
#!/bin/sh
case "$*" in
    *api.github.com/repos/YouROK/TorrServer/releases?per_page=30*)
        # The updater writes API responses to a file so retries cannot
        # concatenate partial JSON responses on stdout.
        dest=''
        while [ "$#" -gt 0 ]; do
            case "$1" in
                -o) shift; dest="$1" ;;
            esac
            shift
        done
        [ -n "$dest" ] || { echo 'Missing API output file' >&2; exit 2; }
        exec 1>"$dest"
        if [ -f /tmp/keenutils-ts-github-fail ]; then
            printf 'partial JSON from timed-out API response\n'
            exit 28
        fi
        # The first release is the explicitly unfinished Silo rewrite.
        # The updater must select the newest production MatriX release.
        stable=$(cat /tmp/keenutils-ts-latest)
        digest=$(printf '#!/bin/sh\necho "github version %s"\n' "$stable" |
            sha256sum | awk '{print $1}')
        case "$stable" in
            MatriX.147.2|MatriX.150|MatriX.151)
                printf '[\n  {\n    "tag_name": "Silo.2"\n  },\n  {\n    "tag_name": "%s",\n    "assets": [\n      {"name": "TorrServer-linux-arm64", "digest": "sha256:%s"}\n    ]\n  }\n]\n' "$stable" "$digest" ;;
            none)
                printf '[\n  {\n    "tag_name": "Silo.2"\n  }\n]\n' ;;
            *) exit 2 ;;
        esac ;;
    *releases/download/*/TorrServer-linux-arm64*)
        # Keep the original arguments to ensure curl resume is enabled.
        args="$*"
        dest=''
        tag=''
        while [ "$#" -gt 0 ]; do
            case "$1" in
                -o) shift; dest="$1" ;;
                */releases/download/*/TorrServer-linux-arm64)
                    tag=${1%/TorrServer-linux-arm64}
                    tag=${tag##*/} ;;
            esac
            shift
        done
        [ -n "$dest" ] && [ -n "$tag" ] || exit 2
        case "$args" in
            *--continue-at\ -*) : ;;
            *) echo 'Missing curl resume option' >&2; exit 90 ;;
        esac
        if [ -f /tmp/keenutils-ts-partial-once ]; then
            if [ -f /tmp/keenutils-ts-transfer-started ]; then
                [ "$(cat "$dest")" = '#!/bin/sh' ] ||
                    { echo 'Partial binary was not retained for resume' >&2; exit 91; }
                printf '\necho "github version %s"\n' "$tag" >>"$dest"
                rm -f /tmp/keenutils-ts-partial-once /tmp/keenutils-ts-transfer-started
            else
                printf '#!/bin/sh' >"$dest"
                touch /tmp/keenutils-ts-transfer-started
                exit 28
            fi
        else
            printf '#!/bin/sh\necho "github version %s"\n' "$tag" >"$dest"
        fi
        if [ -f /tmp/keenutils-ts-corrupt-digest ]; then
            # Even querying --version would execute this side effect.
            printf '\ntouch /tmp/keenutils-ts-tampered-executed\n' >> "$dest"
        fi
        ;;
    *127.0.0.1:8090/echo*)
        mode=$(cat /tmp/keenutils-ts-mode)
        if [ -f /tmp/keenutils-ts-running ]; then
            case "$mode" in
                fail_api) printf '000' ;;
                auth_api) printf '401' ;;
                *) printf '200' ;;
            esac
        else
            printf '000'
        fi ;;
    *) echo "Unexpected curl: $*" >&2; exit 2 ;;
esac
MOCK_CURL
cat >/opt/etc/init.d/S90torrserver <<'MOCK_SERVICE'
#!/bin/sh
mode=$(cat /tmp/keenutils-ts-mode)
case "$1" in
    stop)
        if [ ! -f /tmp/keenutils-ts-running ]; then
            echo 'Checking torrserver... dead.'
            exit 1
        fi
        case "$mode" in
            stuck_stop)
                echo 'Checking torrserver... alive.'
                exit 1 ;;
            *)
                rm -f /tmp/keenutils-ts-running
                case "$mode" in
                    interrupt_stop) kill -TERM "$PPID" ;;
                    interrupt_int_stop) kill -INT "$PPID" ;;
                    interrupt_hup_stop) kill -HUP "$PPID" ;;
                esac
                echo 'Checking torrserver... dead.'
                # Some init scripts report failure despite successfully stopping.
                [ "$mode" = false_stop ] && exit 1
                exit 0 ;;
        esac ;;
    start)
        if [ "$mode" = fail_new_start ] &&
           /opt/sbin/torrserver --version | grep -q 'MatriX.147.2'; then
            echo 'Failed to start new TorrServer' >&2
            exit 1
        fi
        touch /tmp/keenutils-ts-running
        if /opt/sbin/torrserver --version | grep -q 'MatriX.147.2'; then
            case "$mode" in
                interrupt_start) kill -TERM "$PPID" ;;
                interrupt_int_start) kill -INT "$PPID" ;;
            esac
        fi
        exit 0 ;;
    *) exit 2 ;;
esac
MOCK_SERVICE
chmod 755 /opt/bin/opkg /opt/bin/uname /opt/bin/date /opt/bin/sleep \
    /opt/bin/pgrep /opt/bin/curl /opt/etc/init.d/S90torrserver

cleanup() {
    rm -f /opt/bin/uname /opt/bin/date /opt/bin/sleep /opt/bin/pgrep \
        /opt/bin/jq /opt/bin/curl /opt/sbin/torrserver /opt/sbin/torrserver.backup \
        /opt/etc/init.d/S90torrserver /tmp/keenutils-ts-running \
        /tmp/keenutils-ts-mode /tmp/keenutils-ts-latest \
        /tmp/keenutils-ts-github-fail \
        /tmp/keenutils-ts-partial-once /tmp/keenutils-ts-transfer-started \
        /tmp/keenutils-ts-corrupt-digest /tmp/keenutils-ts-invalid-clock \
        /tmp/keenutils-ts-tampered-executed /tmp/keenutils-ts-test-pid
}
trap cleanup EXIT

reset_binary() {
    tag=${1:-MatriX.141}
    printf '#!/bin/sh\necho "github version %s"\n' "$tag" >/opt/sbin/torrserver
    chmod 755 /opt/sbin/torrserver
    rm -f /tmp/keenutils-ts-running
}
printf '%s\n' "$$" >/tmp/keenutils-ts-test-pid
printf 'MatriX.147.2\n' >/tmp/keenutils-ts-latest

# Clean install: service was never started. An unsuccessful init stop must
# not abort the updater, and the new version must start successfully.
reset_binary
echo normal >/tmp/keenutils-ts-mode
sh ./torrserver >/tmp/keenutils-ts-dead.log 2>&1
grep -Fq 'уже остановлен' /tmp/keenutils-ts-dead.log
grep -Fq 'TorrServer успешно обновлён!' /tmp/keenutils-ts-dead.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.147.2'
[ -f /tmp/keenutils-ts-running ]
/opt/sbin/torrserver.backup --version | grep -Fq 'MatriX.141'

# Service is active, but init stop returns failure AFTER the process exits.
reset_binary
touch /tmp/keenutils-ts-running
echo false_stop >/tmp/keenutils-ts-mode
sh ./torrserver >/tmp/keenutils-ts-false-stop.log 2>&1
grep -Fq 'вернул ошибку остановки' /tmp/keenutils-ts-false-stop.log
grep -Fq 'TorrServer успешно обновлён!' /tmp/keenutils-ts-false-stop.log

# A stuck process must block replacement: preserve the original executable.
reset_binary
touch /tmp/keenutils-ts-running
echo stuck_stop >/tmp/keenutils-ts-mode
if sh ./torrserver >/tmp/keenutils-ts-stuck.log 2>&1; then
    echo 'Unsafe replacement occurred while process was running' >&2
    exit 1
fi
grep -Fq 'Бинарник НЕ заменён' /tmp/keenutils-ts-stuck.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.141'
[ -f /tmp/keenutils-ts-running ]

# An interrupted large download must resume from existing bytes, not
# discard them and begin again.
reset_binary
touch /tmp/keenutils-ts-running
echo normal >/tmp/keenutils-ts-mode
touch /tmp/keenutils-ts-partial-once
sh ./torrserver >/tmp/keenutils-ts-resume.log 2>&1
grep -Fq 'Повторная попытка с продолжением загрузки' /tmp/keenutils-ts-resume.log
grep -Fq 'TorrServer успешно обновлён!' /tmp/keenutils-ts-resume.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.147.2'
[ ! -f /tmp/keenutils-ts-transfer-started ]

# New binary replacement succeeds, but start fails. Restore original
# atomically and bring the originally running service back up.
reset_binary
touch /tmp/keenutils-ts-running
echo fail_new_start >/tmp/keenutils-ts-mode
if sh ./torrserver >/tmp/keenutils-ts-startfail.log 2>&1; then
    echo 'Failed start incorrectly reported success' >&2
    exit 1
fi
grep -Fq 'Восстановление предыдущего состояния' /tmp/keenutils-ts-startfail.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.141'
[ -f /tmp/keenutils-ts-running ]

# GitHub returns an incomplete response and fails. The updater must not
# parse partial JSON or touch the installed binary.
reset_binary MatriX.141
touch /tmp/keenutils-ts-running
touch /tmp/keenutils-ts-github-fail
if sh ./torrserver >/tmp/keenutils-ts-github-fail.log 2>&1; then
    echo 'Partial GitHub API response incorrectly accepted' >&2
    exit 1
fi
grep -Fq 'GitHub API недоступен' /tmp/keenutils-ts-github-fail.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.141'
[ -f /tmp/keenutils-ts-running ]
rm -f /tmp/keenutils-ts-github-fail

# API remains unavailable: restore the original version and its running state.
reset_binary
touch /tmp/keenutils-ts-running
echo fail_api >/tmp/keenutils-ts-mode
if sh ./torrserver >/tmp/keenutils-ts-api-fail.log 2>&1; then
    echo 'Unresponsive API incorrectly reported success' >&2
    exit 1
fi
grep -Fq 'Обновление отменено' /tmp/keenutils-ts-api-fail.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.141'
[ -f /tmp/keenutils-ts-running ]

# On an authenticated instance, HTTP 401 from loopback proves it is alive.
reset_binary
echo auth_api >/tmp/keenutils-ts-mode
sh ./torrserver >/tmp/keenutils-ts-auth.log 2>&1
grep -Fq 'API: HTTP 401' /tmp/keenutils-ts-auth.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.147.2'


# Silo is published as "latest", but it is an unfinished rewrite and must
# not replace an installed, working MatriX server.
reset_binary MatriX.150
printf 'MatriX.150\n' >/tmp/keenutils-ts-latest
echo normal >/tmp/keenutils-ts-mode
sh ./torrserver >/tmp/keenutils-ts-silo-skip.log 2>&1
grep -Fq 'Доступна:    MatriX.150' /tmp/keenutils-ts-silo-skip.log
grep -Fq 'TorrServer уже обновлён.' /tmp/keenutils-ts-silo-skip.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.150'

# User case: the latest MatriX.151 is already installed. Even jq builds
# without ONIGURUMA must report this as current, without downloading.
reset_binary MatriX.151
touch /tmp/keenutils-ts-running
printf 'MatriX.151\n' >/tmp/keenutils-ts-latest
sh ./torrserver >/tmp/keenutils-ts-151-current.log 2>&1
grep -Fq 'Установлена: MatriX.151' /tmp/keenutils-ts-151-current.log
grep -Fq 'Доступна:    MatriX.151' /tmp/keenutils-ts-151-current.log
grep -Fq 'TorrServer уже обновлён.' /tmp/keenutils-ts-151-current.log
test -f /tmp/keenutils-ts-running

# A previous release also upgrades to MatriX.151 using its matching SHA-256.
reset_binary MatriX.150
touch /tmp/keenutils-ts-running
sh ./torrserver >/tmp/keenutils-ts-151-update.log 2>&1
grep -Fq 'MatriX.150 -> MatriX.151' /tmp/keenutils-ts-151-update.log
grep -Fq 'SHA-256' /tmp/keenutils-ts-151-update.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.151'
test -f /tmp/keenutils-ts-running

# MatriX.150 is newer than the available working MatriX.147.2.
reset_binary MatriX.150
printf 'MatriX.147.2\n' >/tmp/keenutils-ts-latest
sh ./torrserver >/tmp/keenutils-ts-no-downgrade.log 2>&1
grep -Fq 'Установленная версия не старее релиза.' /tmp/keenutils-ts-no-downgrade.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.150'

# Do not modify an already installed experimental Silo version.
reset_binary Silo.2
if sh ./torrserver >/tmp/keenutils-ts-block-silo.log 2>&1; then
    echo 'Updater accepted unsupported installed Silo release' >&2
    exit 1
fi
grep -Fq 'Автоматическое обновление разрешено только для рабочей MatriX' /tmp/keenutils-ts-block-silo.log
/opt/sbin/torrserver --version | grep -Fq 'Silo.2'

# If no MatriX release can be found, fail safely before touching binaries.
reset_binary MatriX.141
printf 'none\n' >/tmp/keenutils-ts-latest
if sh ./torrserver >/tmp/keenutils-ts-no-stable.log 2>&1; then
    echo 'Updater accepted experimental-only release list' >&2
    exit 1
fi
grep -Fq 'Не найден проверенный релиз MatriX' /tmp/keenutils-ts-no-stable.log
/opt/sbin/torrserver --version | grep -Fq 'MatriX.141'

# A broken clock must never leave the updater spinning indefinitely,
# and must never stop/replace the running server.
reset_binary MatriX.141
touch /tmp/keenutils-ts-running
printf 'MatriX.147.2\n' >/tmp/keenutils-ts-latest
echo normal >/tmp/keenutils-ts-mode
touch /tmp/keenutils-ts-invalid-clock
if sh ./torrserver >/tmp/keenutils-ts-clock-fail.log 2>&1; then
    echo 'Updater accepted an invalid router clock' >&2; exit 1
fi
grep -Fq 'Системное время некорректно' /tmp/keenutils-ts-clock-fail.log
/opt/sbin/torrserver --version | grep -Fq MatriX.141
test -f /tmp/keenutils-ts-running
rm -f /tmp/keenutils-ts-invalid-clock

# A downloaded executable may report the correct version but have
# unexpected bytes. Reject before stopping or replacing the existing daemon.
reset_binary MatriX.141
touch /tmp/keenutils-ts-running
echo normal >/tmp/keenutils-ts-mode
printf 'MatriX.147.2\n' >/tmp/keenutils-ts-latest
rm -f /tmp/keenutils-ts-tampered-executed
touch /tmp/keenutils-ts-corrupt-digest
if sh ./torrserver >/tmp/keenutils-ts-bad-hash.log 2>&1; then
    echo 'Tampered TorrServer passed official SHA-256 verification' >&2
    exit 1
fi
grep -Fq 'Контрольная сумма' /tmp/keenutils-ts-bad-hash.log
test ! -e /tmp/keenutils-ts-tampered-executed
/opt/sbin/torrserver --version | grep -Fq MatriX.141
test -f /tmp/keenutils-ts-running
rm -f /tmp/keenutils-ts-corrupt-digest

# Recover upon TERM after stopping old service, and during new start.
for interrupt in interrupt_stop interrupt_start interrupt_int_stop interrupt_int_start interrupt_hup_stop; do
    reset_binary MatriX.141
    touch /tmp/keenutils-ts-running
    printf 'MatriX.147.2\n' >/tmp/keenutils-ts-latest
    echo "$interrupt" >/tmp/keenutils-ts-mode
    rc=0
    sh ./torrserver >/tmp/keenutils-ts-interrupted.log 2>&1 || rc=$?
    case "$interrupt" in
        interrupt_int_*) [ "$rc" -eq 130 ] ;;
        interrupt_hup_*) [ "$rc" -eq 129 ] ;;
        *) [ "$rc" -eq 143 ] ;;
    esac
    test -f /tmp/keenutils-ts-running
    /opt/sbin/torrserver --version | grep -Fq 'MatriX.141'
    test ! -e /tmp/torr_watchdog.lock
done
reset_binary MatriX.141
echo interrupt_start >/tmp/keenutils-ts-mode
rc=0
sh ./torrserver >/tmp/keenutils-ts-interrupted-stopped.log 2>&1 || rc=$?
[ "$rc" -eq 143 ]
test ! -f /tmp/keenutils-ts-running
/opt/sbin/torrserver --version | grep -Fq 'MatriX.141'
test ! -e /tmp/torr_watchdog.lock
echo 'TorrServer updater: SHA-256, rollback, API, auth, clock and MatriX tests passed.'
