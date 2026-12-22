package main

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestManualExitVerdict(t *testing.T) {
	for _, tc := range []struct {
		body, host, want string
		trace            bool
	}{
		{"loc=DE\r\nip=1.1.1.1\r\n", "1.1.1.1", "match", true},
		{"8.8.8.8\n", "1.1.1.1", "different", false},
		{"8.8.8.8", "vps.example", "public", false},
		{"ip=1.1.1.1\nip=1.1.1.1", "1.1.1.1", "invalid", true},
		{"badip=1.1.1.1", "1.1.1.1", "invalid", true},
		{"198.18.2.3", "1.1.1.1", "invalid", false},
		{"10.0.0.1", "10.0.0.1", "invalid", false},
		{"<html>secret</html>", "vps.example", "invalid", false},
	} {
		if exitVerdict([]byte(tc.body), tc.trace, tc.host) != tc.want {
			t.Fatal(tc)
		}
	}
	r, err := call("exitCheck", strings.NewReader(`{"url":"https://invalid.example/"}`))
	if err != nil || r["state"] != "stale" {
		t.Fatal("missing revision accepted")
	}
}

func TestControllerSelection(t *testing.T) {
	const data = `{"proxies":{"父组":{"type":"Selector","all":["Tsubasa","hidden"],"now":"Tsubasa"},"Tsubasa":{"type":"Selector","now":"TS · 自建 VPS","all":["TS · 自建 VPS"]},"TS · 自建 VPS":{"type":"Socks5"}}}`
	for _, tc := range []struct{ src, want string }{
		{data, "selected"}, {strings.Replace(data, `"now":"Tsubasa"`, `"now":"hidden"`, 1), "other"},
		{strings.Replace(data, `"now":"Tsubasa"`, `"now":"missing"`, 1), "mismatch"},
		{strings.Replace(data, `["Tsubasa",`, `[`, 1), "mismatch"},
		{strings.Replace(data, "Socks5", "Http", 1), "mismatch"},
		{strings.Replace(data, `["TS · 自建 VPS"]`, `["TS · 自建 VPS","extra"]`, 1), "mismatch"},
		{strings.Replace(data, "Selector", "URLTest", 1), "mismatch"}, {"{}", "unknown"}, {data + "{}", "unknown"},
	} {
		if got := selection([]byte(tc.src), "父组"); got != tc.want {
			t.Fatal(got, tc.want)
		}
	}
}

func TestLocalControllerBoundary(t *testing.T) {
	var seen atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("bad request")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/unexpected", 302)
			return
		}
		fmt.Fprint(w, "12345")
	}))
	defer s.Close()
	_, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	for _, tc := range []struct {
		path  string
		allow bool
		want  string
	}{{"/redirect", true, "http"}, {"/big", true, "invalid"}, {"/wrong-owner", false, "failed"}} {
		c := localClient(port, 2*time.Second, func(net.Conn) bool { return tc.allow }, false)
		if data, code := limitedGET(c, s.URL+tc.path, "test-only", 4); data != nil || code != tc.want {
			t.Fatal(code)
		}
	}
	if seen.Load() != 2 {
		t.Fatal("followed redirect or sent to wrong owner")
	}
	const row = "0: 0100007F:1F90 0100007F:ABCD 01 0 0 0 0 0 1234\n"
	if peerSocket(strings.NewReader(row), "0100007F", 8080, 0xabcd) != "socket:[1234]" || peerSocket(strings.NewReader(row), "0100007F", 8080, 0xabce) != "" {
		t.Fatal("wrong accepted socket")
	}
}

// Terminate both requests in a fake SOCKS server. It never resolves a name
// or dials a destination. The test CA is trusted only by this client.
func TestExitOnlyViaSOCKS(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	defer cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	client := localClient(port, 3*time.Second, func(net.Conn) bool { return true }, true)
	cfg := client.Transport.(*http.Transport).TLSClientConfig
	if cfg.InsecureSkipVerify {
		t.Fatal("TLS disabled")
	}
	cfg.RootCAs = roots
	cfg.ServerName = "example.com"
	serve := func(conn net.Conn) {
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		read := func(n int) string {
			b := make([]byte, n)
			if _, e := io.ReadFull(conn, b); e != nil {
				return ""
			}
			return string(b)
		}
		if read(3) != "\x05\x01\x00" {
			return
		}
		conn.Write([]byte{5, 0})
		if read(3) != "\x05\x01\x00" {
			return
		}
		var target, body string
		switch read(1) {
		case "\x01":
			if read(4) != "\x01\x01\x01\x01" {
				return
			}
			target = "1.1.1.1/cdn-cgi/trace"
			body = "ip=8.8.8.8\nprivate=text"
		case "\x03":
			if read(1+len("api.ipify.org")) != "\x0dapi.ipify.org" {
				return
			}
			target = "api.ipify.org/"
			body = "8.8.8.8"
		default:
			return
		}
		if read(2) != "\x01\xbb" {
			return
		}
		conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 1})
		s := tls.Server(conn, cert.TLS)
		defer s.Close()
		r, e := http.ReadRequest(bufio.NewReader(s))
		if e != nil || r.Host+r.RequestURI != target || r.Header.Get("Authorization") != "" {
			return
		}
		fmt.Fprintf(s, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	}
	go func() {
		for range 2 {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	r := checkExits(client, "8.8.8.8")
	data, _ := json.Marshal(r)
	if strings.Count(string(data), `"match"`) != 2 || strings.Contains(string(data), "8.8.") || strings.Contains(string(data), "private") {
		t.Fatalf("bad results %s", data)
	}
}
