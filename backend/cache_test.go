package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseUCIFileFastPath(t *testing.T) {
	rev := strings.Repeat("a", 32)
	prev := strings.Repeat("b", 32)
	raw := []byte("config client 'main'\n\toption previous '" + prev + "'\n\toption revision '" + rev + "'\n\toption host 'vps.example'\n\toption port '443'\n\toption listen '10808'\n\toption transport 'tcp'\n\toption obfs 'tls'\n")
	c, ok := parseUCIFile(raw)
	if !ok || c.Revision != rev || c.Previous != prev || c.Host != "vps.example" || c.Port != "443" || c.Listen != "10808" || c.Transport != "tcp" || c.Obfs != "tls" {
		t.Fatalf("unexpected parse result: ok=%v, cfg=%+v", ok, c)
	}
	badCases := []string{
		"# comment\n" + string(raw),
		string(raw) + "config extra 'x'\n",
		string(raw) + "\toption port '8443'\n",
		strings.ReplaceAll(string(raw), "443", "0443"),
		strings.ReplaceAll(string(raw), "vps.example", "bad'host"),
		"config client 'other'\n\toption revision '" + rev + "'\n",
	}
	for i, bad := range badCases {
		if _, ok := parseUCIFile([]byte(bad)); ok {
			t.Fatalf("case %d should fall back to uci show", i)
		}
	}
}

