#!/bin/sh
# Verify empty Enter behaves like 0 in every KeenUtils menu.
set -eu
mkdir -p /opt/bin /opt/etc
cat >/opt/bin/opkg <<'MOCK_OPKG'
#!/bin/sh
case "$1" in
    list-installed)
        for p in nfqws2-keenetic nfqws-keenetic-web; do
            if [ "$#" -eq 1 ] || [ "$2" = "$p" ]; then
                printf '%s - test\n' "$p"
            fi
        done ;;
    *) echo 'Unexpected opkg action' >&2; exit 70 ;;
esac
MOCK_OPKG
chmod 755 /opt/bin/opkg
# Ensure number 88/99 is visible, Enter in main exits (no pause).
printf '\n' | script -q -c 'sh ./install' /dev/null >/tmp/keenutils-main-enter.log
grep -Fq ' 88. Удаление программ' /tmp/keenutils-main-enter.log
grep -Fq ' 99. Обновить KeenUtils' /tmp/keenutils-main-enter.log
grep -Fq 'Выход.' /tmp/keenutils-main-enter.log

# Menu TorrServer: Enter returns to main, then another Enter exits.
printf '8\n\n\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-torr-enter.log
grep -Fq 'TorrServer | Управление' /tmp/keenutils-torr-enter.log
grep -Fq 'Выход.' /tmp/keenutils-torr-enter.log
if grep -Fq 'Неизвестный пункт' /tmp/keenutils-torr-enter.log; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi

# Menu 88: Enter returns to main, then another Enter exits.
printf '88\n\n\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-remove-enter.log
grep -Fq 'Удаление программ' /tmp/keenutils-remove-enter.log
grep -Fq 'Выход.' /tmp/keenutils-remove-enter.log
if grep -Fq 'Неизвестный пункт' /tmp/keenutils-remove-enter.log; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi

# Detail menu and linked-program menu: Enter back at each level.
# Linked-program operation also has a "press Enter to return" pause;
# that pause is not a menu selection and remains unchanged.
printf '88\n1\n3\n\n\n\n\n\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-linked-enter.log
grep -Fq 'nfqws2 | Удаление' /tmp/keenutils-linked-enter.log
grep -Fq 'Связанные программы' /tmp/keenutils-linked-enter.log
grep -Fq 'Выход.' /tmp/keenutils-linked-enter.log
if grep -Fq 'Неизвестный пункт' /tmp/keenutils-linked-enter.log; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi

# Menu 77: Enter aborts selection and returns to main without installation.
printf '77\n\n\n00\n' |
    script -q -c 'sh ./install' /dev/null >/tmp/keenutils-auto-enter.log
grep -Fq ' 77. Автоустановка программ' /tmp/keenutils-auto-enter.log
grep -Fq 'Автоустановка отменена.' /tmp/keenutils-auto-enter.log
grep -Fq 'Выход.' /tmp/keenutils-auto-enter.log

# Extract real dispatcher and batch queue into a safe mock-only shell.
awk '
    /^# One dispatcher shared by manual installation/ {copy=1}
    /^# Compact status header/ {copy=0}
    copy {print}
' install >/tmp/keenutils-auto-functions.sh
. /tmp/keenutils-auto-functions.sh

say() { printf '%s\n' "$*"; }
err() { printf 'ОШИБКА: %s\n' "$*" >&2; }
AUTO_TEST_LOG=/tmp/keenutils-auto-call-log
AUTO_TEST_STATE=/tmp/keenutils-auto-state
: >"$AUTO_TEST_STATE"
AUTO_FAIL_ITEM=''
AUTO_SKIP_ITEM=''
AUTO_MISSING_ITEM=''
AUTO_CONFLICT_PACKAGE=''
clean_up() { :; }
pkg_installed() { [ "$1" = "$AUTO_CONFLICT_PACKAGE" ]; }
auto_program_present() { grep -Fxq "$1" "$AUTO_TEST_STATE"; }
record_action() {
    printf '%s\n' "$1" >> "$AUTO_TEST_LOG"
    [ "$AUTO_SKIP_ITEM" != "$1" ] || return 2
    [ "$AUTO_FAIL_ITEM" != "$1" ] || return 1
    [ "$AUTO_MISSING_ITEM" != "$1" ] || return 0
    printf '%s\n' "$1" >>"$AUTO_TEST_STATE"
}
install_nfqws() { record_action 1; }
install_nfqws2() { record_action 2; }
install_nfqws_web() { record_action 3; }
launch_nfqws_menu() { record_action 4; }
install_keenkit() { record_action 5; }
install_hydra() { record_action 6; }
install_awg() { record_action 7; }
install_torrserver_wizard() { record_action 8; }
install_flashkeen() { record_action 9; }

