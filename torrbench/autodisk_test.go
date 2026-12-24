package main

import "testing"

func TestAutoDiskSettings(t *testing.T) {
	s, e := parseCacheSettings([]byte("{\"UseDisk\":true,\"TorrentsSavePath\":\"/tmp/mnt/DISK/tscashe\",\"CacheSize\":1073741824,\"ignored\":33}"))
	if e != nil || !s.UseDisk || s.Path != "/tmp/mnt/DISK/tscashe" || s.Size != GiB {
		t.Fatalf("%+v %v", s, e)
	}
	if _, e := parseCacheSettings([]byte("{\"UseDisk\":\"true\"}")); e == nil {
		t.Fatal("bad bool accepted")
	}
	if _, e := parseCacheSettings([]byte("{}")); e == nil {
		t.Fatal("missing field accepted")
	}
}
func TestBackingMountAndOptions(t *testing.T) {
	optBind := Mount{Point: "/opt", Root: "/entware", Major: 8, Minor: 1, Device: "sda1"}
	usb1 := Mount{Point: "/tmp/mnt/ONE", Root: "/", Major: 8, Minor: 1, Device: "sda1"}
	usb2 := Mount{Point: "/tmp/mnt/TWO", Root: "/", Major: 8, Minor: 17, Device: "sdb1"}
	all := []Mount{usb1, usb2}
	o, ok := backingMount(optBind, all)
	if !ok || o.Point != usb1.Point {
		t.Fatal("bind backing mount not identified")
	}
	cache, ok := backingMount(usb2, all)
	if !ok || cache.Point != usb2.Point {
		t.Fatal("cache disk not identified")
	}
	opts := diskOptions(all, cache, true, o, true)
	if len(opts) != 2 || opts[0].Mount.Point != usb2.Point || opts[1].Mount.Point != usb1.Point || !opts[0].Preferred {
		t.Fatalf("%+v", opts)
	}
	opts = diskOptions(all, Mount{}, false, o, true)
	if len(opts) != 2 || opts[0].Mount.Point != usb1.Point {
		t.Fatal("Entware fallback not preferred")
	}
	alias := usb1
	alias.Point = "/tmp/mnt/ALIAS"
	if _, ok := backingMount(optBind, append(all, alias)); ok {
		t.Fatal("ambiguous device guessed")
	}
	if isDiskName("mmcblk0p1") || keeneticVolume("/tmp") || keeneticVolume("/tmp/mnt/ONE/tscashe") {
		t.Fatal("unsafe/internal paths accepted")
	}
}
