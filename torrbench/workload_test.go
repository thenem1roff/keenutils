package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestSafetyAndDirectIO(t *testing.T) {
	base := t.TempDir()
	sentinel := filepath.Join(base, "keep.txt")
	if e := os.WriteFile(sentinel, []byte("do not remove"), 0600); e != nil {
		t.Fatal(e)
	}
	d, e := makeWorkDir(base)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if d.valid() {
			_ = d.cleanup()
		}
	}()
	model, e := newIO(d, 256*1024, 64*1024)
	if e != nil {
		t.Fatal(e)
	}
	if uintptr(unsafe.Pointer(&model.Writer[0]))%65536 != 0 || uintptr(unsafe.Pointer(&model.Reader[0]))%65536 != 0 {
		t.Fatal("unaligned buffers")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	n, e := model.write(ctx, 123)
	if e != nil {
		t.Fatalf("direct write: %v", e)
	}
	if n != model.Piece {
		t.Fatal(n)
	}
	n, e = model.read(ctx, 123)
	if e != nil || n != model.Piece {
		t.Fatalf("direct read: %d %v", n, e)
	}
	// Existing files may not be overwritten; O_EXCL must preserve contents.
	if _, e = model.write(ctx, 123); e == nil {
		t.Fatal("overwriting existing piece allowed")
	}
	if _, e = model.read(ctx, 123); e != nil {
		t.Fatal("failed collision removed existing piece")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, e = model.write(cancelled, 456); e == nil {
		t.Fatal("ignored cancellation")
	}
	if _, e = os.Stat(filepath.Join(d.Path, pieceName(456))); !os.IsNotExist(e) {
		t.Fatal("created piece after cancel")
	}
	if e = os.Symlink(sentinel, filepath.Join(d.Path, pieceName(789))); e != nil {
		t.Fatal(e)
	}
	if _, e = model.read(ctx, 789); e == nil {
		t.Fatal("symlink followed by direct read")
	}
	if e = d.cleanup(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(d.Path); !os.IsNotExist(e) {
		t.Fatal("temporary directory left")
	}
	b, e := os.ReadFile(sentinel)
	if e != nil || string(b) != "do not remove" {
		t.Fatal("neighbor modified")
	}
}
func TestCleanupRefusesUnknown(t *testing.T) {
	d, e := makeWorkDir(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	bad := filepath.Join(d.Path, "other.txt")
	if e = os.WriteFile(bad, []byte("unrelated"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = d.cleanup(); e == nil || !strings.Contains(e.Error(), "неизвестный") {
		t.Fatalf("unexpected %v", e)
	}
	if b, e := os.ReadFile(bad); e != nil || string(b) != "unrelated" {
		t.Fatal("unknown file deleted")
	}
}
func TestDirectTrial(t *testing.T) {
	// Only run the small integration test after explicit test harness opt-in.
	mountPath := os.Getenv("TORRBENCH_TEST_MOUNT")
	if mountPath == "" {
		t.Skip("cloud integration not requested")
	}
	m, e := lookupMount(mountPath)
	if e != nil {
		t.Fatal(e)
	}
	base := t.TempDir()
	d, e := makeWorkDir(base)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := d.cleanup(); e != nil {
			t.Error(e)
		}
	}()
	model, e := newIO(d, 256*1024, 64*1024)
	if e != nil {
		t.Fatal(e)
	}
	r := &Runner{Mount: m, IO: model, Capacity: 2 * MiB, Slots: 8, WriteBudget: 128 * MiB, Reserve: 64 * MiB, AllowIdleTorr: true}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if e = r.prepare(ctx); e != nil {
		t.Fatal(e)
	}
	x := r.trial(ctx, 40, 10*time.Second, false)
	printTrial(x)
	if x.V != Pass || !x.Verified || x.Read.Bytes != x.Planned || x.Write.Bytes != x.Planned {
		t.Fatalf("direct trial did not produce and consume expected bytes: %v %s", x.V, x.Reason)
	}
	f, e := os.ReadDir(d.Path)
	if e != nil {
		t.Fatal(e)
	}
	if int64(len(f)) != r.Slots || r.Next <= r.Slots {
		t.Fatalf("ring didn't rotate safely: %d/%d files, next=%d", len(f), r.Slots, r.Next)
	}
	// Safety: a too-small write budget rejects before submitting any work.
	r.WriteBudget = r.TotalWrite
	before := r.Next
	x = r.trial(ctx, 1280, 10*time.Second, false)
	if x.V != Unknown || r.Next != before {
		t.Fatal("write cap bypass")
	}
}
