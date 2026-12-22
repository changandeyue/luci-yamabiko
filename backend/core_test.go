package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestCoreTargets(t *testing.T) {
	if !compatible("1.0.0-rc.2.5") || !compatible("301.01") || coreTarget(supported) != "" || coreTarget(core310) != "" || coreTarget(core301) != "" {
		t.Fatal("unexpected target selection")
	}
	for _, s := range []string{"", "unknown", "301.1", "301.01-1", "301.01\n", "--force-overwrite", "../x.ipk"} {
		if compatible(s) || coreArgs("dir", s, coreSwitch, false) != nil {
			t.Fatalf("accepted %q", s)
		}
		if _, err := coreInstall(supported, s); err == nil {
			t.Fatal("invalid input must fail before running a command")
		}
	}
}

func TestCoreRegistration(t *testing.T) {
	if !noCoreRegistration([]byte("{ }\n")) {
		t.Fatal("empty service list")
	}
	for _, s := range []string{"", "null", "[]", "broken", `{"tsubasa":{}}`,
		`{"tsubasa":{"instances":{"main":{"running":false}}}}`, `{"tsubasa":{"instances":{"guard":{"pid":2}}}}`} {
		if noCoreRegistration([]byte(s)) {
			t.Fatalf("treated %q as fully stopped", s)
		}
	}
}

func TestCoreArgs(t *testing.T) {
	old := filepath.Join("private", "yamabiko_1.0.0-rc.2.5-1_x86_64.ipk")
	newer := filepath.Join("private", "yamabiko_301.01-1_x86_64.ipk")
	for _, tc := range []struct {
		version string
		step    coreStep
		want    []string
	}{
		{core301, corePrecheck, []string{"--noaction", "install", newer}},
		{core301, coreSwitch, []string{"install", newer}},
		{supported, corePrecheck, []string{"--noaction", "--force-downgrade", "install", old}},
		{supported, coreSwitch, []string{"--force-downgrade", "install", old}},
		{supported, coreRestore, []string{"--force-downgrade", "--force-reinstall", "install", old}},
		{core301, coreRestore, []string{"--force-reinstall", "install", newer}},
	} {
		if got := coreArgs("private", tc.version, tc.step, tc.version == supported); !slices.Equal(got, tc.want) {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestCorePrivateCopy(t *testing.T) {
	source, dir := t.TempDir(), t.TempDir()
	digest := sha256.Sum256([]byte("trusted"))
	p := corePackage{supported, hex.EncodeToString(digest[:])}
	path := filepath.Join(source, p.filename())
	if checkCorePackage(p, source, "") {
		t.Fatal("accepted missing file")
	}
	if err := os.WriteFile(path, []byte("trusted"), 0600); err != nil {
		t.Fatal(err)
	}
	if !checkCorePackage(p, source, "") || !checkCorePackage(p, source, dir) {
		t.Fatal("rejected valid IPK")
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if checkCorePackage(p, source, "") || checkCorePackage(p, source, t.TempDir()) || !checkCorePackage(p, dir, "") {
		t.Fatal("accepted tampering or staged copy was not isolated")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if checkCorePackage(p, source, "") {
		t.Fatal("accepted directory")
	}
	t.Run("symlink", func(t *testing.T) {
		links := t.TempDir()
		if err := os.Symlink(filepath.Join(dir, p.filename()), filepath.Join(links, p.filename())); err != nil {
			t.Skip("host does not allow symlinks")
		}
		if checkCorePackage(p, links, "") {
			t.Fatal("accepted symlink to trusted IPK")
		}
	})
}

func TestCoreBuiltPins(t *testing.T) {
	dist := filepath.Join("..", "dist")
	for _, p := range corePackages {
		t.Run(p.version, func(t *testing.T) {
			if _, err := os.Lstat(filepath.Join(dist, p.filename())); os.IsNotExist(err) {
				t.Skip("build the core packages first")
			}
			if !checkCorePackage(p, dist, "") {
				t.Fatal("built IPK does not match trusted pin")
			}
		})
	}
}

func TestCoreTransaction(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		stopped, precheck, install, restore bool
		steps                               int
	}{
		{"precheck failed", true, false, true, true, 1},
		{"registered during precheck", false, true, true, true, 1},
		{"success", true, true, true, true, 2},
		{"failed and restored", true, true, false, true, 3},
		{"failed and restore unconfirmed", true, true, false, false, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, pair := range [][2]string{{supported, core301}, {core310, supported}, {core301, core310}} {
				current, target := pair[0], pair[1]
				calls := 0
				var last time.Duration
				r, err := applyCore(current, target, func() bool { return tc.stopped }, func(v string, step coreStep, budget time.Duration) bool {
					want := target
					if step == coreRestore {
						want = current
					}
					if int(step) != calls || v != want || budget <= last || budget >= 20*time.Second {
						t.Fatal("unexpected operation", step, v, budget)
					}
					calls++
					last = budget
					return [...]bool{tc.precheck, tc.install, tc.restore}[step]
				})
				if calls != tc.steps || (err == nil) != (tc.steps == 2) || (err == nil && r["ok"] != true) {
					t.Fatal("unexpected outcome", calls, r, err)
				}
			}
		})
	}
}

func TestCoreTargetSameLineOnly(t *testing.T) {
	original := corePackages
	t.Cleanup(func() { corePackages = original })
	corePackages = []corePackage{{version: "301.01"}, {version: "301.02"}, {version: "301.03"}, {version: "310.29"}}
	if coreTarget("301.01") != "301.03" || coreTarget("301.03") != "" || coreTarget("unknown") != "" {
		t.Fatal("wrong default release line")
	}
	if checkCoreFiles(t.TempDir(), "unknown", "other") {
		t.Fatal("unknown package pair accepted")
	}
}
