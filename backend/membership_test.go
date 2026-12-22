package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestIsolationScope(t *testing.T) {
	names := []string{"speed", "GLOBAL"}
	scope := isolationScope(names)
	if scope == "" || isolationScope(nil) != "" || isolationScope([]string{"GLOBAL", "speed"}) != scope || names[0] != "speed" {
		t.Fatal("invalid automatic group scope")
	}
	if isolationScope([]string{"other", "GLOBAL"}) == scope {
		t.Fatal("a different automatic group must require confirmation")
	}
	c := linkState{Parent: "parent", Port: "10808", Revision: "1"}
	before := previewToken("test.yaml", nil, c)
	c.Isolation = scope
	if previewToken("test.yaml", nil, c) == before {
		t.Fatal("unscoped preview token accepted")
	}
}

// Never pass router profiles here. The only endpoints and the ephemeral
// controller are loopback, with no external providers, TUN or system proxy.
const membershipFixture = `mode: rule
proxies:
  - {name: a, type: socks5, server: 127.0.0.1, port: 20001}
  - {name: b, type: socks5, server: 127.0.0.1, port: 20002}
  - {name: 'TS · 自建 VPS backup', type: socks5, server: 127.0.0.1, port: 20003}
proxy-groups:
  - {name: parent, type: select, proxies: [b, a, DIRECT]}
  - {name: everything, type: select, include-all: true}
  - {name: speed, type: url-test, include-all: true, url: 'http://127.0.0.1:20001/check', interval: 0}
  - {name: filtered, type: select, include-all-proxies: true, filter: '^TS|a', proxies: [DIRECT]}
  - {name: excluded, type: select, include-all: true, exclude-filter: '(?i)^b$|^never$', proxies: [parent]}
  - {name: empty, type: select, include-all: true, filter: '^TS · 自建 VPS$'}
  - {name: GLOBAL, type: select, include-all: true, proxies: [parent, everything, filtered]}
rules: ['MATCH,parent']
`

type groupMembers struct {
	All []string `json:"all"`
	Now string   `json:"now"`
}

func readTestGroups(t *testing.T, core string, data []byte) map[string]groupMembers {
	t.Helper()
	dir := t.TempDir()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	var id [24]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(id[:])
	path := filepath.Join(dir, "test.yaml")
	cfg := fmt.Sprintf("external-controller: %s\nsecret: '%s'\n", addr, key)
	if err := os.WriteFile(path, append([]byte(cfg), data...), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	cmd := exec.CommandContext(ctx, core, "-d", dir, "-f", path)
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for ctx.Err() == nil {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+addr+"/proxies", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := client.Do(req)
		if err != nil {
			time.Sleep(60 * time.Millisecond)
			continue
		}
		var result struct {
			Proxies map[string]groupMembers `json:"proxies"`
		}
		raw := json.RawMessage{}
		err = json.NewDecoder(res.Body).Decode(&raw)
		if err == nil {
			err = json.Unmarshal(raw, &result)
		}
		res.Body.Close()
		// The controller may answer HTTP 200 before its initial configuration
		// is published. Only retry a missing fixture, never incorrect membership.
		if _, ready := result.Proxies["parent"]; !ready && err == nil && res.StatusCode == 200 {
			time.Sleep(60 * time.Millisecond)
			continue
		}
		if res.StatusCode != 200 || err != nil || len(result.Proxies["parent"].All) != 3 && len(result.Proxies["parent"].All) != 4 {
			t.Fatalf("unexpected test controller response: %d, %v", res.StatusCode, err)
		}
		expected := "mismatch"
		if len(result.Proxies["parent"].All) == 4 {
			expected = "other"
		}
		if selection(raw, "parent") != expected {
			t.Fatal("runtime selection mismatch")
		}
		return result.Proxies
	}
	t.Fatal("local Mihomo test controller unavailable")
	return nil
}

func TestOfflineGroupMembership(t *testing.T) {
	core, ruby := os.Getenv("MIHOMO_TEST_BIN"), os.Getenv("RUBY_TEST_BIN")
	if core == "" || ruby == "" {
		t.Skip("set MIHOMO_TEST_BIN and RUBY_TEST_BIN for offline validation")
	}
	script, err := filepath.Abs("../root/usr/share/tsubasa/adapter.rb")
	if err != nil {
		t.Fatal(err)
	}
	v := validator{ruby, script, core, t.TempDir()}
	data := []byte(membershipFixture)
	before := readTestGroups(t, core, data)
	desired := linkState{Parent: "parent", Port: "10808"}
	var prev linkState
	for i := 0; i < 3; i++ {
		file, err := v.candidate(t.TempDir(), data, prev, desired)
		if err != nil || len(file.isolated) != 6 {
			t.Fatalf("isolation pass %d: %v, %v", i, file.isolated, err)
		}
		data = file.data
		prev = desired
		prev.Injected = true
	}
	after := readTestGroups(t, core, data)
	for _, name := range []string{"everything", "speed", "filtered", "excluded", "empty", "GLOBAL"} {
		if len(before[name].All) == 0 || !slices.Equal(before[name].All, after[name].All) {
			t.Fatalf("%s membership changed: %v => %v", name, before[name].All, after[name].All)
		}
	}
	if !slices.Equal(after["parent"].All, []string{"b", "a", "DIRECT", "Tsubasa"}) || before["parent"].Now != "b" || after["parent"].Now != "b" || !slices.Equal(after["Tsubasa"].All, []string{"TS · 自建 VPS"}) {
		t.Fatal("unexpected parent selection, order or child membership")
	}
}
