package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const libraryFile = "profiles.json"
const manualLimit = 32

var errLibrary = errors.New("节点库读取或校验失败，未覆盖原文件")
var errChanged = errors.New("节点库或当前配置已变化，请刷新后重试")

// Only libraryView crosses RPC. URL, passwords and imported links never do.
type profile struct {
	ID, Name string
	Config   Settings
	Password string
	Remote   bool
}
type library struct {
	Generation, URL, Updated string
	Nodes                    []profile
}

func randomID() (string, error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", errors.New("生成节点编号失败")
	}
	return hex.EncodeToString(b[:]), nil
}

func validName(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 48 && !strings.Contains(s, "://") && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func (b library) valid() bool {
	if !revisionPattern.MatchString(b.Generation) || b.URL != "" && !subscriptionURL(b.URL) {
		return false
	}
	seen := map[string]bool{}
	manual, remote := 0, 0
	for _, p := range b.Nodes {
		if !revisionPattern.MatchString(p.ID) || seen[p.ID] || !validName(p.Name) || p.Config.check() != nil || !validPassword(p.Password) {
			return false
		}
		seen[p.ID] = true
		if p.Remote {
			remote++
		} else {
			manual++
		}
	}
	return manual <= manualLimit && remote <= 48 && (remote > 0) == (b.URL != "")
}

func readLibrary(dir string) (library, error) {
	var b library
	data, e := os.ReadFile(filepath.Join(dir, libraryFile))
	if os.IsNotExist(e) {
		return b, nil
	}
	if e != nil || json.Unmarshal(data, &b) != nil || !b.valid() {
		return library{}, errLibrary
	}
	return b, nil
}

func (b *library) store(dir string) error {
	gen, e := randomID()
	if e != nil {
		return e
	}
	b.Generation = gen
	if !b.valid() {
		return errors.New("节点库格式或容量错误，最多 32 个手动节点和 48 个订阅节点")
	}
	data, e := json.Marshal(b)
	if e != nil || os.MkdirAll(dir, 0700) != nil || os.Chmod(dir, 0700) != nil || replace(filepath.Join(dir, libraryFile), data, -1, -1) != nil {
		return errors.New("写入私有节点库失败")
	}
	return nil
}

func (b *library) add(p profile) error {
	var e error
	if !validName(p.Name) || strings.Contains(p.Name, p.Password) {
		return errors.New("请输入不含链接或凭据的节点名称（1–48 个字符）")
	}
	if _, e = p.Config.render(p.Password); e != nil {
		return e
	}
	if p.ID, e = randomID(); e != nil {
		return e
	}
	b.Nodes = append(b.Nodes, p)
	return nil
}

func (b *library) replaceRemote(source string, nodes []profile) error {
	keep := make([]profile, 0, len(b.Nodes)+len(nodes))
	for _, p := range b.Nodes {
		if !p.Remote {
			keep = append(keep, p)
		}
	}
	next := library{Generation: b.Generation, URL: source, Nodes: keep}
	if source != "" {
		if !subscriptionURL(source) || len(nodes) == 0 || len(nodes) > 48 {
			return errors.New("无可用订阅节点，保留原列表")
		}
		next.Updated = time.Now().UTC().Format(time.RFC3339)
		for _, p := range nodes {
			p.Remote = true
			if e := next.add(p); e != nil {
				return e
			}
		}
	}
	*b = next
	return nil
}

func listenFor(c saved) string {
	if c.Revision != "" {
		return c.Listen
	}
	return "10808"
}

func (p profile) matches(c saved, pw string) bool {
	p.Config.Listen = c.Listen
	return c.Revision != "" && p.Config == c.Settings && p.Password == pw
}

func libraryView(b library, c saved, pw string, linked bool) response {
	rows := make([]response, 0, len(b.Nodes))
	for _, p := range b.Nodes {
		p.Config.Listen = listenFor(c)
		rows = append(rows, response{"id": p.ID, "name": p.Name, "config": p.Config, "remote": p.Remote, "current": p.matches(c, pw)})
	}
	return response{"generation": b.Generation, "revision": c.Revision, "subscribed": b.URL != "", "updated": b.Updated, "linked": linked, "nodes": rows}
}

func getLibrary() (response, error) {
	b, e := readLibrary(privateDir)
	if e != nil {
		return nil, e
	}
	c, e := load()
	if e != nil {
		return nil, e
	}
	return libraryView(b, c, c.password(), readLink(linkPath).Parent != ""), nil
}

// Fetch outside the guard/hook lock. Recheck both generations under lock
// before replacing the subscription subset. Empty source refreshes stored URL.
func profileChange(req request) (response, error) {
	var nodes []profile
	var skipped int
	if req.Action == "subscribe" {
		prev, e := readLibrary(privateDir)
		if e != nil {
			return nil, e
		}
		if prev.Generation != req.Generation {
			return nil, errChanged
		}
		if req.Source == "" {
			req.Source = prev.URL
		}
		nodes, skipped, e = fetchSubscription(req.Source)
		if e != nil {
			return nil, e
		}
	}
	unlock, e := lock()
	if e != nil {
		return nil, errors.New("另一项操作正在进行，请稍后重试")
	}
	defer unlock()
	b, e := readLibrary(privateDir)
	if e != nil {
		return nil, e
	}
	c, e := load()
	if e != nil {
		return nil, e
	}
	if req.Generation != b.Generation || req.Revision != c.Revision {
		return nil, errChanged
	}
	switch req.Action {
	case "subscribe", "clear":
		if req.Action == "clear" {
			req.Source = ""
		}
		if e = b.replaceRemote(req.Source, nodes); e != nil {
			return nil, e
		}
	case "current", "add":
		p := profile{Name: strings.TrimSpace(req.Name), Config: req.Config, Password: req.Password}
		if req.Action == "current" {
			p.Config = c.Settings
			p.Password = c.password()
		}
		p.Config.Listen = listenFor(c)
		if e = b.add(p); e != nil {
			return nil, e
		}
	case "delete", "select":
		i := -1
		for j, p := range b.Nodes {
			if p.ID == req.ID {
				i = j
				break
			}
		}
		if i < 0 {
			return nil, errChanged
		}
		if req.Action == "select" {
			return selectProfile(c, b, b.Nodes[i], req.Apply, req.Instance)
		}
		if b.Nodes[i].Remote {
			return nil, errors.New("订阅节点请通过更新或移除订阅管理")
		}
		b.Nodes = append(b.Nodes[:i], b.Nodes[i+1:]...)
	default:
		return nil, errors.New("无效的节点操作")
	}
	if e = b.store(privateDir); e != nil {
		return nil, e
	}
	return response{"ok": true, "count": len(nodes), "skipped": skipped}, nil
}

// SOCKS mode uses a single server. Preserve the local listener, and keep a
// copy of a standalone saved generation when it isn't already in the list.
func selectProfile(c saved, b library, p profile, apply bool, expected string) (response, error) {
	p.Config.Listen = listenFor(c)
	pw := c.password()
	if p.matches(c, pw) {
		return nil, errors.New("此节点已经是当前保存值")
	}
	if e := preflight(p.Config); e != nil {
		return nil, e
	}
	intent := readLink(linkPath)
	_, statErr := os.Lstat(linkPath)
	linked := !os.IsNotExist(statErr)
	if linked {
		if apply || !coreStopped() {
			return nil, errors.New("联动时请先切回其他策略并完全停止客户端，再选择节点")
		}
		active, _ := linkStatus()
		if !active || intent.Revision != c.Revision || intent.Port != c.Listen || controllerSelection(intent.Parent) != "other" {
			return nil, errors.New("请确认联动已生效且父组未选中 Tsubasa")
		}
		if _, _, e := inspectGuard(saved{Settings: p.Config}); e != nil {
			return nil, e
		}
		if !coreStopped() {
			return nil, errChanged
		}
	}
	// The browser poll may be ten seconds old. Recheck under the writer lock
	// before even the automatic backup can change the library generation.
	if apply && !confirmedInstance(expected) {
		return nil, errors.New("客户端实例已改变或状态未知，请刷新后重新选择节点")
	}
	known := false
	for _, v := range b.Nodes {
		if v.matches(c, pw) {
			known = true
			break
		}
	}
	if c.Revision != "" && !known && validPassword(pw) {
		if e := b.add(profile{Name: "原配置 · " + c.Revision[:6], Config: c.Settings, Password: pw}); e != nil {
			return nil, e
		}
		if e := b.store(privateDir); e != nil {
			return nil, e
		}
	}
	if !linked {
		return save(request{Config: p.Config, Password: p.Password, Revision: c.Revision, Apply: apply}, false)
	}
	// YAML refers only to the unchanged loopback SOCKS port. Rebind the
	// verified intent/report to the new revision; prepare installs the new
	// guard before the next start. Partial updates must never start unguarded.
	report := readLink(linkReport)
	if e := persist(configFile, privateDir, c, p.Config, p.Password); e != nil {
		return nil, errors.New("保存节点失败，请检查当前版本与联动状态")
	}
	now, e := load()
	intent.Revision = now.Revision
	report.Revision = now.Revision
	if e != nil || now.Settings != p.Config || writeLink(linkPath, intent) != nil || writeLink(linkReport, report) != nil {
		return response{"saved": true}, errors.New("节点已保存，联动版本更新失败，请保持停机并重新预览联动")
	}
	record("已切换联动节点，等待手动启动并更新出口保护")
	return response{"saved": true}, nil
}

// A missing instance is not proof that the service has stopped. A registered
// procd instance in respawn backoff must not be treated as a fresh start.
func confirmedInstance(expected string) bool {
	if expected == "stopped" {
		return coreStopped()
	}
	if expected == "" {
		return false
	}
	id, registered, err := procdState()
	return err == nil && registered && id > 0 && instanceID(id) == expected
}