# The exact user-requested sequence, in order and without interstep pauses.
: > "$AUTO_TEST_LOG"
printf '2 3 4 7 8\n' | auto_install_programs >/tmp/keenutils-auto-order.log
printf '2\n3\n4\n7\n8\n' >/tmp/keenutils-auto-expected
cmp "$AUTO_TEST_LOG" /tmp/keenutils-auto-expected
grep -Fq 'Очередь завершена без обнаруженных ошибок.' /tmp/keenutils-auto-order.log
grep -Fq '[5/5] TorrServer' /tmp/keenutils-auto-order.log
if grep -Fq 'Нажмите Enter' /tmp/keenutils-auto-order.log; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi

# All nine selections are reachable, but conflicting nfqws variants
# must not be selected in the same queue.
: > "$AUTO_TEST_LOG"
printf '1 3 4 5 6 7 8 9\n' | auto_install_programs >/tmp/keenutils-auto-all.log
printf '2\n' | auto_install_programs >>/tmp/keenutils-auto-all.log
printf '1\n3\n4\n5\n6\n7\n8\n9\n2\n' >/tmp/keenutils-auto-expected
cmp "$AUTO_TEST_LOG" /tmp/keenutils-auto-expected

# Reject incompatible selections and installed opposite variants before any work.
: > "$AUTO_TEST_LOG"
if printf '4 1 2 7\n' | auto_install_programs >/tmp/keenutils-auto-conflict.log 2>&1; then
    echo 'Conflicting nfqws selections accepted' >&2; exit 1
fi
grep -Fq 'nfqws и nfqws2 конфликтуют' /tmp/keenutils-auto-conflict.log
test ! -s "$AUTO_TEST_LOG"
AUTO_CONFLICT_PACKAGE=nfqws-keenetic
if printf '4 2 7\n' | auto_install_programs >/tmp/keenutils-auto-installed-conflict.log 2>&1; then
    echo 'Installed conflicting nfqws ignored' >&2; exit 1
fi
test ! -s "$AUTO_TEST_LOG"
AUTO_CONFLICT_PACKAGE=''

# Preserve the first occurrence, ignore later duplicates.
: > "$AUTO_TEST_LOG"
printf '8 2 8 3 2\n' | auto_install_programs >/tmp/keenutils-auto-dedup.log
printf '8\n2\n3\n' >/tmp/keenutils-auto-expected
cmp "$AUTO_TEST_LOG" /tmp/keenutils-auto-expected
grep -Fq 'пропускаю дубль' /tmp/keenutils-auto-dedup.log

# Failed installation must not prevent launching the next program.
: > "$AUTO_TEST_LOG"
AUTO_FAIL_ITEM=3
if printf '2 3 7\n' | auto_install_programs >/tmp/keenutils-auto-fail.log 2>&1; then
    echo 'Queue ignored failed step' >&2
    exit 1
fi
printf '2\n3\n7\n' >/tmp/keenutils-auto-expected
cmp "$AUTO_TEST_LOG" /tmp/keenutils-auto-expected
grep -Fq 'Ошибки в пунктах: 3' /tmp/keenutils-auto-fail.log
AUTO_FAIL_ITEM=''

# Distinguish fresh, existing, cancellation, failure and false success.
: >"$AUTO_TEST_LOG"
printf '3\n' >"$AUTO_TEST_STATE"
AUTO_SKIP_ITEM=7
AUTO_FAIL_ITEM=8
AUTO_MISSING_ITEM=9
if printf '2 3 7 8 9\n' | auto_install_programs >/tmp/keenutils-auto-status.log 2>&1; then
    echo 'Queue ignored failure or absent application' >&2; exit 1
fi
grep -Fq '2. nfqws2: Установлен' /tmp/keenutils-auto-status.log
grep -Fq '3. nfqws-web: Уже установлен' /tmp/keenutils-auto-status.log
grep -Fq '7. AWG Manager: Пропущен (отмена)' /tmp/keenutils-auto-status.log
grep -Fq '8. TorrServer: Ошибка' /tmp/keenutils-auto-status.log
grep -Fq '9. Flashkeen: Ошибка' /tmp/keenutils-auto-status.log
grep -Fq 'Ошибки в пунктах: 8 9' /tmp/keenutils-auto-status.log
AUTO_SKIP_ITEM='' AUTO_FAIL_ITEM='' AUTO_MISSING_ITEM=''

