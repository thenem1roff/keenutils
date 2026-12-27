#!/bin/sh
# KeenUtils TorrServer watchdog v2

LOG_FILE="/opt/var/log/torr_watchdog.log"
LOCK_DIR="/tmp/torr_watchdog.lock"
API_URL="http://127.0.0.1:8090/echo"

# Блокировка параллельных запусков.
if ! mkdir "$LOCK_DIR" 2>/dev/null; then
    sleep 1
    OLD_PID=$(cat "$LOCK_DIR/pid" 2>/dev/null)

    case "$OLD_PID" in
        ''|*[!0-9]*) ;;
        *)
            if kill -0 "$OLD_PID" 2>/dev/null; then
                exit 0
            fi
            ;;
    esac

    # Удаление блокировки аварийно завершённого watchdog.
    rm -f "$LOCK_DIR/pid"
    rmdir "$LOCK_DIR" 2>/dev/null || exit 0
    mkdir "$LOCK_DIR" 2>/dev/null || exit 0
fi

printf '%s\n' "$$" > "$LOCK_DIR/pid" || exit 1

cleanup() {
    rm -f "$LOCK_DIR/pid"
    rmdir "$LOCK_DIR" 2>/dev/null
}
trap cleanup 0
trap 'exit 1' 1 2 3 15

# Пишем в журнал только при сбоях и восстановлении.
log_message() {
    MESSAGE="$(date '+%Y-%m-%d %H:%M:%S') - $1"
    printf '%s\n' "$MESSAGE" >> "$LOG_FILE"
    if command -v logger >/dev/null 2>&1; then
        logger -t torr_watchdog "$1" 2>/dev/null || :
    fi
    sync

    # Обрезаем журнал, только если он превысил 512 КиБ.
    SIZE=$(wc -c < "$LOG_FILE" 2>/dev/null)
    if [ "${SIZE:-0}" -gt 524288 ]; then
        tail -n 500 "$LOG_FILE" > "$LOG_FILE.tmp.$$" &&
            mv -f "$LOG_FILE.tmp.$$" "$LOG_FILE"
    fi
}

check_api() {
    curl -s -o /dev/null -w '%{http_code}' \
        --connect-timeout 5 --max-time 5 "$API_URL"
}

start_server() {
    INIT_SCRIPT=$(ls /opt/etc/init.d/S*torrserver* 2>/dev/null | head -n 1)

    if [ -z "$INIT_SCRIPT" ] || [ ! -x "$INIT_SCRIPT" ]; then
        log_message "ОШИБКА: Скрипт запуска TorrServer не найден"
        return 1
    fi

    log_message "Попытка запуска TorrServer"

    # Подавляем цветной вывод init-скрипта (ANSI ESC), оставляем только наши сообщения.
    if ! "$INIT_SCRIPT" start >/dev/null 2>&1; then
        log_message "ОШИБКА: Команда запуска завершилась неудачно"
        return 1
    fi

    i=0
    while [ "$i" -lt 3 ]; do
        sleep 2
        CODE=$(check_api)
        if { [ "$CODE" = "200" ] || [ "$CODE" = "401" ]; } &&
            pgrep -x torrserver >/dev/null 2>&1; then
            log_message "УСПЕХ: TorrServer запущен, HTTP $CODE"
            return 0
        fi
        i=$((i + 1))
    done

    log_message "ОШИБКА: После запуска API не отвечает (HTTP $CODE)"
    return 1
}

PIDS=$(pgrep -x torrserver 2>/dev/null)

if [ -z "$PIDS" ]; then
    log_message "ПРЕДУПРЕЖДЕНИЕ: Процесс TorrServer отсутствует"
    start_server
    exit $?
fi

HTTP_CODE=$(check_api)
if [ "$HTTP_CODE" = "200" ] || [ "$HTTP_CODE" = "401" ]; then
    exit 0
fi

# Не убиваем процесс из-за одиночного кратковременного сбоя API.
sleep 2
HTTP_RETRY=$(check_api)
if [ "$HTTP_RETRY" = "200" ] || [ "$HTTP_RETRY" = "401" ]; then
    exit 0
fi

STATES=""
for PID in $PIDS; do
    STATE=$(awk '{print $3}' "/proc/$PID/stat" 2>/dev/null)
    STATES="$STATES PID=$PID:${STATE:-?}"
done

log_message "ОШИБКА: API не отвечает (HTTP $HTTP_CODE/$HTTP_RETRY).$STATES"

# Прежний способ восстановления при зависании TorrServer.
killall -9 torrserver 2>/dev/null || :
sleep 1

REMAINING=$(pgrep -x torrserver 2>/dev/null)
if [ -n "$REMAINING" ]; then
    log_message "ОШИБКА: После killall процессы остались: $REMAINING"
    exit 1
fi

start_server
