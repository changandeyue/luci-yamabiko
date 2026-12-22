package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type response map[string]any

type request struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Generation string   `json:"generation"`
	Source     string   `json:"source"`
	Target     string   `json:"target"`
	Current    string   `json:"current"`
	Config     Settings `json:"config"`
	Password   string   `json:"password"`
	Revision   string   `json:"revision"`
	Apply      bool     `json:"apply"`
	Instance   string   `json:"instance"`
	Action     string   `json:"action"`
	Parent     string   `json:"parent"`
	Token      string   `json:"token"`
}

const events = "/var/run/tsubasa.events"

// Only internal, fixed messages reach the event list. No subprocess output,
// request payloads or raw parser errors are returned or logged.
func record(message string) {
	data, _ := os.ReadFile(events)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 9 {
		lines = lines[:9]
	}
	line := time.Now().Format("01-02 15:04:05") + "  " + message
	_ = replace(events, []byte(line+"\n"+strings.Join(lines, "\n")), -1, -1)
}

func status() response {
	c, err := load()
	id, registered, procErr := procdState()
	port := ownedPort(id)
	active, _ := os.ReadFile(runtimeDir + "/revision")
	log, _ := os.ReadFile(events)
	_, oc := os.Stat("/etc/init.d/openclash")
	boot := bootEnabled()
	linked, message := linkStatusCached(false, "")
	v := cachedVersion(statusCacheDir, binary, version)
	libGen, nodeCount, libErr := cachedLibrarySummary(statusCacheDir, privateDir)
	r := response{
		"config": c.Settings, "revision": c.Revision, "previous": c.Previous != "", "credential": validPassword(c.password()),
		"version": v, "supported": supported, "compatible": compatible(v), "libraryGeneration": libGen, "libraryError": libErr, "nodeCount": nodeCount, "running": id > 0, "registered": registered, "procd": procErr == nil,
		"instance": instanceID(id), "process": processCounters(id), "port": port, "socks": socksReady(port), "pending": id > 0 && string(active) != c.Revision,
		"events": string(log), "openclash": oc == nil, "boot": boot, "linked": linked, "linkMessage": message,
	}
	if err != nil {
		r["configError"] = err.Error()
	}
	return r
}

// A preview uses the same revision gate as the subsequent write. Only
// Settings, never the previous secret or its filename, may leave this RPC.
func rollbackPreview(old saved, revision, dir string) (response, error) {
	if revision != old.Revision {
		return nil, errors.New("配置已改变，请刷新后重试")
	}
	prev, err := old.previous(dir)
	if err != nil {
		return nil, err
	}
	return response{"config": prev.Settings}, nil
}

func save(req request, rollback bool) (response, error) {
	if readLink(linkPath).Parent != "" {
		return nil, errors.New("请先切回原节点并解除联动，再更改节点配置")
	}
	old, err := load()
	if err != nil {
		return nil, err
	}
	if old.Revision != req.Revision {
		return nil, errors.New("配置已改变，请刷新后重试")
	}
	c, pw := req.Config, req.Password
	if rollback {
		prev, err := old.previous(privateDir)
		if err != nil {
			return nil, err
		}
		c, pw = prev.Settings, prev.password()
	} else if pw == "" {
		// Never send a retained credential to an edited endpoint by accident.
		if c.Host != old.Host || c.Port != old.Port {
			return nil, errors.New("新节点或端点变更时须填写凭据")
		}
		pw = old.password()
	}
	if _, err := c.render(pw); err != nil {
		return nil, err
	}
	if err := preflight(c); err != nil {
		return nil, err
	}
	// Re-saving the same settings with a retained credential must not evict
	// the last distinct rollback point. Never compare supplied secrets.
	result := response{"saved": true}
	if !rollback && req.Password == "" && old.Settings == c {
		result["unchanged"] = true
	} else {
		if err := persist(configFile, privateDir, old, c, pw); err != nil {
			return nil, errors.New("写入配置或清理旧凭据失败，请刷新检查")
		}
		record("已保存配置")
	}
	if req.Apply {
		if err := service("restart"); err != nil {
			return result, errors.New("未能应用已保存配置：" + err.Error())
		}
		record("已请求重启")
	}
	return result, nil
}

func purge(revision, generation string) error {
	b, e := readLibrary(privateDir)
	if e != nil {
		return e
	}
	if b.Generation != generation {
		return errChanged
	}
	// A stale browser tab must not delete a newer node. Still allow clearing a
	// broken configuration from the diagnostics page when it cannot be loaded.
	c, err := load()
	if c.Revision != revision || (err != nil && revision != "") {
		return errors.New("配置已改变，请刷新后重试")
	}
	if readLink(linkPath).Parent != "" {
		return errors.New("请先解除 OpenClash 联动")
	}
	active, err := registered()
	if err != nil || active {
		return errors.New("请先停止服务")
	}
	if err := service("disable"); err != nil {
		return err
	}
	files, err := os.ReadDir(privateDir)
	if err != nil && !os.IsNotExist(err) {
		return errors.New("无法读取凭据目录")
	}
	for _, f := range files {
		if f.Name() == libraryFile || revisionPattern.MatchString(strings.TrimSuffix(f.Name(), ".json")) || strings.HasPrefix(f.Name(), ".tsubasa-") {
			if os.Remove(filepath.Join(privateDir, f.Name())) != nil {
				return errors.New("凭据清理失败")
			}
		}
	}
	for _, p := range []string{configFile, runtimeFile, runtimeDir + "/revision", events, linkReport} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return errors.New("清理配置失败")
		}
	}
	_ = os.RemoveAll(statusCacheDir)
	return nil
}

