package main

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const subscriptionLimit = 256 << 10

// Also exclude the special-purpose AS112, AMT and deprecated 6to4 blocks
// not covered by publicEndpoint. Apply the same policy to DNS answers.
var subscriptionSpecial = regexp.MustCompile(`^192\.(31\.196|52\.193|88\.99|175\.48)\.`)
var subscriptionLocal = regexp.MustCompile(`(?i)(^|\.)(localhost|local|lan|internal|home|home\.arpa|onion|[0-9]+|0x[0-9a-f]+)$`)

func subscriptionURL(raw string) bool {
	if len(raw) > 4096 || !utf8.ValidString(raw) || strings.ContainsAny(raw, "#\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" {
		return false
	}
	if decoded, err := url.PathUnescape(raw); err != nil || strings.IndexFunc(decoded, unicode.IsControl) >= 0 {
		return false
	}
	host := u.Hostname()
	if u.Host != host && u.Host != host+":443" {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Is4() && publicEndpoint(host) && !subscriptionSpecial.MatchString(host)
	}
	// No search-domain shorthand or legacy numeric/hex address syntax.
	return hostname(host) && strings.Contains(host, ".") && !subscriptionLocal.MatchString(host)
}

func fetchSubscription(raw string) ([]profile, int, error) {
	if !subscriptionURL(raw) {
		return nil, 0, errors.New("订阅地址须为公网 HTTPS 地址（端口 443）")
	}
	// Never return a resolver, HTTP or TLS error: it may include the secret URL.
	failed := errors.New("无法安全获取订阅，请检查地址、网络和响应大小")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, transport, err := pinnedHTTPS(ctx, raw)
	if err != nil {
		return nil, 0, failed
	}
	return readSubscriptionHTTP(req, transport)
}

func pinnedHTTPS(ctx context.Context, raw string) (*http.Request, *http.Transport, error) {
	failed := errors.New("HTTPS 连接检查失败")
	if !subscriptionURL(raw) {
		return nil, nil, failed
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, nil, failed
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", req.URL.Hostname())
	if err != nil || len(ips) == 0 {
		return nil, nil, failed
	}
	for _, ip := range ips {
		host := ip.Unmap().String()
		if !publicEndpoint(host) || subscriptionSpecial.MatchString(host) {
			return nil, nil, failed
		}
	}
	// Retain the original hostname for Host, SNI and certificate verification.
	// Only the socket uses the vetted literal; no proxy or second resolution.
	pinned := net.JoinHostPort(ips[0].Unmap().String(), "443")
	deadline, _ := ctx.Deadline()
	dialer := net.Dialer{Deadline: deadline}
	transport := &http.Transport{
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 32 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, "tcp4", pinned)
			if err != nil {
				return nil, err
			}
			// The transport can finish a TLS handshake after a request
			// is canceled. Bound the socket by the same overall deadline.
			if err := conn.SetDeadline(deadline); err != nil {
				conn.Close()
				return nil, err
			}
			return conn, nil
		},
	}
	return req, transport, nil
}

func readSubscriptionHTTP(req *http.Request, transport *http.Transport) ([]profile, int, error) {
	failed := errors.New("订阅服务未返回有效响应，请检查证书、地址和响应大小")
	client := http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, failed
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > subscriptionLimit {
		return nil, 0, failed
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, subscriptionLimit+1))
	if err != nil || len(data) > subscriptionLimit {
		return nil, 0, failed
	}
	return parseSubscription(data)
}

// Match link.js rather than net/url's username:password split. The entire
// user field is one credential, including literal colons and plus signs.
var shareScheme = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.-]*)://.`)
var subscriptionLink = regexp.MustCompile(`^tsubasa://([^@/?#]+)@(\[[0-9a-fA-F:]+\]|[a-zA-Z0-9.-]+):([0-9]{1,5})(?:\?([^#]*))?(?:#(.*))?$`)

