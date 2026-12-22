package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func checkLink(c saved) error {
	if c.Revision == "" || !validPassword(c.password()) {
		return errors.New("请先保存节点和密码")
	}
	if !hookInstalled() {
		return errors.New("请先接入生成脚本，再预览联动")
	}
	if _, err := os.Stat(clashBinary); err != nil {
		return errors.New("未找到 OpenClash 的 Mihomo 核心")
	}
	_, _, err := inspectGuard(c)
	return err
}

func clashInfo() response {
	_, missing := os.Stat("/etc/init.d/openclash")
	name := sourceName(ocOption("config_path"))
	intent := readLink(linkPath)
	active, msg := linkStatusCached(true, name)
	c, err := load()
	r := response{"installed": missing == nil, "parent": intent.Parent, "enabled": intent.Parent != "", "active": active, "message": msg, "source": name, "port": c.Listen, "revision": c.Revision, "ready": false, "hook": hookInstalled(), "route": "未验证", "groups": []string{}}
	if missing != nil {
		return r
	}
	if intent.Parent != "" {
		r["selection"] = controllerSelection(intent.Parent)
	}
	if name == "" {
		r["message"] = "请先选择 OpenClash 配置"
		return r
	}
	path := filepath.Join(clashDir, name)
	if e := checkConfigFile(path); e != nil {
		r["message"] = e.Error()
		return r
	}
	// Show independent blockers together. In particular, do not suggest that
	// installing the hook will fix a self-proxied router or include-all groups.
	blockers := []string{}
	routeOK := false
	if err != nil {
		blockers = append(blockers, err.Error())
	} else if c.Revision == "" || !validPassword(c.password()) {
		blockers = append(blockers, "请先保存节点和密码")
	}
	if _, err := os.Stat(clashBinary); err != nil {
		blockers = append(blockers, "未找到 OpenClash 的 Mihomo 核心")
	}
	r["selfProxy"] = ocOption("router_self_proxy")
	if c.Revision != "" && err == nil {
		route, guard, routeErr := inspectGuard(c)
		r["route"], r["guard"] = route, guard
		if routeErr != nil {
			blockers = append(blockers, routeErr.Error())
		} else {
			routeOK = true
		}
	}
	result, e := openClash.adapter("inspect_groups", path)
	flag, groups, _ := strings.Cut(result, "\n")
	if e != nil {
		blockers = append(blockers, e.Error())
	} else if count, ok := strings.CutPrefix(flag, "isolate:"); ok && number(count, 1, 128) {
		r["isolationCount"], _ = strconv.Atoi(count)
	} else if flag != "ok" {
		blockers = append(blockers, autoIncludeWarning)
	}
	if groups != "" {
		r["groups"] = strings.Split(groups, "\n")
	}
	r["blockers"] = blockers
	r["ready"] = routeOK && r["hook"] == true && groups != "" && len(blockers) == 0
	return r
}

func clashChange(req request, apply bool) (response, error) {
	c, err := load()
	if err != nil {
		return nil, err
	}
	if c.Revision == "" {
		return nil, errors.New("请先保存节点")
	}
	name := sourceName(ocOption("config_path"))
	if name == "" {
		return nil, errors.New("OpenClash 尚未选择配置")
	}
	path := filepath.Join(clashDir, name)
	data, err := safeConfig(path)
	if err != nil {
		return nil, err
	}
	desired := linkState{Parent: req.Parent, Revision: c.Revision, Port: c.Listen}
	prev := readLink(linkReport)
	if prev.Source != name {
		prev = linkState{}
	}
	dir, err := os.MkdirTemp("/tmp", "tsubasa-preview-")
	if err != nil {
		return nil, errors.New("无法创建预览目录")
	}
	defer os.RemoveAll(dir)
	candidate, err := openClash.candidate(dir, data, prev, desired)
	if err != nil {
		return nil, err
	}
	desired.Isolation = isolationScope(candidate.isolated)
	token := previewToken(name, data, desired)
	if apply && token != req.Token {
		return nil, errors.New("配置已更改，请重新预览")
	}
	r := response{"ready": false, "summary": "+ TS · 自建 VPS → socks5://127.0.0.1:" + c.Listen + "（不声明 UDP 支持）\n+ Tsubasa → TS · 自建 VPS\n+ 在「" + req.Parent + "」末尾追加 Tsubasa\n保留原有显式成员、顺序和规则。\n+ 启动时仅豁免 tsubasa UID → " + c.Host + ":" + c.Port + " 的 TCP/UDP；对该账户启用出口保护和运行检查。不会添加 DIRECT 或 IP 白名单。"}
	if names := candidate.isolated; len(names) > 0 {
		r["isolationCount"] = len(names)
		r["summary"] = r["summary"].(string) + "\n\n仅在生成副本为以下自动组的 exclude-filter 增加精确排除 ^TS · 自建 VPS$，保留原过滤条件。组名单变化将暂停注入：\n• " + strings.Join(names, "\n• ")
	}
	if err := checkLink(c); err != nil {
		if apply {
			return nil, err
		}
		r["message"] = err.Error()
		return r, nil
	}
	if !apply {
		r["token"] = token
		r["ready"] = true
		return r, nil
	}
	current, err := safeConfig(path)
	if err != nil || !bytes.Equal(current, data) || name != sourceName(ocOption("config_path")) {
		return nil, errors.New("生成配置已变化，请重新预览")
	}
	if err := invalidateQuickStart(); err != nil {
		return nil, err
	}
	if err := writeLink(linkPath, desired); err != nil {
		return nil, err
	}
	record("联动设置已保存，等待重新生成配置")
	return response{"ok": true, "message": "已保存联动设置。请手动重启 OpenClash 以重新生成配置，再启动客户端、检查防护并选择 Tsubasa。"}, nil
}