func TestCachedVersion(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	bin := filepath.Join(dir, "yamabiko")
	if err := os.WriteFile(bin, []byte("v1"), 0755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	probe := func() string {
		calls++
		if calls == 1 {
			return "301.01"
		}
		return "310.29"
	}
	if got := cachedVersion(cache, bin, probe); got != "301.01" || calls != 1 {
		t.Fatalf("expected initial probe 301.01, got %q (%d)", got, calls)
	}
	if got := cachedVersion(cache, bin, probe); got != "301.01" || calls != 1 {
		t.Fatalf("expected cache hit 301.01, got %q (%d)", got, calls)
	}
	// Replacing binary contents/size/mtime invalidates the cache.
	if err := os.WriteFile(bin, []byte("v2-longer"), 0755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(bin, now, now)
	if got := cachedVersion(cache, bin, probe); got != "310.29" || calls != 2 {
		t.Fatalf("expected invalidated probe 310.29, got %q (%d)", got, calls)
	}
	// Empty probe result must not be cached.
	bin2 := filepath.Join(dir, "missing-ver")
	_ = os.WriteFile(bin2, []byte("x"), 0755)
	emptyCalls := 0
	if got := cachedVersion(cache, bin2, func() string { emptyCalls++; return "" }); got != "" || emptyCalls != 1 {
		t.Fatal("unexpected empty probe behavior")
	}
	if got := cachedVersion(cache, bin2, func() string { emptyCalls++; return "301.01" }); got != "301.01" || emptyCalls != 2 {
		t.Fatal("empty probe should not have been cached")
	}
}

func makeBenchLibrary(tb testing.TB, dir string) {
	tb.Helper()
	var b library
	for i := 0; i < manualLimit; i++ {
		c := example()
		c.Host = fmt.Sprintf("m%d.example.org", i)
		if err := b.add(profile{Name: fmt.Sprintf("Manual %d", i), Config: c, Password: "secret"}); err != nil {
			tb.Fatal(err)
		}
	}
	var remotes []profile
	for i := 0; i < 48; i++ {
		c := example()
		c.Host = fmt.Sprintf("r%d.example.org", i)
		remotes = append(remotes, profile{Name: fmt.Sprintf("Remote %d", i), Config: c, Password: "secret"})
	}
	if err := b.replaceRemote("https://sub.example.org/list", remotes); err != nil {
		tb.Fatal(err)
	}
	if err := b.store(dir); err != nil {
		tb.Fatal(err)
	}
}

func TestCachedLibrarySummary(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	if gen, n, hasErr := cachedLibrarySummary(cache, dir); gen != "" || n != 0 || hasErr {
		t.Fatalf("missing library mismatch: %q %d %v", gen, n, hasErr)
	}
	makeBenchLibrary(t, dir)
	gen1, n1, err1 := cachedLibrarySummary(cache, dir)
	if err1 || n1 != 80 || !revisionPattern.MatchString(gen1) {
		t.Fatalf("first read mismatch: %q %d %v", gen1, n1, err1)
	}
	// Cache hit with valid file.
	gen2, n2, err2 := cachedLibrarySummary(cache, dir)
	if err2 || gen2 != gen1 || n2 != 80 {
		t.Fatalf("cache hit mismatch: %q %d %v", gen2, n2, err2)
	}
	// Corrupt file invalidates cache and reports error.
	path := filepath.Join(dir, libraryFile)
	_ = os.WriteFile(path, []byte("{corrupt"), 0600)
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, future, future)
	if _, _, hasErr := cachedLibrarySummary(cache, dir); !hasErr {
		t.Fatal("expected library error after corruption")
	}
}

func TestCachedVerifyScope(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	cfg := filepath.Join(dir, "test.yaml")
	script := filepath.Join(dir, "adapter.rb")
	_ = os.WriteFile(cfg, []byte("proxies: []\n"), 0600)
	_ = os.WriteFile(script, []byte("# adapter\n"), 0600)
	calls := 0
	run := func() (string, error) {
		calls++
		return "", nil
	}
	if ok, msg := cachedVerifyScope(cache, cfg, script, "Parent", "10808", "", run); !ok || msg != "" || calls != 1 {
		t.Fatalf("initial verify mismatch: %v %q %d", ok, msg, calls)
	}
	if ok, _ := cachedVerifyScope(cache, cfg, script, "Parent", "10808", "", run); !ok || calls != 1 {
		t.Fatalf("expected cache hit, calls=%d", calls)
	}
	if ok, _ := cachedVerifyScope(cache, cfg, script, "Other", "10808", "", run); !ok || calls != 2 {
		t.Fatalf("parent change should invalidate cache, calls=%d", calls)
	}
	_ = os.WriteFile(cfg, []byte("proxies: [a]\n"), 0600)
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(cfg, future, future)
	if ok, _ := cachedVerifyScope(cache, cfg, script, "Other", "10808", "", run); !ok || calls != 3 {
		t.Fatalf("config change should invalidate cache, calls=%d", calls)
	}
}

func BenchmarkReadLibraryFull(b *testing.B) {
	dir := b.TempDir()
	makeBenchLibrary(b, dir)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := readLibrary(dir); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCachedLibrarySummaryHit(b *testing.B) {
	dir := b.TempDir()
	cache := filepath.Join(dir, "cache")
	makeBenchLibrary(b, dir)
	cachedLibrarySummary(cache, dir)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, n, hasErr := cachedLibrarySummary(cache, dir); hasErr || n != 80 {
			b.Fatal(n, hasErr)
		}
	}
}

func BenchmarkParseUCIFile(b *testing.B) {
	raw := []byte("config client 'main'\n\toption revision '" + strings.Repeat("a", 32) + "'\n\toption host 'vps.example'\n\toption port '443'\n\toption listen '10808'\n\toption transport 'tcp'\n\toption obfs 'tls'\n")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := parseUCIFile(raw); !ok {
			b.Fatal("parse failed")
		}
	}
}

func BenchmarkVerifyScopeCacheHit(b *testing.B) {
	dir := b.TempDir()
	cache := filepath.Join(dir, "cache")
	cfg := filepath.Join(dir, "test.yaml")
	script := filepath.Join(dir, "adapter.rb")
	_ = os.WriteFile(cfg, []byte("proxies: []\n"), 0600)
	_ = os.WriteFile(script, []byte("# adapter\n"), 0600)
	cachedVerifyScope(cache, cfg, script, "Parent", "10808", "", func() (string, error) { return "", nil })
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if ok, _ := cachedVerifyScope(cache, cfg, script, "Parent", "10808", "", func() (string, error) { b.Fatal("unexpected miss"); return "", nil }); !ok {
			b.Fatal("unexpected fail")
		}
	}
}
