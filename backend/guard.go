package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/user"
	"strconv"
	"strings"
	"time"
)

var errRoute = errors.New("无法确认 tsubasa 的 TCP/UDP 路由均经 wan 普通网关，已暂停联动")
var errPending = errors.New("OpenClash 豁免待恢复，请稍后刷新")
var errStopFirst = errors.New("请先停止独立运行的客户端，再应用联动；联动后重新启动以启用防护")

func publicEndpoint(host string) bool {
	a, err := netip.ParseAddr(host)
	if err != nil || !a.Is4() || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
		if netip.MustParsePrefix(cidr).Contains(a) {
			return false
		}
	}
	return true
}

func viaGateway(route, host string) bool {
	f := strings.Fields(route)
	if len(f) < 5 || f[0] != host || f[1] != "via" || f[3] != "dev" || !deviceName.MatchString(f[4]) {
		return false
	}
	if gw, err := netip.ParseAddr(f[2]); err != nil || !gw.Is4() || !gw.IsGlobalUnicast() {
		return false
	}
	for _, prefix := range []string{"lo", "tun", "tap", "utun", "clash", "mihomo", "meta", "wg", "tailscale"} {
		if strings.HasPrefix(strings.ToLower(f[4]), prefix) {
			return false
		}
	}
	return true
}

// skuid identifies a numeric account, not a process name. A shared UID
// would also exempt (or block) unrelated services on the router.
func exclusiveUID(passwd, uid string) bool {
	if !number(uid, 1, 2147483647) || uid == "65534" {
		return false
	}
	found := false
	for _, line := range strings.Split(passwd, "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 3 || fields[2] != uid {
			continue
		}
		if fields[0] != "tsubasa" || found {
			return false
		}
		found = true
	}
	return found
}

func guardRoute(c Settings) (guardSpec, error) {
	var g guardSpec
	if !publicEndpoint(c.Host) || !number(c.Port, 1, 65535) {
		return g, errors.New("无法确认真实端点，联动只接受公网 IPv4 地址，不接受域名、保留地址或 Fake-IP")
	}
	u, err := user.Lookup("tsubasa")
	accounts, readErr := os.ReadFile("/etc/passwd")
	if err != nil || readErr != nil || !exclusiveUID(string(accounts), u.Uid) {
		return g, errors.New("无法确认 tsubasa 独立服务账户")
	}
	var wan struct {
		Up     bool   `json:"up"`
		Device string `json:"l3_device"`
	}
	out, err := command("/bin/ubus", "call", "network.interface.wan", "status")
	if err != nil || json.Unmarshal(out, &wan) != nil || !wan.Up || !deviceName.MatchString(wan.Device) {
		return g, errRoute
	}
	for _, proto := range []string{"tcp", "udp"} {
		out, err := command("/sbin/ip", "-4", "route", "get", c.Host, "uid", u.Uid, "ipproto", proto, "dport", c.Port)
		if err != nil || !viaGateway(string(out), c.Host) || strings.Fields(string(out))[4] != wan.Device {
			return g, errRoute
		}
	}
	return guardSpec{u.Uid, c.Host, c.Port, wan.Device}, nil
}

func uidMatches(status, uid string) bool {
	for _, line := range strings.Split(status, "\n") {
		if strings.HasPrefix(line, "Uid:") {
			f := strings.Fields(line)
			return len(f) == 5 && f[1] == uid && f[2] == uid && f[3] == uid && f[4] == uid
		}
	}
	return false
}

func verifyClient(c saved, g guardSpec) (bool, error) {
	intent := readLink(linkPath)
	id, registered, err := readProcd(intent.Parent != "")
	if err != nil || !registered {
		return false, err
	}
	active, err := os.ReadFile(runtimeDir + "/revision")
	if err != nil || intent.Parent == "" || string(active) != c.Revision || intent.Revision != c.Revision || intent.Port != c.Listen {
		return true, errStopFirst
	}
	// During procd backoff there is no process, but its restart must still be protected.
	if id > 0 {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(id) + "/status")
		if err != nil || !uidMatches(string(data), g.UID) {
			return true, errors.New("无法核实 yamabiko 进程身份")
		}
	}
	return true, nil
}

