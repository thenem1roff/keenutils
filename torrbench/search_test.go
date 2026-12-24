package main

import (
	"bufio"
	"math"
	"strings"
	"testing"
	"time"
)

func TestSearchThresholds(t *testing.T) {
	for _, tc := range []struct {
		m        Mode
		trueMbps int
	}{{HDD, 45}, {HDD, 65}, {HDD, 150}, {SSD, 400}, {SSD, 800}, {SSD, 1000}, {SSD, 1280}, {HDD, 7}} {
		limit := Rate(tc.trueMbps * 2)
		cap := maxRate(tc.m)
		ans := search(tc.m, cap, func(r Rate, retry bool) Verdict {
			if r <= limit {
				return Pass
			}
			return Fail
		})
		if ans.Lower > limit || ans.Lower > cap || ans.Interrupted {
			t.Fatalf("%v threshold %g -> %+v", tc.m, limit.Mbps(), ans)
		}
		if limit >= cap {
			if !ans.AtCap || ans.Lower != cap {
				t.Fatalf("cap %+v", ans)
			}
		} else {
			if ans.Upper <= limit || ans.Upper-ans.Lower > tolerance(tc.m, ans.Lower) {
				t.Fatalf("bad bracket %+v", ans)
			}
		}
		if ans.Tests > 40 {
			t.Fatalf("too many attempts: %+v", ans)
		}
	}
}
func TestUnknownAndInstability(t *testing.T) {
	s := search(HDD, 1280, func(r Rate, retry bool) Verdict {
		if r == 40 {
			return Pass
		}
		return Unknown
	})
	if !s.Interrupted || s.Lower != 40 || s.Upper != 0 {
		t.Fatalf("unknown treated as fail: %+v", s)
	}
	s = search(HDD, 1280, func(r Rate, retry bool) Verdict {
		if r < 80 {
			return Pass
		}
		if retry {
			return Pass
		}
		return Fail
	})
	if !s.Unstable || s.Lower >= 80 {
		t.Fatalf("unstable counted stable: %+v", s)
	}
}
func TestMediaAndConfirmation(t *testing.T) {
	r := Rate(160) // 80 Mbps = 10 MB/s
	want := []struct {
		b int64
		d time.Duration
	}{{0, 0}, {20000000, time.Second}, {60000000, 3 * time.Second}, {100000000, 10 * time.Second}, {140000000, 12 * time.Second}}
	for _, w := range want {
		if got := mediaDue(w.b, r); got != w.d {
			t.Fatalf("mediaDue(%d)=%v want %v", w.b, got, w.d)
		}
	}
	for _, r := range []Rate{40, 90, 100, 130, 300, 800, 1600, 2560} {
		d := confirmDuration(GiB, 2*MiB, r, 2*time.Minute)
		if d < 2*time.Minute || d%(10*time.Second) != 0 || plannedPieces(r, d, 2*MiB)*2*MiB < 2*GiB {
			t.Fatalf("bad confirm %s %v", r, d)
		}
		if math.Abs(mediaDue(int64(10*r.BytesPerSec()), r).Seconds()-10) > 1e-6 {
			t.Fatalf("not same average at %s", r)
		}
	}
	if d := confirmDuration(GiB, 2*MiB, Rate(100), 2*time.Minute); d != 350*time.Second {
		t.Fatalf("50Mbps expected 350s: %v", d)
	}
}
func TestMountParsing(t *testing.T) {
	r := bufio.NewScanner(strings.NewReader("1 0 0:27 / / rw - overlay overlay rw\n2 1 8:1 / /tmp/mnt/My\\040Disk rw - ext4 /dev/sda1 rw\n3 2 0:42 / /tmp/mnt/My\\040Disk/cache rw - tmpfs tmpfs rw\n"))
	m, e := parseMounts(r, "/tmp/mnt/My Disk/folder")
	if e != nil || m.Point != "/tmp/mnt/My Disk" || m.Major != 8 || m.Minor != 1 || m.FSType != "ext4" {
		t.Fatalf("mount %+v err %v", m, e)
	}
	r = bufio.NewScanner(strings.NewReader("1 0 8:1 / /tmp/mnt/a ro - ext4 /dev/sda1 rw\n"))
	m, e = parseMounts(r, "/tmp/mnt/a")
	if e != nil || !m.ReadOnly {
		t.Fatal("read-only not detected")
	}
	if isAllowedFS("tmpfs") || isAllowedFS("overlay") || isAllowedFS("nfs") || isDiskName("loop0") || isDiskName("zram0") || isDiskName("ram0") {
		t.Fatal("unsafe storage allowed")
	}
	if d, e := diffDisk(DiskStat{5, 6, 7}, DiskStat{4, 6, 7}); e == nil {
		t.Fatalf("negative disk stats: %+v", d)
	}
	if verifiedIO(DiskStat{0, 500, 0}, 100, 100) || verifiedIO(DiskStat{100, 0, 0}, 100, 100) || !verifiedIO(DiskStat{100, 100, 0}, 100, 100) {
		t.Fatal("unverified block stats accepted")
	}
	if _, e := lookupMount("/"); e == nil {
		t.Fatal("system root accepted")
	}
}
