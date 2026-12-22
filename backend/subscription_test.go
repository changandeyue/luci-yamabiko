package main

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSubscriptionHTTPS(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/forbidden", 302)
		case "/too-large":
			io.WriteString(w, strings.Repeat("x", subscriptionLimit+1))
		case "/ok":
			io.WriteString(w, "tsubasa://dummy-pass@one.example:443#Main\ntsubasa://dummy-pass@two.example:443#Backup")
		default:
			t.Error("unexpected redirect")
		}
	}))
	defer s.Close()
	// Only the response reader gets a test CA. Production fetch still rejects loopback.
	for _, path := range []string{"/ok", "/redirect", "/too-large"} {
		req, _ := http.NewRequest(http.MethodGet, s.URL+path+"?private-key", nil)
		nodes, _, err := readSubscriptionHTTP(req, s.Client().Transport.(*http.Transport))
		if path == "/ok" {
			if err != nil || len(nodes) != 2 {
				t.Fatal("valid HTTPS list rejected")
			}
		} else if err == nil || nodes != nil || strings.Contains(err.Error(), "private-key") {
			t.Fatal("bad HTTPS response accepted or disclosed")
		}
	}
}

func TestSubscriptionURLPolicy(t *testing.T) {
	for _, s := range []string{"https://sub.example.org/a%20b?t=a+b%23c", "https://sub.example.org:443", "https://8.8.8.8:443/list"} {
		if !subscriptionURL(s) {
			t.Errorf("rejected valid URL %q", s)
		}
	}
	for _, host := range []string{
		"", "localhost", "router.lan", "sub.localhost", "foo..example.org", "-bad.example.org", "example.org.",
		"example.org:", "example.org:0443", "example.org:80", "@example.org", "name:pass@example.org",
		"[::1]", "[::ffff:8.8.8.8]", "[2606:4700:4700::1111]", "[8.8.8.8]", "[example.org]",
		"127.1", "2130706433", "0177.0.0.1", "0x7f000001", "0x7f.0x0.0x0.0x1", "8.8.8.08", "8.8.8.8.",
		"0.1.2.3", "10.0.0.1", "100.64.0.1", "100.127.255.255", "127.0.0.1", "169.254.169.254",
		"172.31.0.1", "192.168.0.1", "192.0.0.9", "192.0.2.1", "192.88.99.1", "198.18.0.1", "198.19.255.254",
		"198.51.100.10", "203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
	} {
		if subscriptionURL("https://" + host + "/list") {
			t.Errorf("accepted host %q", host)
		}
	}
	for _, s := range []string{
		"http://example.org", "//example.org", "https:example.org", "https:///example.org",
		"https://example.org/#", "https://example.org?x=1#fragment", "https://example.org/a b",
		"https://example.org/\\list", "https://example.org/?x=%ZZ", "https://example.org/%0A", "https://example.org/\r\n",
	} {
		if subscriptionURL(s) {
			t.Errorf("accepted invalid URL %q", s)
		}
	}
	// Exercise only preflight rejection; no DNS or socket operations.
	if nodes, _, err := fetchSubscription("http://example.org/private-token"); nodes != nil || err == nil || strings.Contains(err.Error(), "private-token") {
		t.Fatal("unsafe preflight failure")
	}
}

func TestSubscriptionEncodings(t *testing.T) {
	text := "tsubasa://p%40ss:%3A+%2B%2F%23%2520@server.example.org:00443?transport=TCP&obfs=TLS&sni=TLS%2Eexample.org#%E6%9D%B1%E4%BA%AC%20A+B\r\n\r\n" +
		"tsubasa://凭据~~~@[2001:db8::1]:123?obfs=none&transport=udp\n" // force + or - in base64
	inputs := []string{text}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		encoded := enc.EncodeToString([]byte(text))
		inputs = append(inputs, encoded[:31]+"\r\n"+encoded[31:]+"\n")
	}
	for i, input := range inputs {
		nodes, _, err := parseSubscription([]byte(input))
		if err != nil || len(nodes) != 2 {
			t.Fatalf("input %d: expected two nodes: %v", i, err)
		}
		for _, node := range nodes {
			if !node.Remote || node.ID != "" || node.Config.Listen != "10808" {
				t.Fatal("incorrect subscription metadata")
			}
		}
		want := Settings{Host: "server.example.org", Port: "443", Listen: "10808", Transport: "tcp", Obfs: "tls", SNI: "TLS.example.org"}
		if nodes[0].Config != want || nodes[0].Password != "p@ss::++/#%20" || nodes[0].Name != "東京 A+B" {
			t.Fatal("incorrect URL decoding or settings")
		}
		if nodes[1].Config.Host != "2001:db8::1" || nodes[1].Config.Transport != "udp" || nodes[1].Password != "凭据~~~" ||
			nodes[1].Name == "" || strings.Contains(nodes[1].Name, "凭据") {
			t.Fatal("incorrect IPv6 address or unsafe default name")
		}
	}
}

