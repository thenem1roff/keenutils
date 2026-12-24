package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const version = "0.1.0-prototype"

type Config struct {
	Mode                                         Mode
	Path                                         string
	CacheMiB, PieceMiB, ChunkKiB                 int
	ProbeSeconds, ConfirmMinutes, RuntimeMinutes int
	MaxMbps, WriteBudgetGiB                      int
	DryRun, Yes, AllowIdleTorr, ShowVersion      bool
	CacheExplicit                                bool
}

func parseConfig(args []string) (Config, error) {
	var c Config
	var mode string
	fs := flag.NewFlagSet("torrbench", flag.ContinueOnError)
	fs.StringVar(&mode, "mode", "", "hdd или ssd (если не задано, появится меню)")
	fs.StringVar(&c.Path, "path", "", "корневая папка монтирования выбранного физического диска")
	fs.IntVar(&c.CacheMiB, "cache-mib", 1024, "объём моделируемого кэша, МиБ (64–2048)")
	fs.IntVar(&c.PieceMiB, "piece-mib", 2, "размер отдельного файла-куска, МиБ (1, 2, 4, 8)")
	fs.IntVar(&c.ChunkKiB, "chunk-kib", 256, "группа I/O, КиБ (64, 128, 256, 512, 1024)")
	fs.IntVar(&c.ProbeSeconds, "probe-seconds", 20, "длительность короткой пробы, секунды (10–60, кратно 10)")
	fs.IntVar(&c.ConfirmMinutes, "confirm-minutes", 2, "минимальная длительность финального теста, минуты (2–30)")
	fs.IntVar(&c.RuntimeMinutes, "runtime-minutes", 25, "общий максимальный срок работы, минуты (5–60)")
	fs.IntVar(&c.MaxMbps, "max-mbps", 0, "потолок потока, Мбит/с (0=640 для HDD, 1280 для SSD)")
	fs.IntVar(&c.WriteBudgetGiB, "write-budget-gib", 0, "лимит суммарной записи теста, ГиБ (0=32 HDD, 64 SSD; 4–128)")
	fs.BoolVar(&c.DryRun, "dry-run", false, "только план и проверка монтирования; без создания файлов")
	fs.BoolVar(&c.Yes, "yes", false, "явное подтверждение указанного теста без дополнительного запроса")
	fs.BoolVar(&c.AllowIdleTorr, "allow-idle-torrserver", false, "разрешить тест при запущенном, но вручную проверенном простаивающем TorrServer")
	fs.BoolVar(&c.ShowVersion, "version", false, "версия")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "TorrBench", version, "— локальный синтетический тест диска Entware; без интернета и без изменения TorrServer.\nЗапуск: ./torrbench [--mode hdd|ssd] [--path /tmp/mnt/DISK]")
		fs.PrintDefaults()
	}
	if e := fs.Parse(args); e != nil {
		return c, e
	}
	if fs.NArg() != 0 {
		return c, fmt.Errorf("неизвестные аргументы")
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "cache-mib" {
			c.CacheExplicit = true
		}
	})
	c.Mode = Mode(strings.ToLower(mode))
	return c, nil
}
func validate(c *Config) error {
	if c.Mode != HDD && c.Mode != SSD {
		return fmt.Errorf("неизвестный режим; используйте hdd/ssd")
	}
	if c.CacheMiB < 64 || c.CacheMiB > 2048 {
		return fmt.Errorf("cache-mib должен быть от 64 до 2048")
	}
	if c.PieceMiB != 1 && c.PieceMiB != 2 && c.PieceMiB != 4 && c.PieceMiB != 8 {
		return fmt.Errorf("piece-mib: только 1, 2, 4 или 8")
	}
	if c.ChunkKiB != 64 && c.ChunkKiB != 128 && c.ChunkKiB != 256 && c.ChunkKiB != 512 && c.ChunkKiB != 1024 {
		return fmt.Errorf("chunk-kib: только 64, 128, 256, 512 или 1024")
	}
	if c.CacheMiB%c.PieceMiB != 0 || c.PieceMiB*1024%c.ChunkKiB != 0 {
		return fmt.Errorf("размер набора/файла/блока должен быть кратным")
	}
	if c.ProbeSeconds < 10 || c.ProbeSeconds > 60 || c.ProbeSeconds%10 != 0 {
		return fmt.Errorf("probe-seconds: от 10 до 60, кратно 10")
	}
	if c.ConfirmMinutes < 2 || c.ConfirmMinutes > 30 {
		return fmt.Errorf("confirm-minutes: от 2 до 30")
	}
	if c.RuntimeMinutes < 5 || c.RuntimeMinutes > 60 {
		return fmt.Errorf("runtime-minutes: от 5 до 60")
	}
	if c.ConfirmMinutes >= c.RuntimeMinutes {
		return fmt.Errorf("общий лимит времени должен превышать минимальное время подтверждения")
	}
	if c.MaxMbps == 0 {
		c.MaxMbps = int(maxRate(c.Mode).Mbps())
	}
	if c.MaxMbps < 5 || c.MaxMbps > int(maxRate(c.Mode).Mbps()) {
		return fmt.Errorf("max-mbps: от 5 до %g для выбранного режима", maxRate(c.Mode).Mbps())
	}
	if c.WriteBudgetGiB == 0 {
		c.WriteBudgetGiB = 32
		if c.Mode == SSD {
			c.WriteBudgetGiB = 64
		}
	}
	if c.WriteBudgetGiB < 4 || c.WriteBudgetGiB > 128 {
		return fmt.Errorf("write-budget-gib: от 4 до 128")
	}
	return nil
}
func readLine(r *bufio.Reader, prompt string) string {
	fmt.Print(prompt)
	s, _ := r.ReadString('\n')
	return strings.TrimSpace(s)
}
func availableMounts() []Mount {
	f, e := os.Open("/proc/self/mountinfo")
	if e != nil {
		return nil
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	seen := map[string]bool{}
	var out []Mount
	for s.Scan() {
		v := strings.Fields(s.Text())
		if len(v) < 10 {
			continue
		}
		i := 0
		for i < len(v) && v[i] != "-" {
			i++
		}
		if i < 6 || i+3 >= len(v) || !isAllowedFS(v[i+1]) {
			continue
		}
		mp := decodeMount(v[4])
		if mp == "/" || seen[mp] {
			continue
		}
		seen[mp] = true
		m, e := lookupMount(mp)
		if e == nil && !m.ReadOnly {
			out = append(out, m)
		}
	}
	return out
}
func choose(c *Config, reader *bufio.Reader) error {
	if c.Mode == "" {
		fmt.Println("Проверка диска TorrServer\n  1. HDD (точнее в нижнем диапазоне)\n  2. SSD (до 1280 Мбит/с)\n  Enter. Выход")
		switch strings.ToLower(readLine(reader, "Режим: ")) {
		case "1", "hdd":
			c.Mode = HDD
		case "2", "ssd":
			c.Mode = SSD
		case "":
			return fmt.Errorf("отменено")
		default:
			return fmt.Errorf("неизвестный режим")
		}
	}
	if c.Path == "" {
		if c.Yes && !c.DryRun {
			return fmt.Errorf("--yes требует явно указанный --path")
		}
		ms := availableMounts()
		cache, cacheErr := readLocalCacheSettings()
		var cm, em Mount
		var cacheOK, entwareOK bool
		if cacheErr == nil && cache.UseDisk && cache.Path != "" {
			if m, e := inspectMount(cache.Path, false); e == nil && !m.ReadOnly {
				cm, cacheOK = backingMount(m, ms)
			}
		}
		if m, e := inspectMount("/opt", false); e == nil && !m.ReadOnly {
			em, entwareOK = backingMount(m, ms)
		}
		if !cacheOK {
			if cacheErr != nil {
				fmt.Println("Настройки кэша TorrServer недоступны для чтения; ищу физический диск /opt Entware.")
			}
			if cacheErr == nil && !cache.UseDisk {
				fmt.Println("TorrServer использует RAM или диск не настроен; предлагаю физический диск /opt Entware.")
			}
			if cacheErr == nil && cache.UseDisk {
				fmt.Println("Дисковый кэш TorrServer не удалось привязать к проверенному накопителю; предлагаю /opt Entware.")
			}
		}
		opts := diskOptions(ms, cm, cacheOK, em, entwareOK)
		if len(opts) > 0 {
			fmt.Println("Доступные точки монтирования:")
			for i, o := range opts {
				fmt.Printf("  %d. %s (%s, %s)%s\n", i+1, o.Mount.Point, o.Mount.Device, o.Mount.FSType, o.Label)
			}
		}
		hasDefault := len(opts) > 0 && opts[0].Preferred
		prompt := "Введите номер диска или полный путь к его точке монтирования (Enter — отмена): "
		if hasDefault {
			prompt = "Введите номер диска или полный путь [Enter — рекомендуемый 1, 0 — отмена]: "
		}
		v := readLine(reader, prompt)
		if v == "" && hasDefault {
			v = "1"
		}
		if v == "" || v == "0" {
			return fmt.Errorf("отменено")
		}
		var selected Mount
		if n, e := strconv.Atoi(v); e == nil {
			if n < 1 || n > len(opts) {
				return fmt.Errorf("нет такого диска")
			}
			selected = opts[n-1].Mount
			c.Path = selected.Point
		} else {
			c.Path = v
			if m, e := lookupMount(v); e == nil {
				selected = m
			}
		}
		if !c.CacheExplicit && cacheOK && sameMount(selected, cm) && cache.Size > 0 {
			if n := cache.Size / MiB; cache.Size%MiB == 0 && n >= 64 && n <= 2048 && c.PieceMiB > 0 && n%int64(c.PieceMiB) == 0 {
				c.CacheMiB = int(n)
				fmt.Printf("Моделируемый кэш взят из настроек TorrServer: %d МиБ (только прочитано).\n", n)
			} else {
				fmt.Println("Размер штатного кэша вне безопасного диапазона модели; оставляю отдельный тестовый объём.")
			}
		}
	}
	return validate(c)
}
func printPlan(c Config, m Mount, sp Space) {
	piece := int64(c.PieceMiB) * MiB
	cache := int64(c.CacheMiB) * MiB
	fmt.Printf("\nTorrBench %s | %s | %s (%s, %s)\n", version, strings.ToUpper(string(c.Mode)), m.Point, m.Device, m.FSType)
	fmt.Printf("Короткие пробы %d с: %s Мбит/с, затем уточнение интервала.\n", c.ProbeSeconds, formatRates(ladder(Rate(c.MaxMbps*2))))
	if c.Mode == HDD {
		fmt.Println("Шаг уточнения: 2,5 Мбит/с.")
	} else {
		fmt.Println("Шаг уточнения: 2,5 / 5 / 10 / 20 Мбит/с по диапазону.")
	}
	fmt.Printf("Схема: одновременно R/W по %d КиБ в отдельных файлах по %d МиБ; кольцо %d МиБ, пик 2× на 3 с, условный буфер плеера 2 с.\n", c.ChunkKiB, c.PieceMiB, c.CacheMiB)
	fmt.Printf("На диске свободно %.2f ГиБ; резерв свободного места %.2f ГиБ; максимум тестовых данных %.3f ГиБ (+ метаданные).\n",
		float64(sp.Free)/float64(GiB), float64(sp.Reserve)/float64(GiB), float64(cache+piece)/float64(GiB))
	fmt.Printf("Лимит записи %d ГиБ (включая подготовку), лимит общего времени %d мин. Финальный тест не менее %d мин и двух оборотов кэша.\n",
		c.WriteBudgetGiB, c.RuntimeMinutes, c.ConfirmMinutes)
	fmt.Println("Два потока имеют указанный средний битрейт каждый; краткие пики 2× совпадают. Лимит записи считает логические байты, ФС может записать больше.")
	fmt.Println("Не используются интернет/торренты/ПК, не изменяются настройки, службы или штатный кэш. O_DIRECT обязателен, иначе результат не выдаётся.")
	fmt.Println("Тест нагружает выбранный диск и роутер. Не запускайте при просмотре, копировании файлов, обновлении или важных сетевых задачах. Ctrl+C — остановка с очисткой своих файлов (если диск завис в системном вызове, очистка может ждать).")
}
func printResult(c Config, s SearchResult, confirmed Rate, confirmedAtCap bool, unstable bool) {
	fmt.Println("\n=== Результат локального дискового теста ===")
	if s.Lower > 0 {
		fmt.Printf("Высшая короткая успешная проба: %s Мбит/с.\n", s.Lower)
	}
	if s.Upper > 0 {
		fmt.Printf("Не пройдена короткая проба: %s Мбит/с.\n", s.Upper)
	}
	if unstable || s.Unstable {
		fmt.Println("Нестабильность: повтор либо длительная проба не подтвердили прежний результат.")
	}
	if confirmed == 0 {
		fmt.Println("Нет подтверждённого ориентира: длительная проверка не завершилась успешно. Не использовать короткий результат как безопасный предел.")
		return
	}
	if confirmedAtCap {
		fmt.Printf("Быстрый локальный ориентир: не менее %s Мбит/с; потолок теста достигнут, реальный максимум не найден.\n", confirmed)
	} else {
		fmt.Printf("Подтверждённая ступень: %s Мбит/с (не физический максимум диска).\n", confirmed)
	}
	safe := math.Floor(confirmed.Mbps()*0.8*10) / 10
	fmt.Printf("Рекомендуемый условный ориентир среднего битрейта с запасом 20%%: %.1f Мбит/с.\n", safe)
	fmt.Println("При типовых длительностях это примерно (десятичные ГБ самого фильма):")
	for _, minutes := range []int{90, 120, 180} {
		fmt.Printf("  %d мин: %.1f ГБ\n", minutes, safe*float64(minutes*60)/8000)
	}
	fmt.Println("Это результат синтетического теста выбранного диска с текущей нагрузкой и заданным профилем пиков, не гарантия скорости TorrServer, его настроек, сети, декодера или любой раздачи.")
}
func run(args []string) (code int) {
	c, e := parseConfig(args)
	if e == flag.ErrHelp {
		return 0
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", e)
		return 2
	}
	if c.ShowVersion {
		fmt.Println("TorrBench", version)
		return 0
	}
	reader := bufio.NewReader(os.Stdin)
	if e = choose(&c, reader); e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 2
	}
	m, e := lookupMount(c.Path)
	if e != nil {
		fmt.Fprintln(os.Stderr, "Отказ:", e)
		return 2
	}
	sp, e := space(m.Point)
	if e != nil {
		fmt.Fprintln(os.Stderr, "Отказ:", e)
		return 2
	}
	printPlan(c, m, sp)
	cache, piece, chunk := int64(c.CacheMiB)*MiB, int64(c.PieceMiB)*MiB, int64(c.ChunkKiB)*1024
	if sp.Free < sp.Reserve+cache+2*piece {
		fmt.Println("Отказ: не хватает места с обязательным резервом, ничего не записано.")
		return 2
	}
	if c.DryRun {
		if m.ReadOnly {
			fmt.Println("Точка доступна только для чтения; настоящий тест здесь невозможен.")
		}
		fmt.Println("Dry run: файлов не создано, тест не выполнялся.")
		return 0
	}
	if m.ReadOnly {
		fmt.Println("Отказ: диск только для чтения.")
		return 2
	}
	if !c.Yes {
		if strings.ToLower(readLine(reader, "Подтвердите начало локальной проверки [y/N]: ")) != "y" {
			fmt.Println("Отменено; файлов не создано.")
			return 0
		}
	}
	if running, e := torrRunning(); e != nil {
		fmt.Println("Не удалось проверить наличие TorrServer:", e)
		return 2
	} else if running && !c.AllowIdleTorr {
		if c.Yes || strings.ToLower(readLine(reader, "TorrServer запущен. Вручную остановлено воспроизведение и загрузки? Разрешить тест при простаивающем сервисе [y/N]: ")) != "y" {
			fmt.Println("Тест отменён; службы не изменены.")
			return 0
		}
		c.AllowIdleTorr = true
	}
	lock, e := os.Open(m.Point)
	if e != nil {
		fmt.Println("Отказ:", e)
		return 2
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		fmt.Println("Не удалось получить исключительную блокировку теста на диске (возможно, уже запущен или ФС не поддерживает flock):", e)
		return 2
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	base, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(base, time.Duration(c.RuntimeMinutes)*time.Minute)
	defer cancel()
	if runtime.GOMAXPROCS(0) > 2 {
		runtime.GOMAXPROCS(2)
	}
	debug.SetMemoryLimit(40 * MiB)
	if e = idleCheck(ctx, m, c.AllowIdleTorr); e != nil {
		fmt.Println("Отказ:", e)
		return 2
	}
	// Recheck capacity and mount after waiting and acquiring lock.
	nowMount, e := lookupMount(m.Point)
	if e != nil || nowMount.Device != m.Device || nowMount.Major != m.Major || nowMount.Minor != m.Minor || nowMount.ReadOnly {
		fmt.Println("Отказ: монтирование изменилось.")
		return 2
	}
	sp, e = space(m.Point)
	if e != nil || sp.Free < sp.Reserve+cache+2*piece {
		fmt.Println("Отказ: недостаточно свободного места.")
		return 2
	}
	work, e := makeWorkDir(m.Point)
	if e != nil {
		fmt.Println("Не удалось создать отдельную тестовую папку:", e)
		return 2
	}
	defer func() {
		if e := work.cleanup(); e != nil {
			fmt.Printf("Не удалось удалить только тестовую папку %q: %v. Проверьте вручную, штатный кэш не затронут.\n", work.Path, e)
			if code == 0 {
				code = 3
			}
		} else {
			fmt.Println("Все тестовые файлы удалены.")
		}
	}()
	fmt.Println("Временная папка:", work.Path)
	model, e := newIO(work, piece, chunk)
	if e != nil {
		fmt.Println("Ошибка модели I/O:", e)
		return 2
	}
	r := &Runner{Mount: m, IO: model, Capacity: cache, Slots: cache / piece, WriteBudget: int64(c.WriteBudgetGiB) * GiB, Reserve: sp.Reserve, AllowIdleTorr: c.AllowIdleTorr}
	defer func() {
		fmt.Printf("Суммарные операции прототипа: чтение %.3f ГиБ, запись %.3f ГиБ (лимит записи %.0f ГиБ).\n", float64(r.TotalRead)/float64(GiB), float64(r.TotalWrite)/float64(GiB), float64(r.WriteBudget)/float64(GiB))
	}()
	if e = r.prepare(ctx); e != nil {
		fmt.Println("Подготовка не пройдена (в т.ч. возможное отсутствие O_DIRECT):", e)
		return 2
	}
	probe := func(rate Rate, retry bool) Verdict {
		label := "Короткая проверка"
		if retry {
			label = "Повтор неуспешной проверки"
		}
		fmt.Printf("\n%s %s Мбит/с...\n", label, rate)
		x := r.trial(ctx, rate, time.Duration(c.ProbeSeconds)*time.Second, false)
		printTrial(x)
		if x.V == Unknown {
			r.AbortReason = x.Reason
		}
		return x.V
	}
	s := search(c.Mode, Rate(c.MaxMbps*2), probe)
	var confirmed Rate
	unstable := false
	if !s.Interrupted && s.Lower > 0 && ctx.Err() == nil {
		candidates := []Rate{s.Lower}
		if len(s.Passes) > 1 {
			candidates = append(candidates, s.Passes[len(s.Passes)-2])
		}
		for i, rate := range candidates {
			if i > 0 {
				fmt.Println("Повторная длительная проверка на следующей более низкой успешной ступени.")
			}
			length := confirmDuration(cache, piece, rate, time.Duration(c.ConfirmMinutes)*time.Minute)
			fmt.Printf("\nПодтверждающая проверка %s Мбит/с, %v; не менее двух оборотов кэша (%d МиБ каждого направления)...\n", rate, length, 2*c.CacheMiB)
			x := r.trial(ctx, rate, length, true)
			printTrial(x)
			if x.V == Pass {
				confirmed = rate
				break
			}
			if x.V == Unknown {
				r.AbortReason = x.Reason
				break
			}
			unstable = true
		}
	}
	if r.AbortReason != "" {
		fmt.Println("Остановка:", r.AbortReason)
	}
	printResult(c, s, confirmed, s.AtCap && confirmed == Rate(c.MaxMbps*2), unstable)
	if confirmed == 0 {
		return 3
	}
	return 0
}
func main() { os.Exit(run(os.Args[1:])) }
