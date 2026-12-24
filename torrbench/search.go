package main

import (
	"fmt"
	"sort"
	"time"
)

// Rates are half-Mbit/s units: 5 units = 2.5 Mbit/s.
type Rate int

func (r Rate) Mbps() float64        { return float64(r) / 2 }
func (r Rate) BytesPerSec() float64 { return r.Mbps() * 1e6 / 8 }
func (r Rate) String() string       { return fmt.Sprintf("%g", r.Mbps()) }

type Mode string

const HDD Mode = "hdd"
const SSD Mode = "ssd"

func maxRate(m Mode) Rate {
	if m == SSD {
		return 2560
	}
	return 1280
}
func tolerance(m Mode, lower Rate) Rate {
	if m == HDD || lower.Mbps() < 100 {
		return 5
	}
	if lower.Mbps() < 250 {
		return 10
	}
	if lower.Mbps() < 500 {
		return 20
	}
	return 40
}

func ladder(cap Rate) []Rate {
	all := []Rate{40, 80, 120, 160, 320, 640, 1280, 2560}
	var out []Rate
	for _, r := range all {
		if r < cap {
			out = append(out, r)
		} else {
			break
		}
	}
	return append(out, cap)
}

type Verdict int

const (
	Unknown Verdict = iota
	Pass
	Fail
)

func (v Verdict) String() string {
	switch v {
	case Pass:
		return "PASS"
	case Fail:
		return "FAIL"
	default:
		return "НЕОПРЕДЕЛЕНО"
	}
}

type SearchResult struct {
	Lower, Upper          Rate
	Passes                []Rate
	Unstable, Interrupted bool
	AtCap                 bool
	Tests                 int
}

// Retry each failed short probe once. A discordant repeat is never a new lower bound.
// Unknown is not treated as physical disk failure.
func search(mode Mode, cap Rate, probe func(Rate, bool) Verdict) SearchResult {
	res := SearchResult{}
	test := func(r Rate) Verdict {
		res.Tests++
		first := probe(r, false)
		if first != Fail {
			return first
		}
		res.Tests++
		repeat := probe(r, true)
		if repeat == Unknown {
			return Unknown
		}
		if repeat == Pass {
			res.Unstable = true
		}
		return Fail // conservative: a single failure cannot establish a stable pass
	}
	record := func(r Rate, v Verdict) {
		switch v {
		case Pass:
			res.Lower = r
			res.Passes = append(res.Passes, r)
		case Fail:
			res.Upper = r
		case Unknown:
			res.Interrupted = true
		}
	}
	for _, r := range ladder(cap) {
		v := test(r)
		record(r, v)
		if v != Pass {
			break
		}
		if r == cap {
			res.AtCap = true
			return res
		}
	}
	if res.Interrupted || res.Upper == 0 {
		return res
	}
	for res.Upper-res.Lower > tolerance(mode, res.Lower) {
		step := tolerance(mode, res.Lower)
		mid := res.Lower + (res.Upper-res.Lower)/2
		// Align to the current step while guaranteeing a strictly interior point.
		mid = (mid / step) * step
		if mid <= res.Lower {
			mid = res.Lower + step
		}
		if mid >= res.Upper {
			break
		}
		v := test(mid)
		record(mid, v)
		if v == Unknown {
			break
		}
	}
	sort.Slice(res.Passes, func(i, j int) bool { return res.Passes[i] < res.Passes[j] })
	return res
}

func roundPeriod(d time.Duration) time.Duration {
	const p = 10 * time.Second
	if d <= 0 {
		return p
	}
	return ((d + p - 1) / p) * p
}
func confirmDuration(cacheBytes, pieceBytes int64, r Rate, min time.Duration) time.Duration {
	if r <= 0 {
		return 0
	}
	// A full extra piece makes the two-cycle requirement robust to integer rounding.
	need := time.Duration(float64(2*cacheBytes+pieceBytes) / r.BytesPerSec() * float64(time.Second))
	if need < min {
		need = min
	}
	return roundPeriod(need)
}

// Inverse of a 10-second VBR workload: 3 seconds at 2x, then 7 at 4/7x.
// Total bytes in a period = average bitrate * 10 seconds.
func mediaDue(bytes int64, r Rate) time.Duration {
	if bytes <= 0 {
		return 0
	}
	x := float64(bytes) / r.BytesPerSec() // equivalent seconds at the average rate
	periods := int64(x / 10)
	remainder := x - float64(periods)*10
	secs := float64(periods) * 10
	if remainder <= 6 {
		secs += remainder / 2
	} else {
		secs += 3 + (remainder-6)*7/4
	}
	return time.Duration(secs * float64(time.Second))
}

func plannedPieces(r Rate, d time.Duration, piece int64) int64 {
	// All pieces are full-sized. Round up to avoid silently reducing a short probe's load.
	target := r.BytesPerSec() * d.Seconds() / float64(piece)
	n := int64(target)
	if float64(n) < target {
		n++
	}
	if n < 1 {
		n = 1
	}
	return n
}
