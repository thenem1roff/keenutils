package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const MiB int64 = 1024 * 1024
const GiB int64 = 1024 * MiB

type Mount struct {
	Point, Root, Source, FSType, Device string
	Major, Minor                        uint64
	ReadOnly                            bool
}

type DiskStat struct {
	ReadBytes, WriteBytes, BusyMS uint64
}

func decodeMount(s string) string {
	for _, p := range [][2]string{{"\\040", " "}, {"\\011", "\t"}, {"\\012", "\n"}, {"\\134", "\\"}} {
		s = strings.ReplaceAll(s, p[0], p[1])
	}
	return s
}
func pathUnder(p, base string) bool {
	return p == base || (base == "/" && strings.HasPrefix(p, "/")) || strings.HasPrefix(p, base+"/")
}
func majorMinor(s string) (uint64, uint64, error) {
	p := strings.Split(s, ":")
	if len(p) != 2 {
		return 0, 0, fmt.Errorf("неверный идентификатор устройства")
	}
	a, e := strconv.ParseUint(p[0], 10, 64)
	if e != nil {
		return 0, 0, e
	}
	b, e := strconv.ParseUint(p[1], 10, 64)
	return a, b, e
}

func parseMounts(r *bufio.Scanner, path string) (Mount, error) {
	var best Mount
	for r.Scan() {
		f := strings.Fields(r.Text())
		if len(f) < 10 {
			continue
		}
		i := 0
		for i < len(f) && f[i] != "-" {
			i++
		}
		if i < 6 || i+3 >= len(f) {
			continue
		}
		mp := decodeMount(f[4])
		if !pathUnder(path, mp) || len(mp) < len(best.Point) {
			continue
		}
		ma, mi, e := majorMinor(f[2])
		if e != nil {
			continue
		}
		best = Mount{Point: mp, Root: decodeMount(f[3]), Source: decodeMount(f[i+2]), FSType: f[i+1], Major: ma, Minor: mi,
			ReadOnly: strings.Contains(","+f[5]+",", ",ro,") || strings.Contains(","+f[i+3]+",", ",ro,")}
	}
	if e := r.Err(); e != nil {
		return Mount{}, e
	}
	if best.Point == "" {
		return Mount{}, fmt.Errorf("точка монтирования не найдена")
	}
	return best, nil
}

