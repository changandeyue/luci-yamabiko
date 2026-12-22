package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	linkPath    = privateDir + "/link.json"
	linkReport  = "/var/run/tsubasa.link"
	clashDir    = "/etc/openclash"
	clashBinary = clashDir + "/clash"
	custom      = clashDir + "/custom/openclash_custom_overwrite.sh"
	hookLine    = `[ ! -x /usr/libexec/tsubasa-hook ] || /usr/libexec/tsubasa-hook "$1"`
	quickCache  = "/tmp/openclash.change"
	maxConfig   = 16 << 20
)

// The persistent intent and the last generation result are deliberately
// separate. A failed generation must not silently change the user's selection.
type linkState struct {
	Parent    string `json:"parent"`
	Port      string `json:"port"`
	Revision  string `json:"revision"`
	Source    string `json:"source,omitempty"`
	Message   string `json:"message,omitempty"`
	Injected  bool   `json:"injected,omitempty"`
	Digest    string `json:"digest,omitempty"`
	Isolation string `json:"isolation,omitempty"`
}

func readLink(path string) linkState {
	var state linkState
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &state) != nil {
		return linkState{}
	}
	return state
}

func writeLink(path string, s linkState) error {
	data, err := json.Marshal(s)
	if err != nil || replace(path, data, -1, -1) != nil {
		return errors.New("无法保存联动状态")
	}
	return nil
}

func ocOption(name string) string {
	out, err := command("/sbin/uci", "-q", "get", "openclash.config."+name)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(out), "\n")
}

func sourceName(path string) string {
	name := filepath.Base(path)
	if path != clashDir+"/config/"+name || strings.ContainsAny(name, "\x00\r\n\\") || !(strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")) {
		return ""
	}
	return name
}

func linkStatus() (bool, string) {
	return linkStatusWith(true, false, "")
}

func linkStatusCached(hasSource bool, knownSource string) (bool, string) {
	return linkStatusWith(false, hasSource, knownSource)
}

func linkStatusWith(fresh, hasSource bool, knownSource string) (bool, string) {
	intent, report := readLink(linkPath), readLink(linkReport)
	if intent.Parent == "" {
		return false, report.Message
	}
	if report.Revision != intent.Revision || report.Parent != intent.Parent || report.Isolation != intent.Isolation {
		return false, "等待 OpenClash 重新生成配置"
	}
	if report.Injected {
		currentSource := knownSource
		if !hasSource {
			currentSource = sourceName(ocOption("config_path"))
		}
		if report.Source == "" || report.Source != currentSource {
			return false, "配置已切换，等待重新生成"
		}
		// OpenClash may reserialize after our hook (e.g. provider paths).
		// Verify the final file instead of assuming the hook's copy went live.
		path := filepath.Join(clashDir, report.Source)
		if err := checkConfigFile(path); err != nil {
			return false, err.Error()
		}
		run := func() (string, error) {
			return openClash.adapter("verify_scope", path, intent.Parent, intent.Port)
		}
		if fresh {
			names, err := run()
			if err != nil {
				return false, "尚未在最终生成配置中确认联动，请检查其他覆写"
			}
			if isolationScope(splitGroups(names)) != intent.Isolation {
				return false, "最终生成配置的自动组范围已改变，请检查其他覆写并重新预览"
			}
		} else if ok, msg := cachedVerifyScope(statusCacheDir, path, openClash.script, intent.Parent, intent.Port, intent.Isolation, run); !ok {
			return false, msg
		}
	}
	return report.Injected, report.Message
}

func routeCheck() response {
	c, err := load()
	if err != nil {
		return response{"message": err.Error()}
	}
	if c.Revision == "" {
		return response{"message": "请先保存节点"}
	}
	route, guard, checkErr := inspectGuard(c)
	message := route + "。" + guard + "。未验证远端认证或公网出口。"
	if checkErr != nil {
		message = route + "。" + checkErr.Error()
	}
	return response{"revision": c.Revision, "message": message}
}

const autoIncludeWarning = "无法安全隔离 include-all / include-all-proxies 自动组，请检查动态 provider、组类型和排除条件。未修改原配置。"

func hookInstalled() bool {
	data, err := os.ReadFile(custom)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		switch strings.TrimSpace(line) {
		case hookLine:
			return true
		case "exit 0", "exit":
			return false
		}
	}
	return false
}

// Status and group inspection pass the file to Ruby by path. Don't read
// and discard another copy of the entire YAML in the Go process each poll.
func checkConfigFile(path string) error {
	f, err := os.Lstat(path)
	if err != nil || !f.Mode().IsRegular() || f.Size() < 1 || f.Size() > maxConfig {
		return errors.New("找不到可用的生成配置，请先在 OpenClash 启用配置")
	}
	return nil
}

func safeConfig(path string) ([]byte, error) {
	if err := checkConfigFile(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("读取生成配置失败")
	}
	return data, nil
}

