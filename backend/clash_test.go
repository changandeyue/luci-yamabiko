package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestClashGuards(t *testing.T) {
	for _, name := range []string{"/tmp/test.yaml", "/etc/openclash/config/../test.yaml", "/etc/openclash/config/dir/test.yaml", "/etc/openclash/config/test.txt"} {
		if sourceName(name) != "" {
			t.Fatal("unexpected subscription path", name)
		}
	}
	if sourceName("/etc/openclash/config/测试 1.yaml") != "测试 1.yaml" {
		t.Fatal("incorrect source name")
	}
	if _, err := generate("/etc/openclash/config/test.yaml", &linkState{Source: "test.yaml"}); err == nil {
		t.Fatal("subscription write allowed")
	}
	if viaGateway("8.8.8.8 dev utun table 354", "8.8.8.8") || viaGateway("8.8.8.8 via 192.0.2.1 dev tun0", "8.8.8.8") || !viaGateway("8.8.8.8 via 192.0.2.1 dev eth1", "8.8.8.8") {
		t.Fatal("route check")
	}
	c := linkState{Parent: "A", Port: "10808", Revision: "first"}
	token := previewToken("a.yaml", []byte("a"), c)
	if previewToken("a.yaml", []byte("b"), c) == token {
		t.Fatal("stale preview accepted")
	}
	c.Parent = "B"
	if previewToken("a.yaml", []byte("a"), c) == token {
		t.Fatal("unconfirmed parent accepted")
	}
}

func TestOpenClashSafePaths(t *testing.T) {
	const line = "procd_set_param env SAFE_PATHS=/usr/share/openclash:/etc/ssl"
	if !declaresSafePaths("start_service() {\n   " + line + "\n}\n") {
		t.Fatal("missing standard OpenClash environment")
	}
	for _, other := range []string{"", "# " + line, line + ":/tmp", line + "; echo x", "procd_set_param env SAFE_PATHS=$paths"} {
		if declaresSafePaths(other) {
			t.Fatal("unexpected environment accepted")
		}
	}
}

func TestOfflineMihomo(t *testing.T) {
	core, ruby := os.Getenv("MIHOMO_TEST_BIN"), os.Getenv("RUBY_TEST_BIN")
	if core == "" || ruby == "" {
		t.Skip("set MIHOMO_TEST_BIN and RUBY_TEST_BIN for offline validation")
	}
	script, err := filepath.Abs("../root/usr/share/tsubasa/adapter.rb")
	if err != nil {
		t.Fatal(err)
	}
	v := validator{ruby, script, core, t.TempDir()}
	data := []byte(`mode: rule
proxies:
  - { name: existing, type: socks5, server: 127.0.0.1, port: 12345 }
proxy-groups:
  - { name: 我的选择, type: select, proxies: [existing, DIRECT] }
rules:
  - MATCH,我的选择
`)
	desired := linkState{Parent: "我的选择", Port: "10808"}
	var prev linkState
	for i := 0; i < 3; i++ {
		file, err := v.candidate(t.TempDir(), data, prev, desired)
		data = file.data
		if err != nil {
			t.Fatalf("generation %d: %v", i+1, err)
		}
		if bytes.Count(data, []byte("DIRECT")) != 1 || bytes.Contains(data, []byte("IP-CIDR")) || !bytes.Contains(data, []byte("MATCH,我的选择")) {
			t.Fatal("injection changed traffic policy")
		}
		if bytes.Count(data, []byte("Tsubasa")) != 2 || bytes.Count(data, []byte("TS · 自建 VPS")) != 2 {
			t.Fatal("duplicate injection")
		}
		prev = desired
		prev.Injected = true
	}
	if _, err = v.candidate(t.TempDir(), data, linkState{}, desired); err == nil {
		t.Fatal("unowned name collision accepted")
	}
	broken := bytes.Replace(data, []byte("MATCH,我的选择"), []byte("MATCH,missing"), 1)
	if _, err = v.candidate(t.TempDir(), broken, prev, desired); err == nil || err.Error() != "Mihomo 未通过配置检查，保留原配置" {
		t.Fatal("Mihomo did not reject an invalid rule", err)
	}
}
