package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const repo = "hurried9326/luci-yamabiko"
const releaseBase = "https://github.com/" + repo + "/releases/download/"
const latestAPI = "https://api.github.com/repos/" + repo + "/releases/latest"
const manager = "/usr/libexec/rpcd/tsubasa"

var appVersion = "0.5.1-1" // build.py sets the opkg version and this value together.
var appPattern = regexp.MustCompile(`^([0-9]{1,8})\.([0-9]{1,8})\.([0-9]{1,8})-([0-9]{1,9})$`)
var releaseDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Fixed GitHub endpoints only: allow the router's transparent DNS/Fake-IP
// path. Still authenticate using the original TLS hostname and system CA.
// Never relax DNS pinning for subscriptions or arbitrary mirror hosts.
func packageRequest(ctx context.Context, raw string) (*http.Request, *http.Transport, error) {
	u, err := url.Parse(raw)
	if err != nil || (raw != latestAPI && !strings.HasPrefix(raw, releaseBase) && !strings.HasPrefix(raw, "https://release-assets.githubusercontent.com/")) || u.User != nil {
		return pinnedHTTPS(ctx, raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "luci-yamabiko/"+appVersion)
	dialer := net.Dialer{Timeout: 6 * time.Second}
	transport := &http.Transport{MaxResponseHeaderBytes: 32 << 10, DisableCompression: true, DisableKeepAlives: true, TLSHandshakeTimeout: 7 * time.Second, DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", addr)
	}}
	return req, transport, nil
}

type appRelease struct{ version, filename, digest string }

func newerApp(next, current string) bool {
	a, b := appPattern.FindStringSubmatch(next), appPattern.FindStringSubmatch(current)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i < len(a); i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}

func parseRelease(data []byte) (appRelease, error) {
	var r struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct {
			Name, Digest, State string
			Size                int64
			URL                 string `json:"browser_download_url"`
		}
	}
	bad := errors.New("GitHub Release 没有可验证的 x86_64 LuCI 管理包")
	if json.Unmarshal(data, &r) != nil || r.Draft || r.Prerelease || !strings.HasPrefix(r.Tag, "luci-v") {
		return appRelease{}, bad
	}
	v := strings.TrimPrefix(r.Tag, "luci-v")
	if !appPattern.MatchString(v) {
		return appRelease{}, bad
	}
	name := "luci-app-tsubasa_" + v + "_x86_64.ipk"
	for _, a := range r.Assets {
		if a.Name == name && a.URL == releaseBase+r.Tag+"/"+name && a.State == "uploaded" && a.Size > 0 && a.Size <= coreLimit && releaseDigest.MatchString(a.Digest) {
			return appRelease{v, name, strings.TrimPrefix(a.Digest, "sha256:")}, nil
		}
	}
	return appRelease{}, bad
}

func latestApp() (appRelease, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	failed := errors.New("无法检查 GitHub Release，请稍后重试并检查网络、证书及 API 限额")
	req, tr, err := packageRequest(ctx, latestAPI)
	if err != nil {
		return appRelease{}, failed
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return appRelease{}, failed
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return appRelease{}, failed
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return appRelease{}, failed
	}
	return parseRelease(data)
}

func appCheck() (response, error) {
	r, err := latestApp()
	if err != nil {
		return nil, err
	}
	return response{"current": appVersion, "latest": r.version, "available": newerApp(r.version, appVersion)}, nil
}

// opkg reloads rpcd in postinst. Run independently of the submitting RPC;
// re-resolve the exact release in the child, never accept a URL from LuCI.
func requestAppUpdate(target string) (response, error) {
	if !newerApp(target, appVersion) {
		return nil, errors.New("无效的更新版本")
	}
	if !coreStopped() {
		return nil, errors.New(coreStopError)
	}
	cmd := exec.Command("/usr/bin/setsid", manager, "update-app", target)
	if err := cmd.Start(); err != nil {
		return nil, errors.New("无法启动管理包更新任务，请检查 setsid")
	}
	_ = cmd.Process.Release()
	return response{"ok": true}, nil
}

