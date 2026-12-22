package main

import (
	"strings"
	"testing"
)

var demoGuard = guardSpec{"501", "8.8.8.8", "15300", "eth1"}

const nftGuardFixture = `table inet tsubasa_guard { # handle 77
	chain egress { # handle 1
		type filter hook output priority 301; policy accept;
		meta skuid 501 ip saddr 127.0.0.1 ip daddr 127.0.0.1 ct direction reply oifname "lo" counter packets 2 bytes 123 return comment "tsubasa:outer:v1" # handle 2
		meta skuid 501 ip daddr 8.8.8.8 tcp dport 15300 meta mark 0x00000000 oifname "eth1" counter packets 3 bytes 234 return comment "tsubasa:outer:v1" # handle 3
		meta skuid 501 ip daddr 8.8.8.8 udp dport 15300 meta mark 0x00000000 oifname "eth1" counter packets 4 bytes 345 return comment "tsubasa:outer:v1" # handle 4
		meta skuid 501 counter packets 5 bytes 456 drop comment "tsubasa:outer:v1" # handle 5
	}
}`

const nftOCFixture = `table inet fw4 { # handle 1
	chain openclash_output { # handle 10
		meta skuid 501 ip daddr 8.8.8.8 tcp dport 15300 counter packets 1 bytes 100 return comment "tsubasa:outer:v1" # handle 11
		ip protocol tcp redirect to :7890 # handle 12
	}
	chain openclash_mangle_output { # handle 20
		meta skuid 501 ip daddr 8.8.8.8 tcp dport 15300 counter packets 0 bytes 0 return comment "tsubasa:outer:v1" # handle 21
		meta skuid 501 ip daddr 8.8.8.8 udp dport 15300 counter packets 2 bytes 200 return comment "tsubasa:outer:v1" # handle 22
		meta mark set 0x00000123 # handle 23
	}
	chain openclash_output_v6 { # handle 30
		meta skuid 501 return # handle 31
	}
}`

func TestEndpointOnly(t *testing.T) {
	f := firewall{chains: map[string][]nftRule{"openclash_output": nil, "openclash_mangle_output": nil}}
	batch, err := f.plan(&demoGuard)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(batch, "insert rule") != 3 || strings.Count(batch, "meta mark 0 oifname \"eth1\"") != 2 || !strings.Contains(batch, "meta skuid 501 counter drop") || !strings.Contains(batch, "ct direction reply") {
		t.Fatal(batch)
	}
	for _, line := range strings.Split(batch, "\n") {
		if strings.HasPrefix(line, "insert rule") {
			if !strings.Contains(line, " meta skuid 501 ip daddr 8.8.8.8 ") || !strings.Contains(line, " dport 15300 counter return"+tag) || strings.Contains(line, "_v6") {
				t.Fatalf("unscoped: %s", line)
			}
		}
	}
	if strings.Contains(batch, "flush") || strings.Contains(batch, "DIRECT") || strings.Contains(batch, "add element") {
		t.Fatal(batch)
	}
	for _, host := range []string{"0.0.0.1", "198.18.0.3", "198.19.255.254", "192.168.1.1", "::ffff:1.1.1.1", "1.1.1.1;", "127.0.0.1", "100.64.0.1", "203.0.113.8", "240.0.0.9", "vps.example"} {
		g := demoGuard
		g.Host = host
		if _, err := f.plan(&g); err == nil {
			t.Fatal(host)
		}
	}
	for _, g := range []guardSpec{{"0", "8.8.8.8", "443", "eth1"}, {"1", "8.8.8.8", "443\n", "eth1"}, {"1", "8.8.8.8", "443", "eth1*"}} {
		if _, err := f.plan(&g); err == nil {
			t.Fatal(g)
		}
	}
}

func TestGuardReadbackAndOwnership(t *testing.T) {
	f := firewall{chains: map[string][]nftRule{}}
	if err := f.parseGuard(nftGuardFixture); err != nil || *f.guard != demoGuard || f.passed != 7 || f.blocked != 5 {
		t.Fatal(f, err)
	}
	if err := f.parseFW4(nftOCFixture); err != nil {
		t.Fatal(err)
	}
	if batch, err := f.plan(&demoGuard); err != nil || batch != "" {
		t.Fatal(batch, err)
	}
	batch, err := f.plan(nil)
	if err != nil || batch != "delete table inet tsubasa_guard\ndelete rule inet fw4 openclash_output handle 11\ndelete rule inet fw4 openclash_mangle_output handle 21\ndelete rule inet fw4 openclash_mangle_output handle 22\n" {
		t.Fatal(batch, err)
	}
	for _, change := range [][2]string{{"301;", "-200;"}, {" counter packets 5", " counter packets 5" + " invalid"}, {"drop comment", "return comment"}, {"udp dport 15300", "udp dport 22"}, {"ct direction reply", "ct direction original"}, {"meta mark 0x00000000", "meta mark 0x00000001"}, {"tsubasa:outer:v1", "other"}} {
		if err := f.parseGuard(strings.Replace(nftGuardFixture, change[0], change[1], 1)); err == nil {
			t.Fatal(change)
		}
	}
	if err := f.parseFW4(strings.Replace(nftOCFixture, "meta skuid 501 ", "", 1)); err == nil {
		t.Fatal("foreign rule claimed")
	}
}

func TestGuardRepairAfterReload(t *testing.T) {
	f := firewall{chains: map[string][]nftRule{}}
	if err := f.parseGuard(nftGuardFixture); err != nil {
		t.Fatal(err)
	}
	if err := f.parseFW4("table inet fw4 {\nchain openclash_mangle_output { # handle 13\nmeta mark set 0x00000001 # handle 14\n}\n}"); err != nil {
		t.Fatal(err)
	}
	batch, err := f.plan(&demoGuard)
	if err != nil || strings.Count(batch, "insert rule inet fw4 openclash_mangle_output") != 2 || strings.Contains(batch, "delete") || strings.Contains(batch, guardTable) {
		t.Fatal(batch, err)
	}
	moved := strings.Replace(nftOCFixture, "# handle 10\n", "# handle 10\n ip protocol tcp redirect to :7890 # handle 88\n", 1)
	if err := f.parseFW4(moved); err != nil {
		t.Fatal(err)
	}
	batch, err = f.plan(&demoGuard)
	if err != nil || !strings.HasPrefix(batch, "delete rule inet fw4 openclash_output handle 11\ninsert rule inet fw4 openclash_output ") || strings.Contains(batch, "handle 88") {
		t.Fatal(batch, err)
	}
}

func TestGuardIdentity(t *testing.T) {
	const passwd = "root:x:0:0::/:/bin/sh\ntsubasa:x:501:501::/:/bin/false\n"
	if !exclusiveUID(passwd, "501") || exclusiveUID(passwd+"another:x:501:2::/:/bin/sh", "501") || exclusiveUID(passwd, "0") || exclusiveUID(passwd, "502") {
		t.Fatal("must not match a shared or privileged UID")
	}
	if !uidMatches("Name:\tyamabiko\nUid:\t501\t501\t501\t501\nGid:\t10", "501") || uidMatches("Uid: 501 0 501 501", "501") || uidMatches("", "501") {
		t.Fatal("process UID check")
	}
}
