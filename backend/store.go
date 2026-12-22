package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const configFile = "/etc/config/tsubasa"
const privateDir = "/etc/tsubasa"
const runtimeDir = "/var/run/tsubasa"
const runtimeFile = runtimeDir + "/yamabiko.toml"

var revisionPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Write next to the destination so the final rename never crosses mounts.
func replace(path string, data []byte, uid, gid int) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tsubasa-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil && uid >= 0 {
		if err = f.Chmod(0400); err == nil {
			err = f.Chown(uid, gid)
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type saved struct {
	Settings
	Revision string
	Previous string
}

func parseUCI(data []byte) (saved, error) {
	var c saved
	fields := map[string]*string{"host": &c.Host, "port": &c.Port, "listen": &c.Listen, "transport": &c.Transport, "sni": &c.SNI, "obfs": &c.Obfs, "paths": &c.Paths, "fec": &c.FEC, "tcp": &c.TCP, "udp": &c.UDP, "revision": &c.Revision, "previous": &c.Previous}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "tsubasa.main=client" || line == "" {
			continue
		}
		k, v, _ := strings.Cut(strings.TrimPrefix(line, "tsubasa.main."), "=")
		p, ok := fields[k]
		if !ok || len(v) < 2 || v[0] != '\'' || v[len(v)-1] != '\'' {
			return saved{}, errors.New("无法识别 UCI 字段")
		}
		*p = v[1 : len(v)-1]
	}
	if !revisionPattern.MatchString(c.Revision) || (c.Previous != "" && !revisionPattern.MatchString(c.Previous)) {
		return saved{}, errors.New("配置版本无效")
	}
	if err := c.check(); err != nil {
		return saved{}, err
	}
	return c, nil
}

func parseUCIFile(data []byte) (saved, bool) {
	var c saved
	fields := map[string]*string{"host": &c.Host, "port": &c.Port, "listen": &c.Listen, "transport": &c.Transport, "sni": &c.SNI, "obfs": &c.Obfs, "paths": &c.Paths, "fec": &c.FEC, "tcp": &c.TCP, "udp": &c.UDP, "revision": &c.Revision, "previous": &c.Previous}
	seen := make(map[string]bool, len(fields))
	header := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if !header {
			if line != "config client 'main'" {
				return saved{}, false
			}
			header = true
			continue
		}
		rest, ok := strings.CutPrefix(line, "option ")
		if !ok {
			return saved{}, false
		}
		k, v, ok := strings.Cut(rest, " ")
		if !ok || seen[k] {
			return saved{}, false
		}
		v = strings.TrimSpace(v)
		p, ok := fields[k]
		if !ok || len(v) < 2 || v[0] != '\'' || v[len(v)-1] != '\'' || strings.ContainsRune(v[1:len(v)-1], '\'') {
			return saved{}, false
		}
		seen[k] = true
		*p = v[1 : len(v)-1]
	}
	if !header || !revisionPattern.MatchString(c.Revision) || (c.Previous != "" && !revisionPattern.MatchString(c.Previous)) || c.check() != nil {
		return saved{}, false
	}
	return c, true
}

func load() (saved, error) {
	data, err := os.ReadFile(configFile)
	if os.IsNotExist(err) {
		return saved{}, nil
	}
	if err == nil {
		if c, ok := parseUCIFile(data); ok {
			return c, nil
		}
	}
	// An absolute package path bypasses /var/run/uci and uncommitted deltas.
	// Only the file published by persist may select a credential's endpoint.
	out, err := command("/sbin/uci", "-q", "show", configFile+".main")
	if err != nil {
		return saved{}, errors.New("无法读取 /etc/config/tsubasa")
	}
	return parseUCI(out)
}

func (c saved) password() string {
	if !revisionPattern.MatchString(c.Revision) {
		return ""
	}
	data, err := os.ReadFile(privateDir + "/" + c.Revision)
	if err != nil {
		return ""
	}
	return string(data)
}

func (c saved) previous(dir string) (saved, error) {
	var prev saved
	if revisionPattern.MatchString(c.Previous) {
		data, err := os.ReadFile(filepath.Join(dir, c.Previous+".json"))
		if err == nil && json.Unmarshal(data, &prev) == nil && prev.Revision == c.Previous && prev.check() == nil {
			return prev, nil
		}
	}
	return saved{}, errors.New("没有可回退的配置")
}

// A single UCI rename publishes the new settings and their immutable secret
// together. On power loss the live file always points at a complete generation.
func persist(path, dir string, old saved, c Settings, pw string) error {
	if _, err := c.render(pw); err != nil {
		return err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	rev := hex.EncodeToString(id[:])
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	if revisionPattern.MatchString(old.Revision) {
		backup, _ := json.Marshal(old)
		if err := replace(filepath.Join(dir, old.Revision+".json"), backup, -1, -1); err != nil {
			return err
		}
	}
	if err := replace(filepath.Join(dir, rev), []byte(pw), -1, -1); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("config client 'main'\n")
	if revisionPattern.MatchString(old.Revision) {
		fmt.Fprintf(&b, "\toption previous '%s'\n", old.Revision)
	}
	// Only validated, single-token values enter UCI, never a secret or URI.
	for _, pair := range [][2]string{{"revision", rev}, {"host", c.Host}, {"port", c.Port}, {"listen", c.Listen}, {"transport", c.Transport}, {"obfs", c.Obfs}, {"sni", c.SNI}, {"paths", c.Paths}, {"fec", c.FEC}, {"tcp", c.TCP}, {"udp", c.UDP}} {
		if pair[1] != "" {
			fmt.Fprintf(&b, "\toption %s '%s'\n", pair[0], pair[1])
		}
	}
	if err := replace(path, []byte(b.String()), -1, -1); err != nil {
		os.Remove(filepath.Join(dir, rev))
		return err
	}
	if revisionPattern.MatchString(old.Previous) && old.Previous != old.Revision {
		for _, suffix := range []string{"", ".json"} {
			if err := os.Remove(filepath.Join(dir, old.Previous+suffix)); err != nil && !os.IsNotExist(err) {
				return errors.New("新配置已保存，旧凭据未清理")
			}
		}
	}
	return nil
}