// OpenClash's fast path reuses the generated file and skips all overwrites.
// Drop only its timestamp cache, never restart services or edit the YAML here.
func invalidateQuickStart() error {
	if err := os.Remove(quickCache); err != nil && !os.IsNotExist(err) {
		return errors.New("无法清除 OpenClash 快速启动缓存，请完整重新生成配置")
	}
	return nil
}

const retiredPath = "/var/run/tsubasa.retired"

// The generated node may outlive the intent until OpenClash regenerates it.
// Do not start an unguarded client against that stale SOCKS entry.
func checkRetired() error {
	if _, err := os.Stat(retiredPath); os.IsNotExist(err) {
		return nil
	}
	if _, err := os.Stat("/etc/init.d/openclash"); !os.IsNotExist(err) {
		name := sourceName(ocOption("config_path"))
		data, err := safeConfig(filepath.Join(clashDir, name))
		if err != nil || bytes.Contains(data, []byte("Tsubasa")) {
			return errors.New("请先重启 OpenClash 并确认旧 Tsubasa 节点已移除")
		}
	}
	return os.Remove(retiredPath)
}

func unlinkClash() error {
	if _, err := os.Lstat(linkPath); os.IsNotExist(err) {
		return nil
	}
	if active, err := registered(); err != nil || active {
		return errors.New("请先切回其他节点并停止 Tsubasa，再解除联动")
	}
	if err := invalidateQuickStart(); err != nil {
		return err
	}
	if err := replace(retiredPath, []byte("pending"), -1, -1); err != nil {
		return errors.New("无法记录待清理的联动")
	}
	if err := reconcile(nil, false); err != nil {
		return err
	}
	if err := os.Remove(linkPath); err != nil {
		return errors.New("无法删除联动设置")
	}
	return writeLink(linkReport, linkState{Message: "联动已关闭，请手动重启 OpenClash 以移除已生成的节点"})
}

func hook(path string) error {
	unlock, err := lock()
	if err != nil {
		return errors.New("正在更新设置，本轮跳过联动")
	}
	defer unlock()
	intent := readLink(linkPath)
	if intent.Parent == "" {
		return nil
	}
	name := sourceName(ocOption("config_path"))
	intent.Source = name
	changed, err := generate(path, &intent)
	intent.Injected = err == nil
	if err != nil {
		intent.Message = err.Error()
	} else if changed {
		intent.Message = "已写入本轮生成配置，请在 OpenClash 核对选择"
	} else {
		intent.Message = "本轮已添加 Tsubasa，未重复写入"
	}
	if e := writeLink(linkReport, intent); e != nil {
		return e
	}
	return err
}

func generate(path string, intent *linkState) (bool, error) {
	// The 0.47.156 custom script receives /tmp/<active filename>. A hook
	// must never be usable as a general file writer, even via a symlink.
	if intent.Source == "" || path != "/tmp/"+intent.Source {
		return false, errors.New("生成路径与当前配置不一致，本轮跳过联动")
	}
	if f, err := os.Stat("/tmp/yaml_openclash_ruby_parse"); err == nil && f.Size() > 0 {
		return false, errors.New("还有待处理的自定义覆写，本轮保留原配置")
	}
	c, err := load()
	if err != nil {
		return false, err
	}
	if c.Revision != intent.Revision || c.Listen != intent.Port {
		return false, errors.New("节点已变化，请重新预览联动")
	}
	// During regeneration OpenClash can have cleared its own chains. A
	// verified late guard still blocks intercepted packets until watch repairs.
	if err = checkLink(c); err != nil && !errors.Is(err, errPending) {
		return false, err
	}
	original, err := safeConfig(path)
	if err != nil {
		return false, err
	}
	dir, err := os.MkdirTemp("/tmp", "tsubasa-generate-")
	if err != nil {
		return false, errors.New("无法创建校验副本")
	}
	defer os.RemoveAll(dir)
	last := readLink(linkReport)
	if last.Injected && last.Source == intent.Source && last.Revision == intent.Revision && last.Parent == intent.Parent && last.Isolation == intent.Isolation && last.Digest == digest(original) {
		intent.Digest = last.Digest
		return false, nil
	}
	candidate, err := openClash.candidate(dir, original, linkState{}, *intent)
	if err != nil {
		return false, err
	}
	if isolationScope(candidate.isolated) != intent.Isolation {
		return false, errors.New("自动收录组名单已改变，请重新预览并确认隔离范围，本轮未注入")
	}
	current, err := safeConfig(path)
	if err != nil || !bytes.Equal(original, current) || intent.Source != sourceName(ocOption("config_path")) {
		return false, errors.New("检测到其他覆写正在修改配置，已跳过联动")
	}
	if err := replace(path, candidate.data, -1, -1); err != nil {
		return false, errors.New("无法提交副本，保留本轮原配置")
	}
	intent.Digest = digest(candidate.data)
	return true, nil
}