func call(method string, input io.Reader) (response, error) {
	if method == "library" {
		return getLibrary()
	}
	if method == "status" {
		return status(), nil
	}
	if method == "clashInfo" {
		return clashInfo(), nil
	}
	if method == "routeCheck" {
		return routeCheck(), nil
	}
	var req request
	if err := json.NewDecoder(io.LimitReader(input, 16384)).Decode(&req); err != nil {
		return nil, errors.New("请求格式错误")
	}
	if method == "coreInfo" {
		r := coreInfo(req.Target)
		r["appVersion"] = appVersion
		r["lastUpdate"] = lastUpdate()
		cron, _ := os.ReadFile("/etc/crontabs/root")
		r["auto"] = strings.Contains("\n"+string(cron)+"\n", "\n23 4 * * * [ -x "+manager+" ] && "+manager+" auto-update\n")
		if r["stopped"] == nil {
			r["stopped"] = coreStopped()
		}
		return r, nil
	}
	if method == "appCheck" {
		return appCheck()
	}
	if method == "appInstall" {
		return requestAppUpdate(req.Target)
	}
	if method == "coreFetch" {
		return coreFetch(req.Target)
	}
	if method == "profile" {
		return profileChange(req)
	}
	if method == "exitCheck" {
		return exitCheck(req), nil
	}
	// Read an immutable generation without competing with the generation
	// hook for its non-blocking lock. The actual rollback rechecks under lock.
	if method == "rollbackPreview" {
		old, err := load()
		if err != nil {
			return nil, err
		}
		return rollbackPreview(old, req.Revision, privateDir)
	}
	unlock, err := lock()
	if err != nil {
		return nil, errors.New("另一项操作正在进行，请稍后重试")
	}
	defer unlock()
	switch method {
	case "coreInstall":
		return coreInstall(req.Current, req.Target)
	case "clashPreview", "clashApply":
		return clashChange(req, method == "clashApply")
	case "clashDisable":
		if err := unlinkClash(); err != nil {
			return nil, err
		}
		record("已解除联动，请手动重启 OpenClash")
	case "save", "rollback":
		return save(req, method == "rollback")
	case "service":
		if err := service(req.Action); err != nil {
			return nil, err
		}
		record("已请求服务操作：" + req.Action)
	case "purge":
		if err := purge(req.Revision, req.Generation); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("未知操作")
	}
	return response{"ok": true}, nil
}

func main() {
	args := os.Args[1:]
	out := json.NewEncoder(os.Stdout)
	switch {
	case len(args) == 1 && args[0] == "list":
		out.Encode(response{
			"coreFetch": response{"target": ""}, "coreInfo": response{"target": ""}, "coreInstall": response{"current": "", "target": ""}, "appCheck": response{}, "appInstall": response{"target": ""}, "library": response{},
			"profile":   response{"action": "", "revision": "", "generation": "", "id": "", "name": "", "config": response{}, "password": "", "source": "", "instance": "", "apply": false},
			"exitCheck": response{"revision": "", "instance": ""},
			"status":    response{}, "routeCheck": response{}, "save": response{"config": response{}, "password": "", "revision": "", "apply": false},
			"rollbackPreview": response{"revision": ""}, "rollback": response{"revision": "", "apply": false}, "service": response{"action": ""}, "purge": response{"revision": "", "generation": ""},
			"clashInfo": response{}, "clashPreview": response{"parent": ""}, "clashApply": response{"parent": "", "token": ""}, "clashDisable": response{},
		})
	case len(args) == 2 && args[0] == "hook":
		if err := hook(args[1]); err != nil {
			record(err.Error())
		}
	case len(args) == 1 && args[0] == "unlink":
		if _, err := call("clashDisable", strings.NewReader("{}")); err != nil {
			os.Exit(1)
		}
	case len(args) == 1 && args[0] == "auto-update":
		if err := updateApp("", true); err != nil {
			record(err.Error())
			os.Exit(1)
		}
	case len(args) == 2 && args[0] == "update-app":
		time.Sleep(2 * time.Second)
		if err := updateApp(args[1], false); err != nil {
			record(err.Error())
			os.Exit(1)
		}
	case len(args) == 1 && args[0] == "upgrade-core":
		if err := upgradeCore(); err != nil {
			record(err.Error())
			os.Exit(1)
		}
	case len(args) == 1 && args[0] == "watch":
		watchGuard()
	case len(args) == 1 && args[0] == "prepare":
		if err := prepare(); err != nil {
			record(err.Error())
			os.Exit(1)
		}
	case len(args) == 2 && args[0] == "call":
		r, err := call(args[1], os.Stdin)
		if err != nil {
			if r == nil {
				r = response{}
			}
			r["error"] = err.Error()
			if args[1] != "rollbackPreview" && args[1] != "exitCheck" && args[1] != "profile" && args[1] != "library" && args[1] != "coreFetch" && args[1] != "appCheck" {
				record(err.Error())
			}
		}
		out.Encode(r)
	default:
		os.Exit(1)
	}
}
