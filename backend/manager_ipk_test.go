package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltManagerIdentity(t *testing.T) {
	path := filepath.Join("..", "dist", "luci-app-tsubasa_"+appVersion+"_x86_64.ipk")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if os.Getenv("REQUIRE_BUILT_MANAGER") == "1" {
			t.Fatal(err)
		}
		t.Skip("build the manager first")
	}
	if !managerIPK(path, appVersion) || managerIPK(path, "999.999.999-1") {
		t.Fatal("wrong version binding for real management package")
	}
	if managerIPK(filepath.Join("..", "dist", corePackages[0].filename()), appVersion) {
		t.Fatal("core mistaken for manager")
	}
}

func TestManagerMetadata(t *testing.T) {
	const version = "0.5.1-17"
	const valid = "Package: luci-app-tsubasa\nVersion: 0.5.1-17\nArchitecture: x86_64\nDescription: LuCI manager\n"
	if !managerMetadata(valid, version) {
		t.Fatal("valid control rejected")
	}
	for _, bad := range []string{"", valid + "Version: 0.5.1-17\n", valid + "package: other\n", strings.Replace(valid, "x86_64", "arm64", 1), strings.Replace(valid, "luci-app-tsubasa", "other", 1), strings.Replace(valid, "Version: "+version+"\n", "", 1)} {
		if managerMetadata(bad, version) {
			t.Fatalf("invalid metadata accepted: %q", bad)
		}
	}
}

func TestIPKMemberBounds(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"control", "./control"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: 2}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("ab")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int64{1, 8192} {
		if _, ok := ipkMember(bytes.NewReader(buf.Bytes()), "control", 128<<10, limit); ok {
			t.Fatal("oversized or duplicate control accepted")
		}
	}
}