func diskstats(major, minor uint64) (DiskStat, string, error) {
	f, e := os.Open("/proc/diskstats")
	if e != nil {
		return DiskStat{}, "", e
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		x := strings.Fields(s.Text())
		if len(x) < 14 {
			continue
		}
		ma, _ := strconv.ParseUint(x[0], 10, 64)
		mi, _ := strconv.ParseUint(x[1], 10, 64)
		if ma != major || mi != minor {
			continue
		}
		r, e1 := strconv.ParseUint(x[5], 10, 64)
		w, e2 := strconv.ParseUint(x[9], 10, 64)
		ms, e3 := strconv.ParseUint(x[12], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil {
			return DiskStat{}, "", fmt.Errorf("нечисловые счётчики диска")
		}
		return DiskStat{r * 512, w * 512, ms}, x[2], nil
	}
	if e := s.Err(); e != nil {
		return DiskStat{}, "", e
	}
	return DiskStat{}, "", fmt.Errorf("нет счётчиков для %d:%d в /proc/diskstats", major, minor)
}

func isAllowedFS(fs string) bool {
	switch fs {
	case "ext2", "ext3", "ext4", "xfs", "btrfs", "f2fs", "ntfs", "ntfs3", "fuseblk", "exfat":
		return true
	}
	return false
}
func isDiskName(name string) bool {
	for _, bad := range []string{"ram", "zram", "loop", "dm-", "md", "pmem", "mtd", "ubiblock", "mmcblk"} {
		if strings.HasPrefix(name, bad) {
			return false
		}
	}
	return name != ""
}

func lookupMount(path string) (Mount, error) { return inspectMount(path, true) }
func inspectMount(path string, exact bool) (Mount, error) {
	p, e := filepath.Abs(path)
	if e != nil {
		return Mount{}, e
	}
	p, e = filepath.EvalSymlinks(p)
	if e != nil {
		return Mount{}, e
	}
	st, e := os.Stat(p)
	if e != nil || !st.IsDir() {
		return Mount{}, fmt.Errorf("укажите существующую папку монтирования диска")
	}
	f, e := os.Open("/proc/self/mountinfo")
	if e != nil {
		return Mount{}, e
	}
	m, e := parseMounts(bufio.NewScanner(f), p)
	f.Close()
	if e != nil {
		return Mount{}, e
	}
	if m.Point == "/" || (exact && m.Point != p) {
		return Mount{}, fmt.Errorf("укажите именно корневую папку смонтированного диска: %s (не системный / и не каталог кэша)", m.Point)
	}
	if exact && m.Root != "/" && !keeneticVolume(m.Point) {
		return Mount{}, fmt.Errorf("указана привязка подкаталога (bind mount), нужен корень физического диска")
	}
	if !isAllowedFS(m.FSType) {
		return Mount{}, fmt.Errorf("файловая система %s не подходит; RAM/tmpfs, overlay, сетевые и системные ФС запрещены", m.FSType)
	}
	// Kernel mount device is usually the physical partition. For FUSE (e.g. ntfs-3g)
	// require a genuine block source device and use its diskstats identity.
	if m.Major == 0 {
		d, e := os.Stat(m.Source)
		if e != nil || d.Mode()&os.ModeDevice == 0 || d.Mode()&os.ModeCharDevice != 0 {
			return Mount{}, fmt.Errorf("не удалось подтвердить физический блочный диск для %s", m.Source)
		}
		raw, ok := d.Sys().(*syscall.Stat_t)
		if !ok {
			return Mount{}, fmt.Errorf("не удалось прочитать идентификатор блочного устройства")
		}
		v := uint64(raw.Rdev)
		m.Major = (v>>8)&0xfff | (v>>32)&0xfffff000
		m.Minor = v&0xff | (v>>12)&0xffffff00
	}
	_, name, e := diskstats(m.Major, m.Minor)
	if e != nil || !isDiskName(name) {
		return Mount{}, fmt.Errorf("нет подтверждённого обычного блочного диска (%s): %v", name, e)
	}
	m.Device = name
	return m, nil
}

func (m Mount) stats() (DiskStat, error) {
	s, n, e := diskstats(m.Major, m.Minor)
	if e == nil && n != m.Device {
		return DiskStat{}, fmt.Errorf("блочное устройство сменилось")
	}
	return s, e
}
func diffDisk(a, b DiskStat) (DiskStat, error) {
	if b.ReadBytes < a.ReadBytes || b.WriteBytes < a.WriteBytes || b.BusyMS < a.BusyMS {
		return DiskStat{}, fmt.Errorf("счётчики устройства сбросились")
	}
	return DiskStat{b.ReadBytes - a.ReadBytes, b.WriteBytes - a.WriteBytes, b.BusyMS - a.BusyMS}, nil
}

type Space struct{ Free, Total, Reserve int64 }

func space(path string) (Space, error) {
	var s syscall.Statfs_t
	if e := syscall.Statfs(path, &s); e != nil {
		return Space{}, e
	}
	// f_bavail is usable without relying on reserved filesystem blocks.
	blockSize := int64(s.Frsize)
	if blockSize <= 0 {
		blockSize = int64(s.Bsize)
	}
	const maxInt64 = int64(^uint64(0) >> 1)
	if blockSize <= 0 || s.Blocks > uint64(maxInt64/blockSize) || s.Bavail > uint64(maxInt64/blockSize) {
		return Space{}, fmt.Errorf("некорректный счётчик блоков ФС")
	}
	total := int64(s.Blocks) * blockSize
	free := int64(s.Bavail) * blockSize
	if total <= 0 || free < 0 || free > total {
		return Space{}, fmt.Errorf("некорректный объём закреплённой ФС")
	}
	reserve := total / 20
	if reserve < 256*MiB {
		reserve = 256 * MiB
	}
	return Space{free, total, reserve}, nil
}

type CPUStat struct{ Total, Idle uint64 }

func cpuStat() (CPUStat, error) {
	b, e := os.ReadFile("/proc/stat")
	if e != nil {
		return CPUStat{}, e
	}
	f := strings.Fields(strings.SplitN(string(b), "\n", 2)[0])
	if len(f) < 6 || f[0] != "cpu" {
		return CPUStat{}, fmt.Errorf("нет системных счётчиков CPU")
	}
	var v [8]uint64
	for i := range v {
		if i+1 >= len(f) {
			break
		}
		v[i], e = strconv.ParseUint(f[i+1], 10, 64)
		if e != nil {
			return CPUStat{}, e
		}
	}
	var total uint64
	for _, a := range v {
		total += a
	}
	return CPUStat{total, v[3] + v[4]}, nil // idle+iowait; IO measured separately
}
func cpuBusy(a, b CPUStat) float64 {
	if b.Total <= a.Total || b.Idle < a.Idle || b.Idle-a.Idle > b.Total-a.Total {
		return -1
	}
	return 100 * (1 - float64(b.Idle-a.Idle)/float64(b.Total-a.Total))
}
func memAvailable() (int64, error) {
	b, e := os.ReadFile("/proc/meminfo")
	if e != nil {
		return 0, e
	}
	var fallback int64
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		if f[0] != "MemAvailable:" && f[0] != "MemFree:" {
			continue
		}
		n, e := strconv.ParseInt(f[1], 10, 64)
		if e != nil {
			return 0, e
		}
		if f[0] == "MemAvailable:" {
			return n * 1024, nil
		}
		fallback = n * 1024
	}
	if fallback > 0 {
		return fallback, nil
	}
	return 0, fmt.Errorf("нет данных о доступной памяти")
}

