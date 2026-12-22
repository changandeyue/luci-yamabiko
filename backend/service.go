package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const initPath = "/etc/init.d/tsubasa"
const binary = "/usr/bin/yamabiko"

func command(path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = 250 * time.Millisecond
	return cmd.Output()
}

var versionRE = regexp.MustCompile(`^yamabiko ([0-9A-Za-z.\-]+) \(wire protocol `)

func version() string {
	out, err := command(binary, "-version")
	if err != nil {
		return ""
	}
	m := versionRE.FindSubmatch(out)
	if m == nil {
		return "unknown"
	}
	return string(m[1])
}

// A procd instance remains registered without a PID during respawn backoff.
func procdState() (int, bool, error) {
	return readProcd(false)
}

func readProcd(requireGuard bool) (int, bool, error) {
	var result map[string]struct {
		Instances map[string]struct {
			PID     int      `json:"pid"`
			Command []string `json:"command"`
		} `json:"instances"`
	}
	out, err := command("/bin/ubus", "call", "service", "list", `{"name":"tsubasa"}`)
	if err != nil || json.Unmarshal(out, &result) != nil || result == nil {
		return 0, false, errors.New("无法读取 procd 状态")
	}
	main, ok := result["tsubasa"].Instances["main"]
	if ok && !slices.Equal(main.Command, []string{binary, "-config", runtimeFile}) {
		return 0, true, errors.New("procd 实例命令与预期不符")
	}
	if ok && requireGuard {
		watch := result["tsubasa"].Instances["guard"]
		if watch.PID <= 0 || !slices.Equal(watch.Command, []string{"/usr/libexec/rpcd/tsubasa", "watch"}) {
			return main.PID, true, errors.New("防回环监控实例未运行，请停止并重新启动客户端")
		}
	}
	return main.PID, ok, nil
}

func pid() (int, error) {
	id, _, err := procdState()
	return id, err
}

func registered() (bool, error) {
	_, ok, err := procdState()
	return ok, err
}

// Return only the two numeric counters; a missing or disappearing process
// must not turn into a zero reading or expose arbitrary /proc contents.
func processCounters(id int) response {
	if id <= 0 {
		return nil
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", id))
	if err != nil {
		return nil
	}
	return parseCounters(string(data))
}

func parseCounters(data string) response {
	r := response{}
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		n, err := strconv.ParseUint(fields[1], 10, 32)
		if err != nil {
			continue
		}
		switch {
		case fields[0] == "Threads:" && len(fields) == 2:
			r["threads"] = n
		case fields[0] == "VmRSS:" && len(fields) == 3 && fields[2] == "kB":
			r["rssKiB"] = n
		}
	}
	return r
}

func bootEnabled() bool {
	entries, err := os.ReadDir("/etc/rc.d")
	if err != nil {
		_, err = command(initPath, "enabled")
		return err == nil
	}
	for _, entry := range entries {
		name := entry.Name()
		if len(name) == 10 && name[0] == 'S' && name[1] >= '0' && name[1] <= '9' && name[2] >= '0' && name[2] <= '9' && name[3:] == "tsubasa" {
			target, err := os.Readlink("/etc/rc.d/" + name)
			if err == nil && (target == "../init.d/tsubasa" || target == initPath) {
				return true
			}
		}
	}
	return false
}

// A successful dial alone may belong to some other daemon on the same port.
func ownedPort(id int) string {
	if id <= 0 {
		return ""
	}
	fdDir := fmt.Sprintf("/proc/%d/fd", id)
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return ""
	}
	inodes := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		target, err := os.Readlink(fdDir + "/" + entry.Name())
		if err != nil {
			continue
		}
		if rest, ok := strings.CutPrefix(target, "socket:["); ok {
			if inode, ok := strings.CutSuffix(rest, "]"); ok && inode != "" {
				inodes[inode] = struct{}{}
			}
		}
	}
	if len(inodes) == 0 {
		return ""
	}
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 || fields[3] != "0A" || !strings.HasPrefix(fields[1], "0100007F:") {
			continue
		}
		if _, ok := inodes[fields[9]]; !ok {
			continue
		}
		n, err := strconv.ParseUint(fields[1][9:], 16, 16)
		if err == nil {
			return strconv.Itoa(int(n))
		}
	}
	return ""
}

