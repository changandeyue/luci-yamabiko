package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPrivateLibrary(t *testing.T) {
	dir := t.TempDir()
	b, e := readLibrary(dir)
	if e != nil || b.Generation != "" {
		t.Fatal("bad initial state")
	}
	cfg := Settings{Host: "example.org", Port: "443", Listen: "10808", Transport: "udp"}
	if e = b.add(profile{Name: "local", Config: cfg, Password: "local-secret"}); e != nil {
		t.Fatal(e)
	}
	one := b.Nodes[0].ID
	if e = b.store(dir); e != nil {
		t.Fatal(e)
	}
	initial := b.Generation
	remote, _, e := parseSubscription([]byte("tsubasa://private-pw@exit.example:443#Tokyo"))
	if e != nil {
		t.Fatal(e)
	}
	if e = b.replaceRemote("https://example.org/list?private-key", remote); e != nil {
		t.Fatal(e)
	}
	if e = b.store(dir); e != nil {
		t.Fatal(e)
	}
	restored, e := readLibrary(dir)
	if e != nil || len(restored.Nodes) != 2 || restored.Nodes[0].ID != one || restored.Nodes[1].Password != "private-pw" || restored.Generation == initial {
		t.Fatal("failed to round-trip")
	}
	cfg.Listen = "18081"
	v := libraryView(restored, saved{Settings: cfg, Revision: "test"}, "local-secret", true)
	rows := v["nodes"].([]response)
	if rows[0]["current"] != true || rows[1]["current"] != false || rows[1]["config"].(Settings).Listen != "18081" {
		t.Fatal("bad selection or listener")
	}
	data, _ := json.Marshal(v)
	for _, bad := range []string{"local-secret", "private-", "https://", "tsubasa://", "password"} {
		if strings.Contains(string(data), bad) {
			t.Fatal("secret in library reply")
		}
	}
	if e = restored.replaceRemote("https://example.org/list", nil); e == nil || len(restored.Nodes) != 2 {
		t.Fatal("empty subscription evicted active entries")
	}
	if e = restored.replaceRemote("", nil); e != nil || len(restored.Nodes) != 1 || restored.Nodes[0].ID != one || restored.URL != "" {
		t.Fatal("failed to detach")
	}
	path := filepath.Join(dir, libraryFile)
	if st, e := os.Stat(path); e != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal("file mode")
	}
	if os.WriteFile(path, []byte("{garbage"), 0600) != nil {
		t.Fatal("fixture")
	}
	if _, e := readLibrary(dir); e == nil {
		t.Fatal("corrupt library accepted")
	}
}

func TestProfileValidation(t *testing.T) {
	b := library{}
	p := profile{Name: "test", Config: Settings{Host: "example.com", Port: "443", Listen: "10808"}, Password: "key-v4"}
	for _, s := range []string{"", "https://test", "key-v4", "test\nother", strings.Repeat("名", 49)} {
		p.Name = s
		if b.add(p) == nil {
			t.Fatal("accepted invalid name")
		}
	}
	p.Name = "title"
	for i := 0; i <= manualLimit; i++ {
		if b.add(p) != nil {
			t.Fatal("fixture")
		}
	}
	if b.store(t.TempDir()) == nil {
		t.Fatal("accepted oversized library")
	}
}
