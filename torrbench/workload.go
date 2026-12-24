package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type WorkDir struct {
	Path     string
	File     *os.File
	Dev, Ino uint64
}

func makeWorkDir(root string) (*WorkDir, error) {
	p, e := os.MkdirTemp(root, ".torrbench-")
	if e != nil {
		return nil, e
	}
	dev, ino, e := identity(p)
	if e != nil {
		_ = os.Remove(p)
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		_ = os.Remove(p)
		return nil, e
	}
	return &WorkDir{p, f, dev, ino}, nil
}
func (d *WorkDir) valid() bool {
	dev, ino, e := identity(d.Path)
	return e == nil && dev == d.Dev && ino == d.Ino
}
func pieceName(seq int64) string { return fmt.Sprintf("piece-%012d", seq) }
func ownedPiece(s string) bool {
	if len(s) != 18 || !strings.HasPrefix(s, "piece-") {
		return false
	}
	for _, c := range s[6:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
func (d *WorkDir) cleanup() error {
	// Use a held directory file descriptor and only our own plain filenames.
	// Never recursive, never rm, never touch a neighboring cache directory.
	defer d.File.Close()
	if !d.valid() {
		return fmt.Errorf("каталог сменился; ручная проверка нужна: %s", d.Path)
	}
	names, e := d.File.Readdirnames(-1)
	if e != nil {
		return e
	}
	for _, n := range names {
		if !ownedPiece(n) {
			return fmt.Errorf("неизвестный файл в тестовой папке; ничего постороннего не удалено: %s", filepath.Join(d.Path, n))
		}
	}
	for _, n := range names {
		if e = syscall.Unlinkat(int(d.File.Fd()), n); e != nil && !errors.Is(e, syscall.ENOENT) {
			return fmt.Errorf("удаление только тестового файла %s: %w", n, e)
		}
	}
	if !d.valid() {
		return fmt.Errorf("тестовая папка была заменена")
	}
	return os.Remove(d.Path)
}

// Keep O_DIRECT buffers aligned even on systems using 64 KiB pages.
func aligned(n int) []byte {
	const align = 65536
	raw := make([]byte, n+align)
	i := int((uintptr(align) - (uintptr(unsafe.Pointer(&raw[0])) % align)) % align)
	return raw[i : i+n]
}

type IOModel struct {
	Dir            *WorkDir
	Piece, Chunk   int64
	Writer, Reader []byte
}

func newIO(d *WorkDir, piece, chunk int64) (*IOModel, error) {
	if piece <= 0 || chunk <= 0 || piece%chunk != 0 || chunk%4096 != 0 {
		return nil, fmt.Errorf("неверный размер блока")
	}
	m := &IOModel{d, piece, chunk, aligned(int(piece)), aligned(int(chunk))}
	if _, e := rand.Read(m.Writer); e != nil {
		return nil, e
	}
	return m, nil
}
func directFlags(rw int) int { return rw | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_DIRECT }
func exactWrite(fd int, b []byte, off int64) (int, error) {
	for {
		n, e := syscall.Pwrite(fd, b, off)
		if e == syscall.EINTR && n <= 0 {
			continue
		}
		if e == nil && n != len(b) {
			e = io.ErrShortWrite
		}
		if n < 0 {
			n = 0
		}
		return n, e
	}
}
func exactRead(fd int, b []byte, off int64) (int, error) {
	for {
		n, e := syscall.Pread(fd, b, off)
		if e == syscall.EINTR && n <= 0 {
			continue
		}
		if e == nil && n != len(b) {
			e = io.ErrUnexpectedEOF
		}
		if n < 0 {
			n = 0
		}
		return n, e
	}
}
func (m *IOModel) write(ctx context.Context, seq int64) (written int64, err error) {
	name := pieceName(seq)
	created := false
	defer func() {
		if created && err != nil {
			_ = syscall.Unlinkat(int(m.Dir.File.Fd()), name)
		}
	}()
	blocks := m.Piece / m.Chunk
	for j := int64(0); j < blocks; j++ {
		if e := ctx.Err(); e != nil {
			return written, e
		}
		// Near-head out-of-order writes simulate arriving sub-block groups, not
		// unrealistic whole-drive random I/O. Open/close on every group.
		k := j
		if j%4 == 2 && j+1 < blocks {
			k = j + 1
		} else if j%4 == 3 {
			k = j - 1
		}
		off := k * m.Chunk
		b := m.Writer[int(off):int(off+m.Chunk)]
		binary.LittleEndian.PutUint64(b, uint64(seq))
		binary.LittleEndian.PutUint64(b[8:], uint64(k))
		binary.LittleEndian.PutUint64(b[len(b)-8:], uint64(seq)^uint64(k)^0xc23912fe7c108fa2)
		flags := directFlags(syscall.O_WRONLY)
		if !created {
			flags |= syscall.O_CREAT | syscall.O_EXCL
		}
		fd, e := syscall.Openat(int(m.Dir.File.Fd()), name, flags, 0600)
		if e != nil {
			return written, fmt.Errorf("открытие O_DIRECT файла на запись: %w", e)
		}
		created = true
		n, e := exactWrite(fd, b, off)
		written += int64(n)
		ce := syscall.Close(fd)
		if e == nil {
			e = ce
		}
		if e != nil {
			return written, fmt.Errorf("прямая запись: %w", e)
		}
	}
	return written, nil
}
func (m *IOModel) read(ctx context.Context, seq int64) (read int64, err error) {
	name := pieceName(seq)
	blocks := m.Piece / m.Chunk
	for k := int64(0); k < blocks; k++ {
		if e := ctx.Err(); e != nil {
			return read, e
		}
		fd, e := syscall.Openat(int(m.Dir.File.Fd()), name, directFlags(syscall.O_RDONLY), 0)
		if e != nil {
			return read, fmt.Errorf("открытие O_DIRECT файла на чтение: %w", e)
		}
		n, e := exactRead(fd, m.Reader, k*m.Chunk)
		read += int64(n)
		ce := syscall.Close(fd)
		if e == nil {
			e = ce
		}
		if e != nil {
			return read, fmt.Errorf("прямое чтение: %w", e)
		}
		if binary.LittleEndian.Uint64(m.Reader) != uint64(seq) ||
			binary.LittleEndian.Uint64(m.Reader[8:]) != uint64(k) ||
			binary.LittleEndian.Uint64(m.Reader[len(m.Reader)-8:]) != (uint64(seq)^uint64(k)^0xc23912fe7c108fa2) {
			return read, fmt.Errorf("проверка содержимого тестового блока не прошла")
		}
	}
	return read, nil
}

type WorkerStat struct {
	Bytes, Pieces int64
	LateCount     int64
	MaxLate       time.Duration
	Latencies     []time.Duration
	End           time.Time
	Err           error
}

func (s *WorkerStat) latency(d time.Duration) {
	// Bounded diagnostics (only needed to estimate quantiles).
	if len(s.Latencies) < 100000 {
		s.Latencies = append(s.Latencies, d)
	}
}
func (s *WorkerStat) recordDeadline(t time.Time) {
	if d := time.Since(t); d > 0 {
		s.LateCount++
		if d > s.MaxLate {
			s.MaxLate = d
		}
	}
}
func percentile(x []time.Duration, p int) time.Duration {
	if len(x) == 0 {
		return 0
	}
	sort.Slice(x, func(i, j int) bool { return x[i] < x[j] })
	i := (len(x)*p+99)/100 - 1
	if i < 0 {
		i = 0
	}
	return x[i]
}

type TrialResult struct {
	V           Verdict
	Reason      string
	Rate        Rate
	Duration    time.Duration
	Planned     int64
	Read, Write WorkerStat
	Device      DiskStat
	CPU         float64
	Verified    bool
	Confirm     bool
}

type Runner struct {
	Mount                              Mount
	IO                                 *IOModel
	Capacity, Slots                    int64
	Next                               int64 // one writer owns mutation; guarded by Mu during a probe
	Mu                                 sync.Mutex
	Cursor                             int64
	TotalRead, TotalWrite, WriteBudget int64
	AllowIdleTorr                      bool
	Reserve                            int64
	AbortReason                        string
}

func (r *Runner) resources() error {
	if !r.IO.Dir.valid() {
		return fmt.Errorf("рабочий каталог или монтирование изменились")
	}
	sp, e := space(r.IO.Dir.Path)
	if e != nil {
		return e
	}
	if sp.Free < r.Reserve+2*r.IO.Piece {
		return fmt.Errorf("запас свободного места слишком мал")
	}
	mem, e := memAvailable()
	if e != nil {
		return e
	}
	if mem < 32*MiB {
		return fmt.Errorf("доступная память ниже 32 МиБ")
	}
	return nil
}
func verifiedIO(d DiskStat, rd, wr int64) bool {
	// O_DIRECT + actual block-layer byte counters. Counters alone are not proof
	// that NAND/platter cache is cold; never silently pass with pure page-cache I/O.
	return rd > 0 && wr > 0 && float64(d.ReadBytes) >= 0.9*float64(rd) && float64(d.WriteBytes) >= 0.9*float64(wr)
}
func (r *Runner) prepare(ctx context.Context) error {
	if r.Capacity > r.WriteBudget {
		return fmt.Errorf("лимит записи меньше начального набора")
	}
	before, e := r.Mount.stats()
	if e != nil {
		return e
	}
	t := time.Now()
	lastCPU, e := cpuStat()
	if e != nil {
		return e
	}
	lastCheck := t
	var busySince time.Time
	fmt.Printf("Подготовка кольцевого набора %.0f МиБ (%d отдельных файлов)...\n", float64(r.Capacity)/float64(MiB), r.Slots)
	for r.Next < r.Slots {
		if r.Next%8 == 0 {
			if e := r.resources(); e != nil {
				return e
			}
		}
		// Avoid maximum-speed prefill bursts. Probe I/O itself is not capped here.
		due := t.Add(time.Duration(float64(r.Next*r.IO.Piece) / float64(80*MiB) * float64(time.Second)))
		if !waitUntil(ctx, due) {
			return ctx.Err()
		}
		if time.Since(lastCheck) >= time.Second {
			nowCPU, e := cpuStat()
			if e != nil {
				return e
			}
			if cpuBusy(lastCPU, nowCPU) > 95 {
				if busySince.IsZero() {
					busySince = time.Now()
				}
				if time.Since(busySince) >= 5*time.Second {
					return fmt.Errorf("CPU >95%% во время подготовки")
				}
			} else {
				busySince = time.Time{}
			}
			lastCPU = nowCPU
			lastCheck = time.Now()
			if !r.AllowIdleTorr {
				found, e := torrRunning()
				if e != nil || found {
					return fmt.Errorf("TorrServer запущен во время подготовки")
				}
			}
		}
		n, e := r.IO.write(ctx, r.Next)
		r.TotalWrite += n
		if e != nil {
			return e
		}
		r.Next++
	}
	after, e := r.Mount.stats()
	if e != nil {
		return e
	}
	diff, e := diffDisk(before, after)
	if e != nil {
		return e
	}
	fmt.Printf("Подготовка: %.1f с, записано %.1f МиБ, блок-устройство %.1f МиБ\n", time.Since(t).Seconds(), float64(r.Capacity)/float64(MiB), float64(diff.WriteBytes)/float64(MiB))
	if float64(diff.WriteBytes) < 0.9*float64(r.Capacity) {
		return fmt.Errorf("на этапе подготовки O_DIRECT не подтверждён счётчиками устройства")
	}
	return nil
}

func (r *Runner) writer(ctx context.Context, start time.Time, rate Rate, count int64) (s WorkerStat) {
	defer func() { s.End = time.Now() }()
	for i := int64(0); i < count; i++ {
		plannedStart := start.Add(mediaDue(i*r.IO.Piece, rate))
		if !waitUntil(ctx, plannedStart) {
			s.Err = ctx.Err()
			return
		}
		for {
			if ctx.Err() != nil {
				s.Err = ctx.Err()
				return
			}
			r.Mu.Lock()
			seq := r.Next
			old := seq - r.Slots
			can := old < r.Cursor
			r.Mu.Unlock()
			if !can {
				if !waitUntil(ctx, time.Now().Add(4*time.Millisecond)) {
					s.Err = ctx.Err()
					return
				}
				continue
			}
			t := time.Now()
			n, e := r.IO.write(ctx, seq)
			s.Bytes += n
			if e != nil {
				s.Err = e
				return
			}
			// Oldest piece was already consumed. One extra file during rollover only.
			if e = syscall.Unlinkat(int(r.IO.Dir.File.Fd()), pieceName(old)); e != nil {
				s.Err = fmt.Errorf("вытеснение старого тестового файла: %w", e)
				return
			}
			r.Mu.Lock()
			r.Next++
			r.Mu.Unlock()
			s.Pieces++
			s.latency(time.Since(t))
			s.recordDeadline(start.Add(mediaDue((i+1)*r.IO.Piece, rate)))
			break
		}
	}
	return
}

func (r *Runner) reader(ctx context.Context, start time.Time, lookAhead time.Duration, rate Rate, count, first int64) (s WorkerStat) {
	defer func() { s.End = time.Now() }()
	for i := int64(0); i < count; i++ {
		seq := first + i
		deadline := start.Add(mediaDue(i*r.IO.Piece, rate))
		if !waitUntil(ctx, deadline.Add(-lookAhead)) {
			s.Err = ctx.Err()
			return
		}
		for {
			if ctx.Err() != nil {
				s.Err = ctx.Err()
				return
			}
			r.Mu.Lock()
			ready := seq < r.Next
			r.Mu.Unlock()
			if ready {
				break
			}
			if !waitUntil(ctx, time.Now().Add(4*time.Millisecond)) {
				s.Err = ctx.Err()
				return
			}
		}
		t := time.Now()
		n, e := r.IO.read(ctx, seq)
		s.Bytes += n
		if e != nil {
			s.Err = e
			return
		}
		s.recordDeadline(deadline)
		r.Mu.Lock()
		r.Cursor = seq + 1
		r.Mu.Unlock()
		s.Pieces++
		s.latency(time.Since(t))
	}
	return
}

func (r *Runner) trial(ctx context.Context, rate Rate, duration time.Duration, confirm bool) TrialResult {
	x := TrialResult{Rate: rate, Duration: duration, Confirm: confirm, V: Unknown, CPU: -1}
	count := plannedPieces(rate, duration, r.IO.Piece)
	x.Planned = count * r.IO.Piece
	if ctx.Err() != nil {
		x.Reason = "исчерпан лимит времени или остановлено пользователем"
		return x
	}
	if r.TotalWrite+x.Planned > r.WriteBudget {
		x.Reason = "оставшегося лимита записи недостаточно для целой пробы"
		return x
	}
	if e := r.resources(); e != nil {
		x.Reason = e.Error()
		return x
	}
	if !r.AllowIdleTorr {
		if found, e := torrRunning(); e != nil || found {
			x.Reason = "обнаружен запущенный TorrServer; проверка остановлена"
			return x
		}
	}
	if confirm && x.Planned < 2*r.Capacity {
		x.Reason = "недостаточно данных для двух оборотов"
		return x
	}
	const lookAhead = 2 * time.Second
	start := time.Now().Add(100 * time.Millisecond)
	completeAt := start.Add(mediaDue(x.Planned, rate))
	end := completeAt.Add(lookAhead + 200*time.Millisecond)
	if limit, ok := ctx.Deadline(); ok && end.Add(time.Second).After(limit) {
		x.Reason = "не осталось времени на полную пробу"
		return x
	}
	before, e := r.Mount.stats()
	if e != nil {
		x.Reason = e.Error()
		return x
	}
	ca, e := cpuStat()
	if e != nil {
		x.Reason = e.Error()
		return x
	}
	// Reset to the preloaded quarter of the bounded ring, not an unbounded RAM queue.
	r.Mu.Lock()
	first := r.Next - r.Slots/4
	r.Cursor = first
	r.Mu.Unlock()
	stage, stop := context.WithDeadline(ctx, end)
	defer stop()
	monitorDone := make(chan struct{})
	monitorReason := make(chan string, 1)
	go func() {
		defer close(monitorDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		prevCPU := ca
		veryBusy := 0
		for {
			select {
			case <-stage.Done():
				return
			case <-ticker.C:
				if e := r.resources(); e != nil {
					monitorReason <- e.Error()
					stop()
					return
				}
				nowCPU, e := cpuStat()
				if e != nil {
					monitorReason <- e.Error()
					stop()
					return
				}
				if cpuBusy(prevCPU, nowCPU) > 95 {
					veryBusy++
				} else {
					veryBusy = 0
				}
				prevCPU = nowCPU
				if veryBusy >= 5 {
					monitorReason <- "CPU >95% уже 5 секунд: остановка для защиты роутера"
					stop()
					return
				}
				if !r.AllowIdleTorr {
					found, e := torrRunning()
					if e != nil || found {
						monitorReason <- "TorrServer запущен во время теста"
						stop()
						return
					}
				}
			}
		}
	}()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		x.Write = r.writer(stage, start, rate, count)
		if x.Write.Err != nil && !errors.Is(x.Write.Err, context.Canceled) && !errors.Is(x.Write.Err, context.DeadlineExceeded) {
			stop()
		}
	}()
	go func() {
		defer wg.Done()
		x.Read = r.reader(stage, start.Add(lookAhead), lookAhead, rate, count, first)
		if x.Read.Err != nil && !errors.Is(x.Read.Err, context.Canceled) && !errors.Is(x.Read.Err, context.DeadlineExceeded) {
			stop()
		}
	}()
	wg.Wait()
	stop()
	<-monitorDone
	r.TotalRead += x.Read.Bytes
	r.TotalWrite += x.Write.Bytes
	after, e := r.Mount.stats()
	if e != nil {
		x.Reason = e.Error()
		return x
	}
	x.Device, e = diffDisk(before, after)
	if e != nil {
		x.Reason = e.Error()
		return x
	}
	cb, e := cpuStat()
	if e == nil {
		x.CPU = cpuBusy(ca, cb)
	}
	select {
	case why := <-monitorReason:
		x.Reason = why
		return x
	default:
	}
	if ctx.Err() != nil {
		x.Reason = "остановлено пользователем или исчерпан общий лимит времени"
		return x
	}
	for _, we := range []error{x.Read.Err, x.Write.Err} {
		if we != nil && !errors.Is(we, context.Canceled) && !errors.Is(we, context.DeadlineExceeded) {
			x.Reason = we.Error()
			return x
		}
	}
	x.Verified = verifiedIO(x.Device, x.Read.Bytes, x.Write.Bytes)
	if !x.Verified {
		x.Reason = "счётчики физического блока не подтверждают фактический I/O; скорость нельзя оценить"
		return x
	}
	if x.CPU < 0 {
		x.Reason = "нет достоверных счётчиков CPU"
		return x
	}
	if x.Read.Pieces != count || x.Write.Pieces != count {
		x.V = Fail
		x.Reason = "не обслужен весь запланированный поток"
		return x
	}
	if x.Read.LateCount > 0 {
		x.V = Fail
		x.Reason = "исчерпан условный буфер видеоплеера (просроченные блоки)"
		return x
	}
	if x.Write.End.After(completeAt) {
		x.V = Fail
		x.Reason = "запись не успевает завершить средний поток"
		return x
	}
	x.V = Pass
	x.Reason = "оба потока полностью обслужены, просроченных чтений нет"
	return x
}

func printTrial(x TrialResult) {
	fmt.Printf("%s Мбит/с — %s: %s\n", x.Rate, x.V, x.Reason)
	fmt.Printf("  фактические R/W %.1f / %.1f МиБ, цель каждого %.1f МиБ; блочное R/W %.1f / %.1f МиБ\n",
		float64(x.Read.Bytes)/float64(MiB), float64(x.Write.Bytes)/float64(MiB), float64(x.Planned)/float64(MiB),
		float64(x.Device.ReadBytes)/float64(MiB), float64(x.Device.WriteBytes)/float64(MiB))
	fmt.Printf("  просроченные чтения %d, максимальное опоздание %v; P95/P99 чтения %v/%v, максимальное опоздание записи %v; CPU %.1f%%\n",
		x.Read.LateCount, x.Read.MaxLate.Round(time.Millisecond),
		percentile(x.Read.Latencies, 95).Round(time.Millisecond), percentile(x.Read.Latencies, 99).Round(time.Millisecond),
		x.Write.MaxLate.Round(time.Millisecond), x.CPU)
}

func formatRates(v []Rate) string {
	s := make([]string, len(v))
	for i, r := range v {
		s[i] = strconv.FormatFloat(r.Mbps(), 'f', -1, 64)
	}
	return strings.Join(s, " → ")
}
