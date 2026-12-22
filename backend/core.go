package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const core301 = "301.01"
const core310 = "310.29"
const coreFilesError = "安装包或回退包缺失或校验失败，请重新检查"
const coreStopError = "请先完全停止客户端并确认 procd 已注销服务"

type corePackage struct {
	version string
	digest  string
}

// These are the complete, reproducible IPKs, not the upstream release tarballs.
const (
	coreRCIPKSHA256  = "a4029f99375b84af4f4f735a34d841188b6ea968bbf5334a5045cb840b0525a0"
	core301IPKSHA256 = "be3813fabf8eb4da49bd1903969ac9eb4028d4d0554ef3670789424ea55face6"
)

var releasePins string // ordered, immutable release asset digests injected at build time
var corePackages = []corePackage{
	{supported, coreRCIPKSHA256},
	{core301, core301IPKSHA256},
	{core310, "7babde42aa6cb784a499ae36b9420672d56f71170e0a15ad4f44a1cf65bb78fe"},
}

func (p corePackage) filename() string {
	return "yamabiko_" + p.version + "-1_x86_64.ipk"
}

func init() {
	if releasePins == "" {
		return
	}
	valid := regexp.MustCompile(`^(?:1\.0\.0-rc\.2\.5|[0-9]{1,6}(?:\.[0-9]{1,6}){1,3}):[a-f0-9]{64}$`)
	var pins []corePackage
	for _, entry := range strings.Split(releasePins, ",") {
		if !valid.MatchString(entry) {
			panic("invalid build catalog")
		}
		v, hash, _ := strings.Cut(entry, ":")
		pins = append(pins, corePackage{v, hash})
	}
	if len(pins) < 2 {
		panic("incomplete build catalog")
	}
	corePackages = pins
}

func coreIndex(v string) int {
	for i, p := range corePackages {
		if p.version == v {
			return i
		}
	}
	return -1
}
func compatible(v string) bool { return coreIndex(v) >= 0 }

// A different release line can require a different server. Do not offer a
// cross-line migration or a downgrade until the user picks that version.
func coreTarget(current string) string {
	index := coreIndex(current)
	if index < 0 {
		return ""
	}
	line, _, _ := strings.Cut(current, ".")
	for i := len(corePackages) - 1; i > index; i-- {
		if strings.HasPrefix(corePackages[i].version, line+".") {
			return corePackages[i].version
		}
	}
	return ""
}

// A guard-only registration or a main instance in respawn backoff also blocks
// installation. Require a successful, empty response for this named service.
func coreStopped() bool {
	out, err := command("/bin/ubus", "call", "service", "list", `{"name":"tsubasa"}`)
	return err == nil && noCoreRegistration(out)
}

func noCoreRegistration(out []byte) bool {
	var services map[string]json.RawMessage
	return json.Unmarshal(out, &services) == nil && services != nil && len(services) == 0
}

// Hash exactly the bytes copied to the private directory. Never give opkg a
// path that a user who staged the files in /tmp can still change.
func checkCorePackage(p corePackage, source, dir string) bool {
	path := filepath.Join(source, p.filename())
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > coreLimit {
		return false
	}
	flags := os.O_RDONLY
	if runtime.GOOS == "linux" {
		// Linux x86_64 O_NOFOLLOW | O_NONBLOCK | O_NOCTTY: a replacement
		// symlink or FIFO between Lstat and Open must not redirect or hang us.
		flags |= 0x20000 | 0x800 | 0x100
	}
	in, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return false
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return false
	}
	h := sha256.New()
	var dst io.Writer = h
	var copyFile *os.File
	if dir != "" {
		copyFile, err = os.OpenFile(filepath.Join(dir, p.filename()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return false
		}
		dst = io.MultiWriter(copyFile, h)
	}
	n, err := io.Copy(dst, io.LimitReader(in, info.Size()+1))
	if copyFile != nil && copyFile.Close() != nil {
		return false
	}
	return err == nil && n == info.Size() && hex.EncodeToString(h.Sum(nil)) == p.digest
}

func checkCoreFiles(dir, current, target string) bool {
	if !compatible(current) || !compatible(target) || current == target {
		return false
	}
	for _, p := range corePackages {
		if p.version != current && p.version != target {
			continue
		}
		if checkCorePackage(p, coreCache, dir) {
			continue
		}
		if dir != "" {
			os.Remove(filepath.Join(dir, p.filename()))
		}
		if !checkCorePackage(p, "/tmp", dir) {
			return false
		}
	}
	return true
}