const updateReport = "/var/run/tsubasa.update.json"

// Keep only the last updater result, never remote response text or a signed
// download location. Routine checks do not displace management events.
type updateResult struct {
	At        string `json:"at"`
	Automatic bool   `json:"automatic"`
	State     string `json:"state"`
	Target    string `json:"target"`
}

func lastUpdate() *updateResult {
	data, err := os.ReadFile(updateReport)
	if err != nil {
		return nil
	}
	return parseUpdateResult(data)
}

func parseUpdateResult(data []byte) *updateResult {
	var result updateResult
	if json.Unmarshal(data, &result) != nil {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, result.At); err != nil || (result.Target != "" && !appPattern.MatchString(result.Target)) {
		return nil
	}
	switch result.State {
	case "checking", "current", "deferred", "downloading", "installing", "installed", "failed":
		return &result
	}
	return nil
}

func updateApp(target string, automatic bool) (err error) {
	unlock, err := downloadLock()
	if err != nil {
		return errors.New("软件包下载进行中，跳过本次管理包更新")
	}
	defer unlock()
	report := updateResult{Automatic: automatic}
	setState := func(state string) {
		report.State = state
		report.At = time.Now().UTC().Format(time.RFC3339)
		data, _ := json.Marshal(report)
		_ = replace(updateReport, data, -1, -1)
	}
	defer func() {
		if err != nil {
			setState("failed")
		}
	}()
	setState("checking")
	r, err := latestApp()
	if err != nil {
		return err
	}
	report.Target = r.version
	if !newerApp(r.version, appVersion) {
		setState("current")
		return nil
	}
	if !automatic && target != r.version {
		return errors.New("管理包版本已改变，请重新检查")
	}
	// Check before downloading and again under the writer lock. The cron
	// job may run daily for weeks without a maintenance window.
	if !coreStopped() {
		setState("deferred")
		return nil
	}
	setState("downloading")
	dir, err := os.MkdirTemp("/tmp", ".luci-yamabiko-")
	if err != nil {
		return errors.New("无法创建管理包更新目录")
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, tr, err := packageRequest(ctx, releaseBase+"luci-v"+r.version+"/"+r.filename)
	if err != nil {
		return errors.New("无法构建管理包下载请求")
	}
	if err = downloadPackage(req, tr, r.filename, r.digest, dir); err != nil {
		return err
	}
	path := filepath.Join(dir, r.filename)
	if !managerIPK(path, r.version) {
		return errors.New("管理包内容与发布版本、包名或架构不符，未执行安装")
	}
	unlockRPC, err := lock()
	if err != nil {
		return errors.New("另一项操作正在进行，跳过管理包更新")
	}
	defer unlockRPC()
	// Never downgrade if another process upgraded this installation meanwhile.
	installed := func(v string) bool {
		out, e := command("/bin/opkg", "list-installed", "luci-app-tsubasa")
		return e == nil && strings.TrimSpace(string(out)) == "luci-app-tsubasa - "+v
	}
	if !installed(appVersion) {
		return errors.New("已安装管理包版本已改变，未执行升级")
	}
	if !coreStopped() {
		setState("deferred")
		return nil
	}
	if exec.CommandContext(ctx, "/bin/opkg", "--noaction", "install", path).Run() != nil {
		return errors.New("管理包 opkg 预检失败")
	}
	if !coreStopped() {
		setState("deferred")
		return nil
	}
	setState("installing")
	record("正在升级 LuCI 管理包至 " + r.version)
	if exec.Command("/bin/opkg", "install", path).Run() != nil || !installed(r.version) {
		return errors.New("管理包升级结果异常，请检查 opkg 安装状态")
	}
	setState("installed")
	record("LuCI 管理包已升级至 " + r.version)
	return nil
}
