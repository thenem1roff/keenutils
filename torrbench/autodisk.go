package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type CacheSettings struct {
	UseDisk bool
	Path    string
	Size    int64
}

func parseCacheSettings(data []byte) (CacheSettings, error) {
	var v struct {
		UseDisk          *bool
		TorrentsSavePath string
		CacheSize        int64
	}
	if e := json.Unmarshal(data, &v); e != nil {
		return CacheSettings{}, e
	}
	if v.UseDisk == nil {
		return CacheSettings{}, fmt.Errorf("нет поля UseDisk")
	}
	return CacheSettings{*v.UseDisk, v.TorrentsSavePath, v.CacheSize}, nil
}
func readLocalCacheSettings() (CacheSettings, error) {
	// Read-only localhost request matching KeenUtils' existing API action.
	// No network discovery, no credentials, no proxy, no redirect, no SET.
	tr := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 1200 * time.Millisecond}).DialContext, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 1500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequest("POST", "http://127.0.0.1:8090/settings", bytes.NewBufferString("{\"action\":\"get\"}"))
	if e != nil {
		return CacheSettings{}, e
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := client.Do(req)
	if e != nil {
		return CacheSettings{}, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return CacheSettings{}, fmt.Errorf("локальный API HTTP %d", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil {
		return CacheSettings{}, e
	}
	if len(b) > 65536 {
		return CacheSettings{}, fmt.Errorf("неожиданно большой ответ")
	}
	return parseCacheSettings(b)
}
func keeneticVolume(point string) bool {
	const prefix = "/tmp/mnt/"
	if !strings.HasPrefix(point, prefix) {
		return false
	}
	v := strings.TrimPrefix(point, prefix)
	return v != "" && !strings.Contains(v, "/")
}
func sameMount(a, b Mount) bool {
	return a.Point != "" && b.Point != "" && a.Major == b.Major && a.Minor == b.Minor && a.Device == b.Device
}

// A bind-mounted /opt may refer to a subdirectory of the same block device.
// Use a verified physical volume root, preferring Keenetic's /tmp/mnt/<volume>.
// When two aliases are ambiguous, refuse to auto-select rather than guessing.
func backingMount(target Mount, mounts []Mount) (Mount, bool) {
	var external, roots []Mount
	for _, m := range mounts {
		if m.ReadOnly || !sameMount(target, m) {
			continue
		}
		if keeneticVolume(m.Point) {
			if target.Point == m.Point {
				return m, true
			}
			external = append(external, m)
		}
		if m.Root == "/" {
			roots = append(roots, m)
		}
	}
	if len(external) == 1 {
		return external[0], true
	}
	if len(external) > 1 {
		return Mount{}, false
	}
	for _, m := range roots {
		if m.Point == target.Point {
			return m, true
		}
	}
	if len(roots) == 1 {
		return roots[0], true
	}
	return Mount{}, false
}

type DiskOption struct {
	Mount     Mount
	Label     string
	Preferred bool
}

func diskOptions(all []Mount, cache Mount, cacheOK bool, opt Mount, optOK bool) []DiskOption {
	var out []DiskOption
	if cacheOK {
		label := " — диск кэша TorrServer (рекомендуемый)"
		if optOK && sameMount(cache, opt) {
			label = " — диск кэша TorrServer и Entware (рекомендуемый)"
		}
		out = append(out, DiskOption{cache, label, true})
	}
	if optOK && (!cacheOK || !sameMount(cache, opt)) {
		label := " — диск Entware"
		if !cacheOK {
			label += " (рекомендуемый)"
		}
		out = append(out, DiskOption{opt, label, true})
	}
	for _, m := range all {
		found := false
		for _, a := range out {
			if sameMount(m, a.Mount) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, DiskOption{m, "", false})
		}
	}
	return out
}