func socksReady(port string) bool {
	if port == "" {
		return false
	}
	conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+port, 400*time.Millisecond)
	if err != nil {
		return false
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err = conn.Write([]byte{5, 1, 0}); err != nil {
		return false
	}
	var reply [2]byte
	_, err = io.ReadFull(conn, reply[:])
	return err == nil && reply == [2]byte{5, 0}
}

func preflight(c Settings) error {
	if err := c.check(); err != nil {
		return err
	}
	if !compatible(version()) {
		return errors.New("请先安装此管理包支持的 yamabiko 版本")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+c.Listen)
	if err == nil {
		return ln.Close()
	}
	id, e := pid()
	if e != nil || ownedPort(id) != c.Listen {
		return errors.New("回环端口不可用，请更换本地端口")
	}
	return nil
}

func prepare() error {
	c, err := load()
	if err != nil {
		return err
	}
	if c.Revision == "" {
		return errors.New("尚未配置节点")
	}
	data, err := c.render(c.password())
	if err != nil {
		return err
	}
	if err = preflight(c.Settings); err != nil {
		return err
	}
	u, err := user.Lookup("tsubasa")
	if err != nil {
		return errors.New("缺少 tsubasa 服务账户")
	}
	uid, e1 := strconv.Atoi(u.Uid)
	gid, e2 := strconv.Atoi(u.Gid)
	if e1 != nil || e2 != nil || uid <= 0 || gid <= 0 {
		return errors.New("服务账户无效")
	}
	if err := armIfLinked(c, uid); err != nil {
		return err
	}
	if os.MkdirAll(runtimeDir, 0700) != nil || os.Chown(runtimeDir, 0, gid) != nil || os.Chmod(runtimeDir, 0710) != nil || replace(runtimeFile, data, uid, gid) != nil || replace(runtimeDir+"/revision", []byte(c.Revision), -1, -1) != nil {
		return errors.New("生成私有运行配置失败")
	}
	return nil
}

// Package upgrades must not start a stopped client or apply a pending edit.
func upgradeCore() error {
	// A LuCI package switch already holds the write lock and requires a
	// stopped service. Do not report a spurious restart error in postinst.
	if coreStopped() {
		return nil
	}
	unlock, err := lock()
	if err != nil {
		return errors.New("服务操作进行中，核心升级后请手动重启")
	}
	defer unlock()
	if id, err := pid(); err != nil || id == 0 {
		return err
	}
	c, err := load()
	if err != nil {
		return err
	}
	active, err := os.ReadFile(runtimeDir + "/revision")
	if err != nil || c.Revision == "" || string(active) != c.Revision {
		return errors.New("运行配置与已保存版本不一致，核心升级后请手动重启")
	}
	return service("restart")
}

func service(action string) error {
	switch action {
	case "start", "restart":
		c, err := load()
		if err != nil {
			return err
		}
		if _, err = c.render(c.password()); err != nil {
			return err
		}
		if err = preflight(c.Settings); err != nil {
			return err
		}
		id, err := pid()
		if err != nil {
			return err
		}
		if action == "start" && id > 0 {
			return errors.New("已运行，请使用重启应用配置")
		}
	case "stop", "enable", "disable":
	default:
		return errors.New("不支持的服务操作")
	}
	if _, err := command(initPath, action); err != nil {
		return errors.New("服务操作失败，请检查 procd 与启动配置")
	}
	if action == "start" || action == "restart" {
		if _, err := os.Stat(runtimeFile); err != nil {
			return errors.New("启动准备失败，请查看诊断事件、服务账户和防回环状态")
		}
		// rc.common can mask a failed procd registration; SOCKS may start later.
		linked := readLink(linkPath).Parent != ""
		if id, _, err := readProcd(linked); err != nil {
			if linked {
				_, _ = command(initPath, "stop")
			}
			return err
		} else if id == 0 {
			return errors.New("未检测到 procd 运行实例，请检查核心启动状态")
		}
	}
	return nil
}
