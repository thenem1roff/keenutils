#!/bin/sh
# CI-only: local mock Entware and synthetic PID/cmdline. Never on a router.
set -eu
mkdir -p /opt/bin /opt/etc/init.d /opt/var/log /opt/sbin
export PATH=/opt/bin:/usr/bin:/bin
cat >/opt/bin/opkg <<'MOCK'
#!/bin/sh
[ "$1" = list-installed ] && printf '%s - mock\n' "$2"
MOCK
cat >/opt/bin/pgrep <<'MOCK'
#!/bin/sh
[ "$1" = -x ] && [ "$2" = torrserver ] || exit 2
cat /tmp/keenutils-wd-pid
MOCK
cat >/opt/bin/curl <<'MOCK'
#!/bin/sh
printf '%s\n' "$*" >> /tmp/keenutils-wd-http
cat /tmp/keenutils-wd-code
test "$(cat /tmp/keenutils-wd-code)" != 000
MOCK
cat >/opt/etc/init.d/S10cron <<'MOCK'
#!/bin/sh
case "$1" in
    check|status) test -f /tmp/keenutils-wd-cron-running ;;
    start|restart)
        printf '%s\n' "$1" >> /tmp/keenutils-wd-cron-trace
        if [ -f /tmp/keenutils-wd-cron-fail ]; then
            rm -f /tmp/keenutils-wd-cron-running
            exit 1
        fi
        touch /tmp/keenutils-wd-cron-running ;;
    stop) rm -f /tmp/keenutils-wd-cron-running ;;
    *) exit 2 ;;
esac
MOCK
cat >/opt/etc/init.d/S90torrserver <<'MOCK'
#!/bin/sh
printf '%s\n' "$*" >>/tmp/keenutils-wd-torr-actions
exit 1
MOCK
chmod 755 /opt/bin/opkg /opt/bin/pgrep /opt/bin/curl /opt/etc/init.d/S10cron /opt/etc/init.d/S90torrserver
cp tests/fixtures/watchdog-v2.sh /opt/bin/torr_watchdog.sh
chmod 755 /opt/bin/torr_watchdog.sh
printf '1 2 * * * root echo keep\n* * * * * root /opt/bin/torr_watchdog.sh\n* * * * * root sleep 30 && /opt/bin/torr_watchdog.sh\n' >/opt/etc/crontab
cp /opt/etc/crontab /tmp/keenutils-wd-original-cron
: >/tmp/keenutils-wd-cron-trace
: >/tmp/keenutils-wd-torr-actions
# Old v2 with stopped Cron must migrate and start Cron; keep other entries.
sh ./torr_watchdog >/tmp/keenutils-wd-install.log
grep -Fq 'Cron остановлен' /tmp/keenutils-wd-install.log
grep -Fxq 'start' /tmp/keenutils-wd-cron-trace
test -f /tmp/keenutils-wd-cron-running
grep -Fqx '# KeenUtils TorrServer watchdog v3' /opt/bin/torr_watchdog.sh
cmp /tmp/keenutils-wd-original-cron /opt/etc/crontab
cp /opt/bin/torr_watchdog.sh /tmp/keenutils-wd-v3
# Running Cron, exact v3, complete entries: no changes or calls.
: >/tmp/keenutils-wd-cron-trace
sh ./torr_watchdog | grep -q 'уже установлен'
test ! -s /tmp/keenutils-wd-cron-trace
cmp /tmp/keenutils-wd-v3 /opt/bin/torr_watchdog.sh
# Correct v3 but stopped Cron: repair despite complete file/entries.
rm -f /tmp/keenutils-wd-cron-running
sh ./torr_watchdog >/tmp/keenutils-wd-cron-repair.log
grep -Fxq start /tmp/keenutils-wd-cron-trace
test -f /tmp/keenutils-wd-cron-running
cmp /tmp/keenutils-wd-v3 /opt/bin/torr_watchdog.sh
# A failing restart must leave exact old bytes and old schedule.
cp tests/fixtures/watchdog-v2.sh /opt/bin/torr_watchdog.sh
printf '* * * * * root /opt/bin/torr_watchdog.sh' >/opt/etc/crontab
cp /opt/etc/crontab /tmp/keenutils-wd-before-failure
touch /tmp/keenutils-wd-cron-fail
if sh ./torr_watchdog >/tmp/keenutils-wd-fail.log 2>&1; then
    echo 'Failed Cron was accepted' >&2; exit 1