type validator struct{ ruby, script, core, home string }

var openClash = validator{"/usr/bin/ruby", "/usr/share/tsubasa/adapter.rb", clashBinary, clashDir}

func (v validator) adapter(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.ruby, append([]string{"-EUTF-8", v.script}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err == nil {
		return strings.TrimSuffix(string(data), "\n"), nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New("缺少 Ruby，无法读取 OpenClash 配置")
	}
	switch strings.TrimSpace(stderr.String()) {
	case "parent_unavailable":
		return "", errors.New("联动暂停：原手选组不存在或不兼容，请重选父组")
	case "name_conflict":
		return "", errors.New("配置中已有同名节点或策略组，未覆盖原内容")
	case "reference_cycle", "invalid_reference":
		return "", errors.New("策略组存在循环或无效引用，本轮未修改")
	case "auto_include":
		return "", errors.New(autoIncludeWarning)
	case "invalid_yaml":
		return "", errors.New("生成配置包含无法安全处理的 YAML 结构")
	default:
		return "", errors.New("无法验证配置，请检查 Ruby、YAML 组件及策略组结构")
	}
}

// OpenClash 0.47.156 supplies this allowlist to its procd instance, but
// rpcd and the overwrite hook do not inherit it. Recognize only that exact
// declaration; never source a shell script or trust paths from a profile.
const clashSafePaths = "SAFE_PATHS=/usr/share/openclash:/etc/ssl"

func declaresSafePaths(initScript string) bool {
	for _, line := range strings.Split(initScript, "\n") {
		if strings.TrimSpace(line) == "procd_set_param env "+clashSafePaths {
			return true
		}
	}
	return false
}

func (v validator) validate(path string) error {
	// Smart can spend several seconds waiting for the running core's cache
	// lock before finishing -t. Leave time for the rest of LuCI's 20s RPC.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.core, "-t", "-d", v.home, "-f", path)
	if v.home == clashDir && v.core == clashBinary {
		initScript, err := os.ReadFile("/etc/init.d/openclash")
		if err == nil && declaresSafePaths(string(initScript)) {
			cmd.Env = append(cmd.Environ(), clashSafePaths)
		}
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return errors.New("Mihomo 配置检查超时（15 秒），保留原配置")
		}
		return errors.New("Mihomo 未通过配置检查，保留原配置")
	}
	return nil
}

// Ruby rejects names with control characters, including embedded newlines.
func splitGroups(names string) []string {
	if names == "" {
		return nil
	}
	return strings.Split(names, "\n")
}

// An empty scope deliberately means no permission to modify automatic groups,
// including for intents saved by older versions. The group order may change.
func isolationScope(names []string) string {
	if len(names) == 0 {
		return ""
	}
	names = slices.Clone(names)
	slices.Sort(names)
	return digest([]byte("exclude-v1\x00" + strings.Join(names, "\x00")))
}

type candidateFile struct {
	data     []byte
	isolated []string
}

// Work exclusively in a private directory. The hook and preview share this
// pipeline; only the hook can publish its result, and never to a subscription.
func (v validator) candidate(dir string, original []byte, previous, desired linkState) (candidateFile, error) {
	var result candidateFile
	if desired.Parent == "" || len(desired.Parent) > 512 || !utf8.ValidString(desired.Parent) || strings.IndexFunc(desired.Parent, unicode.IsControl) >= 0 || !number(desired.Port, 1024, 65535) {
		return result, errors.New("请选择有效的父组并核对本地端口")
	}
	input := filepath.Join(dir, "input.yaml")
	if os.WriteFile(input, original, 0600) != nil {
		return result, errors.New("无法建立预览副本")
	}
	if previous.Injected {
		base := filepath.Join(dir, "base.yaml")
		if _, err := v.adapter("strip", input, base, previous.Parent, previous.Port); err != nil {
			return result, err
		}
		input = base
	}
	output := filepath.Join(dir, "candidate.yaml")
	report, err := v.adapter("inject_isolated", input, output, desired.Parent, desired.Port)
	if err != nil {
		return result, err
	}
	if report != "changed" {
		flag, names, _ := strings.Cut(report, "\n")
		if flag != "isolated" || names == "" {
			return result, errors.New(autoIncludeWarning)
		}
		result.isolated = splitGroups(names)
	}
	names, err := v.adapter("verify_scope", output, desired.Parent, desired.Port)
	if err != nil {
		return result, err
	}
	if !slices.Equal(splitGroups(names), result.isolated) {
		return result, errors.New(autoIncludeWarning)
	}
	if err := v.validate(output); err != nil {
		return result, err
	}
	result.data, err = safeConfig(output)
	return result, err
}

func previewToken(name string, source []byte, c linkState) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%x\x00%s\x00%s\x00%s\x00%s", name, sha256.Sum256(source), c.Revision, c.Parent, c.Port, c.Isolation))))
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
