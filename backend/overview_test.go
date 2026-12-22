package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessCounters(t *testing.T) {
	c := parseCounters("Name:\tyamabiko\nPid: 33\nVmRSS:\t2048 kB\nThreads: 7\n")
	if len(c) != 2 || c["rssKiB"] != uint64(2048) || c["threads"] != uint64(7) {
		t.Fatal(c)
	}
	if processCounters(0) != nil || len(parseCounters("VmRSS: 42 MB\nThreads: -1\nThreads:\n")) != 0 {
		t.Fatal("invalid counters must be unavailable")
	}
}

func TestRollbackPreview(t *testing.T) {
	dir := t.TempDir()
	old := saved{Settings: example(), Previous: strings.Repeat("a", 32), Revision: strings.Repeat("b", 32)}
	prev := saved{Settings: example(), Revision: old.Previous, Previous: strings.Repeat("c", 32)}
	prev.Listen = "12000"
	if _, err := rollbackPreview(old, old.Revision, dir); err == nil {
		t.Fatal("missing backup accepted")
	}
	data, _ := json.Marshal(prev)
	if err := os.WriteFile(filepath.Join(dir, prev.Revision+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := rollbackPreview(old, prev.Revision, dir); err == nil {
		t.Fatal("stale revision accepted")
	}
	r, err := rollbackPreview(old, old.Revision, dir)
	if err != nil || len(r) != 1 || r["config"] != prev.Settings {
		t.Fatal("preview must contain only public settings", err)
	}
}