func TestSubscriptionAtomicRejection(t *testing.T) {
	const valid = "tsubasa://private-token@server.example.org:443"
	for i, invalid := range []string{
		"not a link", "tsubasa://@host:123", "tsubasa://%20@host:123", "tsubasa://bad%zz@host:123",
		"tsubasa://%ff@host:123", "tsubasa://bad%0a@host:123", "tsubasa://a b@host:123", "tsubasa://a\\b@host:123",
		"tsubasa://a@b@host:123", "tsubasa://a@host:0", "tsubasa://a@host:65536", "tsubasa://a@[abc]:12",
		"tsubasa://a@127.0.0.1:123", "tsubasa://a@bad..host:123", "tsubasa://" + strings.Repeat("x", 1025) + "@host:123",
		valid + "/", valid + "?paths=2", valid + "?transport=auto", valid + "?obfs=enabled", valid + "?sni=example.org",
		valid + "?transport=tcp&sni=bad..host", valid + "?transport=udp&sni=example.org", valid + "?obfs=tls&%6fbfs=none",
		valid + "?transport=tcp&transport=tcp", valid + "?obfs=none&", valid + "?transport", valid + "?sni=%zz",
		valid + "#abc%00", valid + "#%0Aname", valid + "#%ff", valid + "#%GG", valid + "#%E2%80%AEname",
		valid + "#" + strings.Repeat("界", 49), valid + "#private-token", valid + "#TSUBASA%3A%2F%2Fsecret",
		valid + "#https%3A%2F%2Fexample.org", "tsubasa://other@host:80#prefix-private-token",
		"tsubasa://a%40b@host:80#a%2540b", valid + "#tsubasa%253A%252F%252Fsecret",
	} {
		got, _, err := parseSubscription([]byte(valid + "\n" + invalid))
		if got != nil || err == nil || strings.Contains(err.Error(), "private-token") || strings.Contains(err.Error(), "tsubasa://") {
			t.Errorf("case %d: expected rejection without nodes or input details", i)
		}
	}
}

func TestSubscriptionBounds(t *testing.T) {
	line := "tsubasa://secret@example.org:123#" + strings.Repeat("界", 48) + "\n"
	for _, good := range []string{strings.Repeat(line, 48), line + strings.Repeat("\n", subscriptionLimit-len(line))} {
		if _, _, err := parseSubscription([]byte(good)); err != nil {
			t.Fatal("rejected boundary input", err)
		}
	}
	for _, bad := range []string{"", " \r\n", "bad-base64!", "YWJj", base64.StdEncoding.EncodeToString([]byte(line)) + "!",
		strings.Repeat(line, 49), line + strings.Repeat("\n", subscriptionLimit+1-len(line))} {
		if nodes, _, err := parseSubscription([]byte(bad)); nodes != nil || err == nil {
			t.Fatal("accepted malformed or oversized input")
		}
	}
}

func TestMixedSubscription(t *testing.T) {
	foreign := "ss://opaque#private name\r\nVMess://secret\nvless+tls://credential@example.org\n"
	valid := "tsubasa://secret@one.example:443#one\n"
	mixed := foreign + valid + "trojan://private\n" + valid
	for _, raw := range []string{mixed, "\uFEFF" + mixed, base64.StdEncoding.EncodeToString([]byte(mixed)), base64.RawURLEncoding.EncodeToString([]byte(mixed))} {
		nodes, skipped, err := parseSubscription([]byte(raw))
		if err != nil || len(nodes) != 2 || skipped != 4 || nodes[0].Name != "one" || nodes[1].Config.Host != "one.example" {
			t.Fatalf("mixed subscription: %d imported, %d skipped: %v", len(nodes), skipped, err)
		}
	}
	if nodes, n, err := parseSubscription([]byte(foreign)); err == nil || nodes != nil || n != 3 || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe empty replacement")
	}
	if nodes, n, err := parseSubscription([]byte(strings.Repeat(valid, 48) + foreign)); err != nil || len(nodes) != 48 || n != 3 {
		t.Fatal("other protocols consumed capacity")
	}
}