func torrRunning() (bool, error) {
	d, e := os.ReadDir("/proc")
	if e != nil {
		return false, e
	}
	for _, ent := range d {
		if !ent.IsDir() {
			continue
		}
		if _, e := strconv.Atoi(ent.Name()); e != nil {
			continue
		}
		dir := "/proc/" + ent.Name()
		b, e := os.ReadFile(dir + "/comm")
		if e != nil {
			continue
		}
		comm := strings.ToLower(strings.TrimSpace(string(b)))
		if strings.Contains(comm, "torrserver") {
			return true, nil
		}
		if path, e := os.Readlink(dir + "/exe"); e == nil && strings.Contains(strings.ToLower(filepath.Base(path)), "torrserver") {
			return true, nil
		}
	}
	return false, nil
}

func waitUntil(ctx context.Context, t time.Time) bool {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func idleCheck(ctx context.Context, m Mount, allowRunning bool) error {
	r, e := torrRunning()
	if e != nil {
		return e
	}
	if r && !allowRunning {
		return fmt.Errorf("TorrServer запущен. Прервите воспроизведение и остановите службу сами либо сознательно разрешите проверку на простаивающей службе (--allow-idle-torrserver)")
	}
	if r {
		fmt.Println("ВНИМАНИЕ: TorrServer запущен; продолжать только если раздачи/воспроизведение остановлены вручную.")
	}
	mem, e := memAvailable()
	if e != nil {
		return e
	}
	if mem < 48*MiB {
		return fmt.Errorf("недостаточно памяти: %.0f МиБ", float64(mem)/float64(MiB))
	}
	a, e := m.stats()
	if e != nil {
		return e
	}
	ca, e := cpuStat()
	if e != nil {
		return e
	}
	t := time.Now()
	if !waitUntil(ctx, t.Add(2*time.Second)) {
		return ctx.Err()
	}
	b, e := m.stats()
	if e != nil {
		return e
	}
	cb, e := cpuStat()
	if e != nil {
		return e
	}
	d, e := diffDisk(a, b)
	if e != nil {
		return e
	}
	elapsed := time.Since(t).Seconds()
	busy := float64(d.BusyMS) / 1000 / elapsed * 100
	mbytes := float64(d.ReadBytes+d.WriteBytes) / 1e6 / elapsed
	cpu := cpuBusy(ca, cb)
	fmt.Printf("До теста: диск %.1f%% / %.2f МБ/с, CPU %.1f%%, доступная память %.0f МиБ\n", busy, mbytes, cpu, float64(mem)/float64(MiB))
	if busy > 20 || mbytes > 5 || cpu > 70 || cpu < 0 {
		return fmt.Errorf("роутер или диск уже занят; повторите в простой")
	}
	return nil
}

func identity(path string) (uint64, uint64, error) {
	s, e := os.Lstat(path)
	if e != nil {
		return 0, 0, e
	}
	if !s.IsDir() || s.Mode()&os.ModeSymlink != 0 {
		return 0, 0, fmt.Errorf("каталог не является обычной директорией")
	}
	v, ok := s.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, fmt.Errorf("неопознанная файловая система")
	}
	return uint64(v.Dev), uint64(v.Ino), nil
}