// Read-only preflight for diagnostics, preview and YAML generation. OpenClash
// can generate YAML before installing any OUTPUT chains, including at boot.
func inspectGuard(c saved) (string, string, error) {
	g, err := guardRoute(c.Settings)
	if err != nil {
		return "未确认", "未验证", err
	}
	route := fmt.Sprintf("UID %s → %s:%s · TCP/UDP 经 %s（路由查询）", g.UID, g.Host, g.Port, g.Device)
	f, err := readFirewall(false)
	if err != nil {
		return route, "未验证", err
	}
	running, err := verifyClient(c, g)
	if err != nil {
		return route, "未验证", err
	}
	if running && (f.guard == nil || *f.guard != g) {
		return route, "出口保护异常", errLost
	}
	batch, err := f.plan(&g)
	if err != nil {
		return route, "未验证", err
	}
	if err := nftBatch(batch, true); err != nil {
		return route, "规则预检失败", err
	}
	if batch != "" {
		if running {
			return route, "出口保护已加载", errPending
		}
		return route, "预检通过，启动客户端时安装", nil
	}
	state := fmt.Sprintf("出口保护已加载 · 已检查 %d 条 OpenClash 输出链 · 外层通过 %d 包 / 拦截 %d 包", len(f.chains), f.passed, f.blocked)
	if len(f.chains) == 0 {
		state += "（尚未发现接管链）"
	}
	return route, state, nil
}

// Before starting a linked client, atomically arm the late guard and any
// existing OpenClash chains, then verify the actual kernel representation.
func reconcile(g *guardSpec, live bool) error {
	f, err := readFirewall(g == nil)
	if err != nil {
		return err
	}
	if live && (f.guard == nil || *f.guard != *g) {
		return errLost
	}
	batch, err := f.plan(g)
	if err != nil || batch == "" {
		return err
	}
	if err := nftBatch(batch, false); err != nil {
		return err
	}
	f, err = readFirewall(g == nil)
	if err != nil {
		return err
	}
	left, err := f.plan(g)
	if err != nil || left != "" {
		return errors.New("防护规则回读不一致，请核对 nftables")
	}
	return nil
}

func armIfLinked(c saved, uid int) error {
	if _, err := os.Lstat(linkPath); os.IsNotExist(err) {
		return checkRetired()
	}
	intent := readLink(linkPath)
	if intent.Parent == "" || intent.Revision != c.Revision || intent.Port != c.Listen {
		return errors.New("联动记录与节点不符，请先解除联动")
	}
	g, err := guardRoute(c.Settings)
	if err != nil {
		return err
	}
	if g.UID != strconv.Itoa(uid) {
		return errLost
	}
	return reconcile(&g, false)
}

func guardTick(repair bool) error {
	c, err := load()
	if err != nil {
		return err
	}
	g, err := guardRoute(c.Settings)
	if err != nil {
		return err
	}
	if running, err := verifyClient(c, g); err != nil {
		return err
	} else if !running {
		return errLost
	}
	if repair {
		return reconcile(&g, true)
	}
	f, err := readFirewall(false)
	if err != nil {
		return err
	}
	if f.guard == nil || *f.guard != g {
		return errLost
	}
	if batch, err := f.plan(&g); err != nil || batch != "" {
		return errPending
	}
	return nil
}

// Separate privileged procd instance; yamabiko itself remains unprivileged.
// A normal fw4 reload leaves the late guard intact. Reinsert precise returns
// only if that guard still matches. Never silently re-arm after losing it.
func watchGuard() {
	for {
		time.Sleep(5 * time.Second)
		// Healthy reads must not contend with the one-shot YAML hook.
		if guardTick(false) == nil {
			continue
		}
		unlock, err := lock()
		if err != nil {
			continue
		}
		if err := guardTick(true); err != nil {
			record("防回环检查失败，正在停止客户端：" + err.Error())
			_, stopErr := command(initPath, "stop")
			unlock()
			if stopErr == nil {
				return
			}
			continue
		}
		unlock()
	}
}