func coreInfo(target string) response {
	current := version()
	if !compatible(current) {
		if current != "" {
			current = "unknown"
		}
		return response{"current": current, "ready": false, "message": "请先安装受支持的 yamabiko 版本"}
	}
	versions := make([]string, 0, len(corePackages))
	for _, p := range corePackages {
		versions = append(versions, p.version)
	}
	if target == "" {
		target = coreTarget(current)
		if target == "" {
			return response{"current": current, "versions": versions, "target": "", "ready": false, "stopped": coreStopped(),
				"message": "当前版本系列没有更新。跨系列切换或回退时，请先选择目标版本。"}
		}
	}
	if !compatible(target) || target == current {
		return response{"error": "目标版本已变化，请刷新"}
	}
	missing := []string{}
	available := true
	var urls map[string]string
	for _, p := range corePackages {
		if p.version != current && p.version != target {
			continue
		}
		if coreCached(p) {
			continue
		}
		if urls == nil {
			urls = coreSources()
		}
		missing = append(missing, p.version)
		if urls[p.version] == "" {
			available = false
		}
	}
	stopped := coreStopped()
	message := "目标包与回退包已通过 SHA256 校验。"
	switch {
	case !available:
		message = noPackage
	case !stopped:
		message = coreStopError
	case len(missing) > 0:
		message = "已找到 HTTPS 软件源，确认后自动获取并校验缺少的 IPK。"
	}
	return response{"current": current, "target": target, "downgrade": coreIndex(target) < coreIndex(current), "versions": versions,
		"ready": stopped && available, "available": available, "stopped": stopped, "missing": missing, "message": message}
}

type coreStep int

const (
	corePrecheck coreStep = iota
	coreSwitch
	coreRestore
)

func coreArgs(dir, version string, step coreStep, downgrade bool) []string {
	args := []string{}
	if step == corePrecheck {
		args = append(args, "--noaction")
	}
	if downgrade {
		args = append(args, "--force-downgrade")
	}
	if step == coreRestore {
		// A failed write can leave opkg reporting the original version.
		args = append(args, "--force-reinstall")
	}
	for _, p := range corePackages {
		if version == p.version {
			return append(args, "install", filepath.Join(dir, p.filename()))
		}
	}
	return nil
}

func runCoreOpkg(deadline time.Time, dir, version string, step coreStep, downgrade bool) bool {
	args := coreArgs(dir, version, step, downgrade)
	if args == nil {
		return false
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	// No shell, repository update, user-provided arguments or command output.
	if exec.CommandContext(ctx, "/bin/opkg", args...).Run() != nil {
		return false
	}
	if step == corePrecheck {
		return true
	}
	cmd := exec.CommandContext(ctx, binary, "-version")
	cmd.WaitDelay = 250 * time.Millisecond
	out, err := cmd.Output()
	m := versionRE.FindSubmatch(out)
	return err == nil && m != nil && string(m[1]) == version
}

// Called under the RPC lock. Leave time within LuCI's 20s deadline for an
// independent recovery attempt even if opkg or the new binary times out.
func coreInstall(expected, target string) (response, error) {
	start := time.Now()
	if !compatible(target) {
		return nil, errors.New("不支持的目标核心版本")
	}
	current := version()
	if !compatible(current) || expected != current || current == target {
		return nil, errors.New("当前核心版本不受支持或已改变，请刷新后重试")
	}
	if !coreStopped() {
		return nil, errors.New(coreStopError)
	}
	dir, err := os.MkdirTemp("/tmp", ".tsubasa-core-")
	if err != nil {
		return nil, errors.New("无法创建核心安装临时目录")
	}
	defer os.RemoveAll(dir)
	if !checkCoreFiles(dir, current, target) {
		return nil, errors.New(coreFilesError)
	}
	return applyCore(current, target, coreStopped, func(v string, step coreStep, budget time.Duration) bool {
		downgrade := coreIndex(target) < coreIndex(current)
		if step == coreRestore {
			downgrade = !downgrade
		}
		return runCoreOpkg(start.Add(budget), dir, v, step, downgrade)
	})
}

func applyCore(current, target string, stopped func() bool, run func(string, coreStep, time.Duration) bool) (response, error) {
	if !run(target, corePrecheck, 5*time.Second) {
		return nil, errors.New("核心安装预检失败，未执行安装")
	}
	if !stopped() {
		return nil, errors.New(coreStopError)
	}
	if run(target, coreSwitch, 12*time.Second) {
		return response{"ok": true}, nil
	}
	if run(current, coreRestore, 18*time.Second) {
		return nil, errors.New("核心切换失败，已恢复原版本，请检查后手动启动")
	}
	return nil, errors.New("核心切换失败且未能确认恢复，请手动重装原版本")
}
