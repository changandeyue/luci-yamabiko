package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// No jump from fw4 into our table: a normal OpenClash or fw4 reload must
// neither remove the last check nor leave a dangling chain reference.
const nftPath = "/usr/sbin/nft"
const guardTable = "tsubasa_guard"
const tag = ` comment "tsubasa:outer:v1"`
const lateHook = "type filter hook output priority 301; policy accept;"

var errFirewall = errors.New("无法检查 nftables/fw4，请核对防火墙和 nft 权限")
var errConflict = errors.New("防护表或规则标记冲突，未覆盖未知规则，请手动核对")
var errLost = errors.New("独立出口保护缺失或与节点不符，禁止继续联动")

// Only validated, canonical numeric tokens and a restricted interface name
// are ever interpolated into an nft transaction.
type guardSpec struct{ UID, Host, Port, Device string }

var deviceName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)

func (g guardSpec) valid() bool {
	return number(g.UID, 1, 2147483647) && publicEndpoint(g.Host) && number(g.Port, 1, 65535) && deviceName.MatchString(g.Device)
}

func (g guardSpec) outer(proto string) string {
	return fmt.Sprintf("meta skuid %s ip daddr %s %s dport %s", g.UID, g.Host, proto, g.Port)
}

func (g guardSpec) guardRules() []string {
	// Only replies to local SOCKS clients may go to lo. A REDIRECTed
	// original connection is not a reply, even if it now targets 127.0.0.1.
	uid := "meta skuid " + g.UID
	allow := ` meta mark 0 oifname "` + g.Device + `" counter return` + tag
	return []string{
		uid + ` ip saddr 127.0.0.1 ip daddr 127.0.0.1 ct direction reply oifname "lo" counter return` + tag,
		g.outer("tcp") + allow, g.outer("udp") + allow,
		uid + " counter drop" + tag,
	}
}

// Both transports are possible even when the SOCKS node advertises no UDP.
var ocChains = []struct {
	name      string
	protocols []string
}{
	{"openclash_output", []string{"tcp"}},
	{"openclash_mangle_output", []string{"tcp", "udp"}},
}

type nftRule struct {
	text, handle string
	packets      uint64
}
type firewall struct {
	guard           *guardSpec
	chains          map[string][]nftRule
	passed, blocked uint64
}

var handleRE = regexp.MustCompile(`\s+# handle ([0-9]+)$`)
var counterRE = regexp.MustCompile(`counter packets ([0-9]+) bytes [0-9]+`)
var outerRE = regexp.MustCompile(`^meta skuid ([0-9]+) ip daddr ([0-9.]+) (tcp|udp) dport ([0-9]+) `)
var devRE = regexp.MustCompile(` oifname "([a-zA-Z0-9_.-]+)" `)
var normalizeNft = strings.NewReplacer("meta oifname ", "oifname ", "meta mark 0x00000000 ", "meta mark 0 ", "ct direction 1 ", "ct direction reply ")

func parseRule(line string) nftRule {
	var r nftRule
	if m := handleRE.FindStringSubmatch(line); m != nil {
		r.handle = m[1]
		line = strings.TrimSuffix(line, m[0])
	}
	if m := counterRE.FindStringSubmatch(line); m != nil {
		r.packets, _ = strconv.ParseUint(m[1], 10, 64)
		line = strings.Replace(line, m[0], "counter", 1)
	}
	r.text = normalizeNft.Replace(line)
	return r
}

// OpenWrt also ships nft without JSON support. Read the numeric, handle-
// annotated form. Unknown content in the private table is never deleted.
func (f *firewall) parseGuard(data string) error {
	var lines []nftRule
	for _, line := range strings.Split(data, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			lines = append(lines, parseRule(s))
		}
	}
	if len(lines) != 9 || lines[0].text != "table inet "+guardTable+" {" || lines[1].text != "chain egress {" || lines[2].text != lateHook || lines[7].text != "}" || lines[8].text != "}" {
		return errConflict
	}
	m, dev := outerRE.FindStringSubmatch(lines[4].text), devRE.FindStringSubmatch(lines[4].text)
	if m == nil || dev == nil {
		return errConflict
	}
	g := guardSpec{m[1], m[2], m[4], dev[1]}
	if !g.valid() {
		return errConflict
	}
	for i, want := range g.guardRules() {
		if lines[i+3].text != want {
			return errConflict
		}
	}
	f.guard = &g
	f.passed, f.blocked = lines[4].packets+lines[5].packets, lines[6].packets
	return nil
}

