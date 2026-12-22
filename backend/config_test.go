package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func example() Settings {
	return Settings{Host: "vps.example.org", Port: "15300", Listen: "10808"}
}

func TestRender(t *testing.T) {
	c := example()
	b, err := c.render(`secret"#\part`)
	if err != nil {
		t.Fatal(err)
	}
	want := `server = "vps.example.org:15300"
password = "secret\"#\\part"
socks-listen = "127.0.0.1:10808"
`
	if string(b) != want {
		t.Fatal("default keys or escaping changed")
	}
	c.Host = "2001:db8::1"
	c.Transport = "tcp"
	c.SNI = "vps.example.org"
	c.Obfs = "tls"
	c.FEC = "true"
	c.TCP = "true"
	c.UDP = "false"
	b, err = c.render("test password")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`server = "[2001:db8::1]:15300"`, `transport = "tcp"`, `tcp-sni = "vps.example.org"`, "[obfs]\nenabled = true\nprefix = \"tls\"", "[fec]\nenabled = true", "[streams]\ntcp = true\nudp = false"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("missing %s", s)
		}
	}
}

func TestRejectInvalid(t *testing.T) {
	for _, edit := range []func(*Settings){
		func(c *Settings) { c.Host = "127.0.0.1" }, func(c *Settings) { c.Host = "::ffff:127.0.0.1" },
		func(c *Settings) { c.Host = "1.2.3.999" }, func(c *Settings) { c.Port = "65536" },
		func(c *Settings) { c.Listen = "80" }, func(c *Settings) { c.Host = "host'\noption foo" },
		func(c *Settings) { c.Paths = "17" }, func(c *Settings) { c.SNI = "host" },
		func(c *Settings) { c.Transport = "tcp"; c.Paths = "2" }, func(c *Settings) { c.Obfs = "unknown" },
		func(c *Settings) { c.UDP = "true\n[control]" }, func(c *Settings) { c.Transport = "faketcp" },
	} {
		c := example()
		edit(&c)
		if _, err := c.render("pw"); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	for _, pw := range []string{"", "  ", "one\ntwo", strings.Repeat("z", 1025)} {
		if _, err := example().render(pw); err == nil {
			t.Error("accepted invalid password")
		}
	}
}

func TestAtomicConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tsubasa")
	secrets := filepath.Join(dir, "private")
	var old saved
	for _, pw := range []string{"first-secret", "second-secret", "third-secret"} {
		if err := persist(path, secrets, old, example(), pw); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("secret")) {
			t.Fatal("unsafe UCI")
		}
		// Model `uci show tsubasa.main` for the restricted tokens we emit.
		show := "tsubasa.main=client\n"
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "\toption ") {
				k, v, _ := strings.Cut(line[8:], " ")
				show += "tsubasa.main." + k + "=" + v + "\n"
			}
		}
		current, err := parseUCI([]byte(show))
		if err != nil || current.Settings != example() {
			t.Fatal("UCI mismatch", err)
		}
		secret, err := os.ReadFile(filepath.Join(secrets, current.Revision))
		if err != nil || string(secret) != pw {
			t.Fatal("wrong generation")
		}
		if old.Revision != "" {
			previous, err := current.previous(secrets)
			if err != nil || previous != old {
				t.Fatal("rollback unavailable")
			}
		}
		if old.Previous != "" {
			if _, err := os.Stat(filepath.Join(secrets, old.Previous)); !os.IsNotExist(err) {
				t.Fatal("expired secret not removed")
			}
		}
		old = current
		if err := persist(path, secrets, old, example(), ""); err == nil {
			t.Fatal("invalid update accepted")
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(data, after) {
			t.Fatal("invalid update replaced good config")
		}
	}
}

func TestSOCKSHandshake(t *testing.T) {
	for _, method := range []byte{0, 255} {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var buf [3]byte
			if _, err = io.ReadFull(conn, buf[:]); err == nil && buf == [3]byte{5, 1, 0} {
				conn.Write([]byte{5, method})
			}
		}()
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		ok := socksReady(port)
		ln.Close()
		if ok != (method == 0) {
			t.Fatalf("incorrect result for method %d", method)
		}
	}
}