func parseSubscription(data []byte) ([]profile, int, error) {
	bad := errors.New("订阅内容无效，仅支持最多 48 条有效的 Tsubasa 分享链接")
	if len(data) == 0 || len(data) > subscriptionLimit {
		return nil, 0, bad
	}
	text := strings.Trim(strings.TrimPrefix(string(data), "\uFEFF"), " \t\r\n")
	// A mixed list may begin with a different protocol. Base64 never contains ':'.
	if !strings.Contains(text, "://") {
		enc := base64.StdEncoding
		if strings.ContainsAny(text, "-_") {
			enc = base64.URLEncoding
		}
		if !strings.HasSuffix(text, "=") {
			enc = enc.WithPadding(base64.NoPadding)
		}
		decoded, err := enc.Strict().DecodeString(text)
		if err != nil {
			return nil, 0, bad
		}
		text = strings.TrimPrefix(string(decoded), "\uFEFF")
	}
	var nodes []profile
	skipped := 0
	for text != "" {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		line = strings.Trim(strings.TrimSuffix(line, "\r"), " \t")
		if line == "" {
			continue
		}
		// Discard foreign links before checking Tsubasa-specific sizes, syntax
		// and capacity. Never parse, follow or echo their contents.
		if scheme := shareScheme.FindStringSubmatch(line); scheme != nil {
			if !strings.EqualFold(scheme[1], "tsubasa") {
				skipped++
				continue
			}
			line = "tsubasa" + line[len(scheme[1]):]
		}
		if len(nodes) >= 48 || len(line) > 4096 || !utf8.ValidString(line) || strings.ContainsRune(line, '\\') ||
			strings.IndexFunc(line, unicode.IsSpace) >= 0 || strings.IndexFunc(line, unicode.IsControl) >= 0 {
			return nil, 0, bad
		}
		m := subscriptionLink.FindStringSubmatch(line)
		if m == nil {
			return nil, 0, bad
		}
		password, err := url.PathUnescape(m[1])
		if err != nil {
			return nil, 0, bad
		}
		host := m[2]
		if host[0] == '[' {
			host = host[1 : len(host)-1]
			if ip, err := netip.ParseAddr(host); err != nil || !ip.Is6() {
				return nil, 0, bad
			}
		}
		port, _ := strconv.Atoi(m[3]) // one to five decimal digits
		c := Settings{Host: host, Port: strconv.Itoa(port), Listen: "10808"}
		if m[4] != "" {
			// ParseQuery silently skips empty fields and accepts bare keys.
			for _, field := range strings.Split(m[4], "&") {
				if !strings.Contains(field, "=") {
					return nil, 0, bad
				}
			}
			q, err := url.ParseQuery(m[4])
			if err != nil {
				return nil, 0, bad
			}
			for key, values := range q {
				if len(values) != 1 || (key != "transport" && key != "obfs" && key != "sni") {
					return nil, 0, bad
				}
			}
			c.Transport = strings.ToLower(q.Get("transport"))
			c.Obfs = strings.ToLower(q.Get("obfs"))
			c.SNI = q.Get("sni")
			if (c.Transport != "" && c.Transport != "udp" && c.Transport != "tcp") ||
				(c.Obfs != "" && c.Obfs != "none" && c.Obfs != "tls") || (c.SNI != "" && c.Transport != "tcp") {
				return nil, 0, bad
			}
		}
		if _, err := c.render(password); err != nil {
			return nil, 0, bad
		}
		name, err := url.PathUnescape(m[5])
		if err != nil || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 48 || strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return nil, 0, bad
		}
		nodes = append(nodes, profile{Name: strings.TrimSpace(name), Config: c, Password: password, Remote: true})
	}
	if len(nodes) == 0 {
		return nil, skipped, errors.New("订阅中没有可用的 Tsubasa 节点，保留原列表")
	}
	// Names are public. Check even escaped copies of links and credentials,
	// including credentials from a different line, before publishing any node.
	for i, node := range nodes {
		if node.Name == "" {
			nodes[i].Name = "订阅节点 " + strconv.Itoa(i+1)
			continue
		}
		for name := node.Name; ; {
			if strings.Contains(name, "://") || strings.Contains(strings.ToLower(name), "tsubasa:") {
				return nil, 0, bad
			}
			for _, other := range nodes {
				if strings.Contains(name, other.Password) {
					return nil, 0, bad
				}
			}
			next, err := url.PathUnescape(name)
			if err != nil || next == name {
				break
			}
			name = next
		}
	}
	return nodes, skipped, nil
}
