package main

import (
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Opt-in kernel test. Always clone fresh network and PID namespaces before
// touching nft. Never use the calling host's fw4 table or external network.
func TestNftNamespace(t *testing.T) {
	if os.Getenv("TSUBASA_TEST_NFT") != "1" {
		t.Skip("set TSUBASA_TEST_NFT=1 on Linux as root with ip and nft")
	}
	ns, err := os.Readlink("/proc/self/ns/net")
	if err != nil || ns == "" {
		t.Fatal("cannot identify network namespace")
	}
	if os.Getenv("TSUBASA_NFT_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNftNamespace$", "-test.v")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET | syscall.CLONE_NEWPID}
		cmd.Env = append(os.Environ(), "TSUBASA_NFT_CHILD=1", "TSUBASA_PARENT_NET="+ns)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return
	}
	parent := os.Getenv("TSUBASA_PARENT_NET")
	ifaces, err := net.Interfaces()
	if err != nil || os.Getpid() != 1 || parent == "" || ns == parent || len(ifaces) == 0 || ifaces[0].Name != "lo" {
		t.Fatal("required isolated namespace missing")
	}
	// OpenWrt creates dormant tunnel devices even in a fresh netns. Allow
	// only those defaults, with no active links, routes or existing tables.
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp != 0 {
			t.Fatal("unexpected active interface")
		}
		switch iface.Name {
		case "lo", "ip6tnl0", "tunl0", "sit0", "gre0", "gretap0", "erspan0", "ip6gre0":
		default:
			t.Fatal("unexpected interface")
		}
	}
	if routes, err := command("ip", "route", "show"); err != nil || len(routes) != 0 {
		t.Fatal("expected empty routes")
	}
	if tables, err := command(nftPath, "list", "tables"); err != nil || len(tables) != 0 {
		t.Fatal("expected empty nftables")
	}
	g := demoGuard
	g.Device = "lo" // the only simulated WAN in this namespace
	for _, args := range [][]string{{"link", "set", "lo", "up"}, {"addr", "add", g.Host + "/32", "dev", "lo"}} {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("ip: %s: %v", out, err)
		}
	}
	const fixture = `create table inet fw4
add chain inet fw4 openclash_output
add chain inet fw4 openclash_mangle_output
add chain inet fw4 localout { type route hook output priority mangle; policy accept; }
add rule inet fw4 localout ip daddr 8.8.8.8 ip protocol udp jump openclash_mangle_output
add rule inet fw4 openclash_mangle_output counter meta mark set 0x123
`
	if err := nftBatch(fixture, false); err != nil {
		t.Fatal(err)
	}
	if err := reconcile(&g, false); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(g.Host), Port: 15300})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	// Re-exec via fd to avoid giving the test user access to the Go build directory.
	exe, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer exe.Close()
	send := func(uid uint32, wantDelivery bool) {
		t.Helper()
		cmd := exec.Command("/proc/self/fd/3", "-test.run=^TestNftSender$")
		cmd.ExtraFiles = []*os.File{exe}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid}}
		cmd.Env = []string{"TSUBASA_NFT_SEND=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sender %s: %v", out, err)
		}
		listener.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, _, err := listener.ReadFromUDP(make([]byte, 16))
		if (err == nil) != wantDelivery {
			t.Fatalf("uid %d delivery wanted %v: %v", uid, wantDelivery, err)
		}
	}
	send(501, true)
	send(502, true)
	f, err := readFirewall(false)
	if err != nil || f.passed != 1 || len(f.chains["openclash_mangle_output"]) != 3 || f.chains["openclash_mangle_output"][2].packets != 1 {
		t.Fatalf("other UID did not retain original policy: %+v %v", f, err)
	}
	// Emulate a reload. The marked packet must be dropped before rearming.
	if err := nftBatch("flush chain inet fw4 openclash_mangle_output\nadd rule inet fw4 openclash_mangle_output counter meta mark set 0x123\n", false); err != nil {
		t.Fatal(err)
	}
	send(501, false)
	if err := reconcile(&g, true); err != nil {
		t.Fatal(err)
	}
	send(501, true)
	f, err = readFirewall(false)
	if err != nil || f.blocked != 1 || f.passed != 2 {
		t.Fatalf("guard counters: %+v %v", f, err)
	}
	if err := reconcile(nil, false); err != nil {
		t.Fatal(err)
	}
	out, err := command(nftPath, "list", "ruleset")
	if err != nil || strings.Contains(string(out), "tsubasa") || !strings.Contains(string(out), "mark set") {
		t.Fatalf("cleanup: %s %v", out, err)
	}
	if err := reconcile(&g, true); err != errLost {
		t.Fatalf("lost guard should not auto-rearm: %v", err)
	}
}

func TestNftSender(t *testing.T) {
	if os.Getenv("TSUBASA_NFT_SEND") != "1" || os.Getppid() != 1 {
		t.Skip("isolated sender only")
	}
	conn, err := net.Dial("udp4", "8.8.8.8:15300")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// A local OUTPUT drop can surface as EPERM. Check delivery at the listener.
	_, _ = conn.Write([]byte("test"))
}