func (f *firewall) parseFW4(data string) error {
	if !strings.HasPrefix(strings.TrimSpace(data), "table inet fw4 {") {
		return errFirewall
	}
	chain := ""
	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "chain ") {
			chain = ""
			for _, c := range ocChains {
				if parseRule(line).text == "chain "+c.name+" {" {
					chain = c.name
					f.chains[chain] = nil
				}
			}
		} else if line == "}" {
			chain = ""
		} else if chain != "" && line != "" {
			r := parseRule(line)
			if strings.HasPrefix(r.text, "type ") {
				return errConflict
			}
			if strings.Contains(r.text, tag) {
				m := outerRE.FindStringSubmatch(r.text)
				if m == nil || r.handle == "" || r.text != m[0]+"counter return"+tag {
					return errConflict
				}
			}
			f.chains[chain] = append(f.chains[chain], r)
		}
	}
	return nil
}

func readFirewall(cleanup bool) (firewall, error) {
	f := firewall{chains: map[string][]nftRule{}}
	tables, err := command(nftPath, "list", "tables")
	if err != nil {
		return f, errFirewall
	}
	names := strings.Split(string(tables), "\n")
	if slices.Contains(names, "table inet "+guardTable) {
		out, err := command(nftPath, "-n", "-a", "list", "table", "inet", guardTable)
		if err != nil {
			return f, errFirewall
		}
		if err := f.parseGuard(string(out)); err != nil {
			return f, err
		}
	}
	if !slices.Contains(names, "table inet fw4") {
		if cleanup {
			return f, nil
		}
		return f, errFirewall
	}
	out, err := command(nftPath, "-n", "-a", "-t", "list", "table", "inet", "fw4")
	if err != nil {
		return f, errFirewall
	}
	return f, f.parseFW4(string(out))
}

// nil means detach. Preserve counters when already correct. Delete only
// specifically identified rules, never flush or replace an OpenClash chain.
func (f firewall) plan(want *guardSpec) (string, error) {
	if want != nil && !want.valid() {
		return "", errConflict
	}
	var b strings.Builder
	if f.guard != nil && (want == nil || *f.guard != *want) {
		fmt.Fprintln(&b, "delete table inet", guardTable)
	}
	if want != nil && (f.guard == nil || *f.guard != *want) {
		fmt.Fprintln(&b, "create table inet", guardTable)
		fmt.Fprintf(&b, "add chain inet %s egress { %s }\n", guardTable, lateHook)
		for _, rule := range want.guardRules() {
			fmt.Fprintf(&b, "add rule inet %s egress %s\n", guardTable, rule)
		}
	}
	for _, c := range ocChains {
		rules, exists := f.chains[c.name]
		if !exists {
			continue
		}
		var expected, handles []string
		if want != nil {
			for _, proto := range c.protocols {
				expected = append(expected, want.outer(proto)+" counter return"+tag)
			}
		}
		ok := true
		for i, rule := range rules {
			if !strings.HasSuffix(rule.text, tag) {
				continue
			}
			handles = append(handles, rule.handle)
			if i >= len(expected) || rule.text != expected[i] {
				ok = false
			}
		}
		if ok && len(handles) == len(expected) {
			continue
		}
		for _, h := range handles {
			fmt.Fprintf(&b, "delete rule inet fw4 %s handle %s\n", c.name, h)
		}
		// Each insertion goes before the previous head.
		for i := len(expected) - 1; i >= 0; i-- {
			fmt.Fprintf(&b, "insert rule inet fw4 %s %s\n", c.name, expected[i])
		}
	}
	return b.String(), nil
}

func nftBatch(batch string, check bool) error {
	if batch == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	args := []string{"-f", "-"}
	if check {
		args = append([]string{"-c"}, args...)
	}
	cmd := exec.CommandContext(ctx, nftPath, args...)
	cmd.Stdin = strings.NewReader(batch)
	if cmd.Run() != nil {
		return errors.New("防回环规则校验或提交失败，请检查 nft 与 fw4")
	}
	return nil
}