# Reject the whole invalid selection before any action.
for bad in '2 99 3' '2 0 3' '1 2;echo unsafe' '4,7' '2 -e 3' '2 10' '2 ../x'; do
    : >"$AUTO_TEST_LOG"
    if printf '%s\n' "$bad" | auto_install_programs >/tmp/keenutils-auto-invalid.log 2>&1; then
        echo "Queue accepted invalid input: $bad" >&2
        exit 1
    fi
    [ ! -s "$AUTO_TEST_LOG" ]
done
: >"$AUTO_TEST_LOG"
printf '\n' | auto_install_programs >/tmp/keenutils-auto-cancel.log
[ ! -s "$AUTO_TEST_LOG" ]

# Manual menu number 8 still opens its 4-item submenu; queue item 8 runs
# its usual install wizard directly.
grep -Fq '8|08) torrserver_menu; continue ;;' install
grep -Fq '8) install_torrserver_wizard ;;' install
echo 'Auto-install: ordered queue, duplicates, validation, continued failures and shared functions OK.'

# Full menu integration: use the original installer functions, real
# prompts and a fake Entware tree, with all package/network writes mocked.
mockroot=$(mktemp -d)
trap 'rm -rf "$mockroot"' EXIT
export MOCK_ROOT="$mockroot"
mkdir -p "$mockroot/opt/bin" "$mockroot/opt/sbin" "$mockroot/opt/etc/init.d"
sed "s|/opt/|$mockroot/opt/|g" install >"$mockroot/install"
cp sources.conf "$mockroot/sources.conf"
printf 'ca-certificates\nwget-ssl\n' >"$mockroot/packages"
: >"$mockroot/operations"
cat >"$mockroot/opt/bin/opkg" <<'MOCK_BATCH_OPKG'
#!/bin/sh
set -eu
case "$1" in
    list-installed)
        while IFS= read -r pkg; do
            [ "$#" -eq 1 ] || [ "$2" = "$pkg" ] || continue
            printf '%s - test\n' "$pkg"
        done <"$MOCK_ROOT/packages" ;;
    update) : ;;
    install)
        printf 'install %s\n' "$2" >>"$MOCK_ROOT/operations"
        if [ "$2" = nfqws2-keenetic ] && [ -f "$MOCK_ROOT/fail-nfqws2" ]; then exit 1; fi
        case "$2" in
            nfqws2-keenetic)
                mkdir -p "$MOCK_ROOT/opt/etc/nfqws2"
                touch "$MOCK_ROOT/opt/etc/nfqws2/nfqws2.conf" ;;
            nfqws-keenetic-web)
                touch "$MOCK_ROOT/opt/etc/nfqws_web.conf" ;;
            awg-manager)
                mkdir -p "$MOCK_ROOT/opt/etc/awg-manager" ;;
            torrserver)
                printf '#!/bin/sh\nexit 0\n' >"$MOCK_ROOT/opt/sbin/torrserver"
                chmod 755 "$MOCK_ROOT/opt/sbin/torrserver"
                cat >"$MOCK_ROOT/opt/etc/init.d/S90torrserver" <<'MOCK_INIT'
#!/bin/sh
case "$1" in
    check|status) test -f "$MOCK_ROOT/torr-running" ;;
    start) touch "$MOCK_ROOT/torr-running" ;;
    *) exit 1 ;;
esac
MOCK_INIT
                chmod 755 "$MOCK_ROOT/opt/etc/init.d/S90torrserver" ;;
            *) exit 77 ;;
        esac
        printf '%s\n' "$2" >>"$MOCK_ROOT/packages" ;;
    *) exit 77 ;;
esac
MOCK_BATCH_OPKG
cat >"$mockroot/opt/bin/wget" <<'MOCK_BATCH_WGET'
#!/bin/sh
set -eu
[ "$1" = -q ] && [ "$2" = -O ] || exit 1
case "$4" in
    */sources.conf) cp "$MOCK_ROOT/sources.conf" "$3" ;;
    */nfqws-menu.sh)
        printf '#!/bin/sh\necho UNEXPECTED_MENU_OPEN\n' >"$3" ;;
    */awg-manager/*/scripts/install.sh)
        cat >"$3" <<'MOCK_AWG'
#!/bin/sh
printf 'UPSTREAM_INSTALLER_QUESTION [y/n]: '
IFS= read -r answer
[ "$answer" = y ] || exit 1
opkg install awg-manager
MOCK_AWG
        ;;
    */install-neo.sh)
        printf '#!/bin/sh\nexit 2\n' >"$3" ;;
    *) exit 1 ;;
