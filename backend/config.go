package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const supported = "1.0.0-rc.2.5"

// All public settings are strings, as in UCI. Never include the password here:
// this structure also forms the status reply.
type Settings struct {
	Host      string `json:"host"`
	Port      string `json:"port"`
	Listen    string `json:"listen"`
	Transport string `json:"transport"`
	SNI       string `json:"sni"`
	Obfs      string `json:"obfs"`
	Paths     string `json:"paths"`
	FEC       string `json:"fec"`
	TCP       string `json:"tcp"`
	UDP       string `json:"udp"`
}

var label = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func hostname(s string) bool {
	if len(s) > 253 || strings.Trim(s, "0123456789.") == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}

func number(s string, low, high int) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n >= low && n <= high && strconv.Itoa(n) == s
}

func (c Settings) check() error {
	if addr, err := netip.ParseAddr(c.Host); err == nil {
		if addr.Zone() != "" || !addr.Unmap().IsGlobalUnicast() {
			return errors.New("端点不能是回环、链路本地或广播地址")
		}
	} else if !hostname(c.Host) {
		return errors.New("请输入有效域名或 IP 地址")
	}
	if !number(c.Port, 1, 65535) || !number(c.Listen, 1024, 65535) {
		return errors.New("服务器端口须为 1–65535，本地端口须为 1024–65535")
	}
	switch c.Transport {
	case "", "udp", "tcp", "auto":
	default:
		return errors.New("仅支持 UDP、TCP 和 auto")
	}
	if c.SNI != "" && (!hostname(c.SNI) || (c.Transport != "tcp" && c.Transport != "auto")) {
		return errors.New("SNI 须为域名，且只可用于 TCP 或 auto")
	}
	if c.Paths != "" && (!number(c.Paths, 1, 16) || (c.Transport != "" && c.Transport != "udp")) {
		return errors.New("多路径仅适用于 UDP，范围 1–16")
	}
	switch c.Obfs {
	case "", "none", "enabled", "tls":
	default:
		return errors.New("混淆模式无效")
	}
	for _, v := range []string{c.FEC, c.TCP, c.UDP} {
		if v != "" && v != "true" && v != "false" {
			return errors.New("纠错或流模式无效")
		}
	}
	return nil
}

func validPassword(s string) bool {
	return len(s) <= 1024 && strings.TrimSpace(s) != "" && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// rc.2.5 rejects nodes in SOCKS mode. Use the single-server form, with
// strconv.Quote matching the upstream conf parser's strconv.Unquote.
func (c Settings) render(password string) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	if !validPassword(password) {
		return nil, errors.New("请填写有效凭据（最多 1024 字节，不含控制字符）")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "server = %q\npassword = %q\nsocks-listen = %q\n", net.JoinHostPort(c.Host, c.Port), password, "127.0.0.1:"+c.Listen)
	if c.Transport != "" {
		fmt.Fprintf(&b, "transport = %q\n", c.Transport)
	}
	if c.SNI != "" {
		fmt.Fprintf(&b, "tcp-sni = %q\n", c.SNI)
	}
	if c.Paths != "" {
		fmt.Fprintf(&b, "paths = %s\n", c.Paths)
	}
	if c.Obfs != "" {
		fmt.Fprintf(&b, "\n[obfs]\nenabled = %t\n", c.Obfs != "none")
		if c.Obfs == "tls" {
			b.WriteString("prefix = \"tls\"\n")
		}
	}
	if c.FEC != "" {
		fmt.Fprintf(&b, "\n[fec]\nenabled = %s\n", c.FEC)
	}
	if c.TCP != "" || c.UDP != "" {
		b.WriteString("\n[streams]\n")
	}
	if c.TCP != "" {
		fmt.Fprintf(&b, "tcp = %s\n", c.TCP)
	}
	if c.UDP != "" {
		fmt.Fprintf(&b, "udp = %s\n", c.UDP)
	}
	return []byte(b.String()), nil
}