fi
grep -Fq 'Прежние Cron и watchdog восстановлены' /tmp/keenutils-wd-fail.log
cmp /opt/etc/crontab /tmp/keenutils-wd-before-failure
cmp /opt/bin/torr_watchdog.sh tests/fixtures/watchdog-v2.sh
rm -f /tmp/keenutils-wd-cron-fail
sh ./torr_watchdog >/tmp/keenutils-wd-recovered.log
test "$(grep -Fxc '* * * * * root /opt/bin/torr_watchdog.sh' /opt/etc/crontab)" -eq 1
test "$(grep -Fxc '* * * * * root sleep 30 && /opt/bin/torr_watchdog.sh' /opt/etc/crontab)" -eq 1
# Foreign file with same name AND familiar marker rejected by installer.
printf '\n# custom change\n' >>/opt/bin/torr_watchdog.sh
cp /opt/bin/torr_watchdog.sh /tmp/keenutils-wd-foreign
cp /opt/etc/crontab /tmp/keenutils-wd-before-foreign
if sh ./torr_watchdog >/tmp/keenutils-wd-foreign.log 2>&1; then
    echo 'Foreign watchdog accepted' >&2; exit 1
fi
cmp /opt/bin/torr_watchdog.sh /tmp/keenutils-wd-foreign
cmp /opt/etc/crontab /tmp/keenutils-wd-before-foreign

# Work with the real v3 generated runtime, not a separately implemented probe.
cp /tmp/keenutils-wd-v3 /opt/bin/torr_watchdog.sh
chmod 755 /opt/bin/torr_watchdog.sh
# Test helpers must remain byte-identical across standalone scripts.
for source in install torrserver torr_watchdog; do
    awk '/^# BEGIN TORRSERVER LOCAL HEALTH/{copy=1} copy{print} /^# END TORRSERVER LOCAL HEALTH/{copy=0}' "$source" >/tmp/keenutils-wd-health-"$source"
done
cmp /tmp/keenutils-wd-health-install /tmp/keenutils-wd-health-torrserver
cmp /tmp/keenutils-wd-health-install /tmp/keenutils-wd-health-torr_watchdog
. /tmp/keenutils-wd-health-install
mock_pid=''
trap '[ -z "$mock_pid" ] || kill "$mock_pid" 2>/dev/null || :; rm -f /opt/bin/pgrep /opt/bin/curl' EXIT
spawn_mock() {
    if [ -n "$mock_pid" ]; then kill "$mock_pid" 2>/dev/null || :; wait "$mock_pid" 2>/dev/null || :; fi
    python3 -c 'import time; time.sleep(120)' "$@" &
    mock_pid=$!
    printf '%s\n' "$mock_pid" >/tmp/keenutils-wd-pid
    # Ensure exec has installed the intended args before probing.
    sleep 1
}
run_probe() {
    code=$1; expected=$2
    printf '%s' "$code" >/tmp/keenutils-wd-code
    : >/tmp/keenutils-wd-http
    rc=0; torr_health || rc=$?
    [ "$rc" -eq "$expected" ] || { echo "unexpected health $rc for $code (expected $expected)" >&2; exit 1; }
}
spawn_mock --port 18090
run_probe 200 0
grep -Fq 'http://127.0.0.1:18090/echo' /tmp/keenutils-wd-http
run_probe 401 0
run_probe 000 1
# Unknown external/nonstandard redirect is not a hang; never follow.
run_probe '307 https://example.invalid/echo' 2
sh /opt/bin/torr_watchdog.sh
test ! -s /tmp/keenutils-wd-torr-actions
kill -0 "$mock_pid"
spawn_mock --ssl --sslport=18443 --force-https
run_probe 200 0
grep -Fq 'https://127.0.0.1:18443/echo' /tmp/keenutils-wd-http
run_probe 401 0
run_probe 000 2
spawn_mock --ssl --port=18090 --sslport=18443
run_probe '307 https://127.0.0.1:18443/echo' 0
sh /opt/bin/torr_watchdog.sh
test ! -s /tmp/keenutils-wd-torr-actions
kill -0 "$mock_pid"
spawn_mock --ssl --sslport=443
run_probe '307 https://127.0.0.1/echo' 0
spawn_mock --ssl --https-only --sslport=18443
run_probe 200 0
grep -Fq 'https://127.0.0.1:18443/echo' /tmp/keenutils-wd-http
spawn_mock --ip 192.0.2.1
run_probe 000 2
spawn_mock --port 99999
run_probe 000 2
# A maintenance lock prevents any watchdog action even with failed API.
mkdir /tmp/torr_watchdog.lock
printf '%s\n' "$$" >/tmp/torr_watchdog.lock/pid
: >/tmp/keenutils-wd-http
sh /opt/bin/torr_watchdog.sh
test ! -s /tmp/keenutils-wd-http
rm /tmp/torr_watchdog.lock/pid
rmdir /tmp/torr_watchdog.lock
echo 'Watchdog: v2 migration, exact ownership, Cron repair/rollback, local ports/TLS/redirects and lock passed.'