esac
MOCK_BATCH_WGET
printf '#!/bin/sh\nexit 1\n' >"$mockroot/opt/bin/curl"
chmod 755 "$mockroot/opt/bin/opkg" "$mockroot/opt/bin/wget" "$mockroot/opt/bin/curl"
export KEENUTILS_DISABLE_UPDATE_CHECK=1

# Fresh 2 3 4 7 8: preserve both own and upstream prompts, run TorrServer
# wizard, skip optional actions, and return to main with a single pause.
printf '77\n2 3 4 7 8\n\n\n\ny\nn\nn\nn\n\n00\n' |
    script -q -c "sh '$mockroot/install'" /dev/null >"$mockroot/full.log"
printf 'install nfqws2-keenetic\ninstall nfqws-keenetic-web\ninstall awg-manager\ninstall torrserver\n' >"$mockroot/expected"
cmp "$mockroot/operations" "$mockroot/expected"
grep -Fq 'UPSTREAM_INSTALLER_QUESTION [y/n]' "$mockroot/full.log"
grep -Fq '2. nfqws2: Установлен' "$mockroot/full.log"
grep -Fq '3. nfqws-web: Установлен' "$mockroot/full.log"
grep -Fq '4. nfqws-menu: Установлен' "$mockroot/full.log"
grep -Fq '7. AWG Manager: Установлен' "$mockroot/full.log"
grep -Fq '8. TorrServer: Установлен' "$mockroot/full.log"
if grep -Fq 'UNEXPECTED_MENU_OPEN' "$mockroot/full.log"; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi
test "$(grep -Fc 'Нажмите Enter для возврата в меню' "$mockroot/full.log")" -eq 1
test "$(readlink "$mockroot/opt/bin/menu")" = "$mockroot/opt/nfqws-menu.sh"
test -f "$mockroot/torr-running"
grep -Fq 'Выход.' "$mockroot/full.log"

# Genuine rejection of a prerequisite question is skipped, not an error.
# A third-party exit code 2 is an error, not a user cancellation.
sed '/^awg-manager$/d' "$mockroot/packages" >"$mockroot/new-packages"
mv "$mockroot/new-packages" "$mockroot/packages"
printf '77\n7 6 4\nn\n\n\n\n00\n' |
    script -q -c "sh '$mockroot/install'" /dev/null >"$mockroot/mixed.log"
grep -Fq '7. AWG Manager: Пропущен (отмена)' "$mockroot/mixed.log"
grep -Fq 'Сторонний установщик завершился с кодом 2' "$mockroot/mixed.log"
grep -Fq '6. HydraRoute Neo: Ошибка' "$mockroot/mixed.log"
grep -Fq '4. nfqws-menu: Уже установлен' "$mockroot/mixed.log"

# Failed backend followed by web: the actual web installer must ask whether
# to continue without nfqws, and declining must be recognized as a skip.
sed '/^nfqws2-keenetic$/d; /^nfqws-keenetic-web$/d' "$mockroot/packages" >"$mockroot/new-packages"
mv "$mockroot/new-packages" "$mockroot/packages"
touch "$mockroot/fail-nfqws2"
: >"$mockroot/operations"
printf '77\n2 3 4\nn\n\n00\n' |
    script -q -c "sh '$mockroot/install'" /dev/null >"$mockroot/dependency.log"
grep -Fq 'Продолжить без nfqws? [Y/n]' "$mockroot/dependency.log"
grep -Fq '2. nfqws2: Ошибка' "$mockroot/dependency.log"
grep -Fq '3. nfqws-web: Пропущен (отмена)' "$mockroot/dependency.log"
grep -Fq '4. nfqws-menu: Уже установлен' "$mockroot/dependency.log"
grep -Fxq 'install nfqws2-keenetic' "$mockroot/operations"
if grep -Fq 'install nfqws-keenetic-web' "$mockroot/operations"; then echo "Unexpected match in negative assertion" >&2; exit 1; else negative_rc=$?; [ "$negative_rc" -eq 1 ] || exit "$negative_rc"; fi
if find /tmp -maxdepth 1 -name 'keenutils-run.*' -print | grep -q .; then
    echo 'Temporary installer directories leaked' >&2; exit 1
fi
echo 'Auto-install integration: full queue, original questions, dependency failure, cancellation, exit codes and cleanup OK.'


echo 'Enter-to-back navigation: main, TorrServer, removal, details and linked: OK'
