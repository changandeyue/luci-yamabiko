package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Bind a manual reading to one process lifetime, even across a procd respawn
// with the same saved configuration. Field 22 follows the parenthesized comm.
func instanceID(id int) string {
	if id <= 0 {
		return ""
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", id))
	i := strings.LastIndexByte(string(b), ')')
	if err != nil || i < 0 {
		return ""
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 {
		return ""
	}
	return digest([]byte(strconv.Itoa(id) + ":" + f[19]))[:24]
}

// Verify the accepted socket, not just the listening port, before sending
// the controller header or SOCKS greeting. A dual-stack listener records
// both ends as IPv4-mapped addresses in tcp6 on OpenWrt x86_64.
func peerSocket(r io.Reader, loop string, server, client int) string {
	local, remote := fmt.Sprintf("%s:%04X", loop, server), fmt.Sprintf("%s:%04X", loop, client)
	s := bufio.NewScanner(r)
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) >= 10 && f[1] == local && f[2] == remote && f[3] == "01" && f[9] != "0" {
			return "socket:[" + f[9] + "]"
		}
	}
	return ""
}

func acceptedBy(id int, conn net.Conn) bool {
	server := conn.RemoteAddr().(*net.TCPAddr).Port
	client := conn.LocalAddr().(*net.TCPAddr).Port
	for name, loop := range map[string]string{"tcp": "0100007F", "tcp6": "0000000000000000FFFF00000100007F"} {
		file, err := os.Open("/proc/net/" + name)
		if err != nil {
			continue
		}
		socket := peerSocket(file, loop, server, client)
		file.Close()
		if socket == "" {
			continue
		}
		fds, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", id))
		for _, fd := range fds {
			if link, err := os.Readlink(fd); err == nil && link == socket {
				return true
			}
		}
	}
	return false
}

func localClient(port string, timeout time.Duration, owner func(net.Conn) bool, socks bool) *http.Client {
	endpoint := "127.0.0.1:" + port
	t := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			denied := errors.New("无法确认回环连接归属")
			if addr != endpoint || !number(port, 1, 65535) {
				return nil, denied
			}
			d := net.Dialer{Timeout: time.Second}
			conn, err := d.DialContext(ctx, "tcp4", endpoint)
			if err != nil {
				return nil, err
			}
			// The TCP handshake may finish just before accept().
			for i := 0; i < 5 && ctx.Err() == nil; i++ {
				if owner(conn) {
					return conn, nil
				}
				time.Sleep(20 * time.Millisecond)
			}
			conn.Close()
			return nil, denied
		}}
	if socks {
		t.Proxy = http.ProxyURL(&url.URL{Scheme: "socks5", Host: endpoint})
	}
	return &http.Client{Transport: t, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func limitedGET(client *http.Client, target, key string, limit int64) ([]byte, string) {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, "failed"
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := client.Do(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return nil, "certificate"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, "timeout"
		}
		return nil, "failed"
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "http"
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, "invalid"
	}
	return b, ""
}

func selection(data []byte, parent string) string {
	const group, node = "Tsubasa", "TS · 自建 VPS"
	var body struct {
		Proxies map[string]struct {
			Type, Now string
			All       []string
		}
	}
	if json.Unmarshal(data, &body) != nil || body.Proxies == nil || parent == "" {
		return "unknown"
	}
	p, g, n := body.Proxies[parent], body.Proxies[group], body.Proxies[node]
	if p.Type != "Selector" || slices.Index(p.All, group) < 0 || p.Now == "" || !slices.Contains(p.All, p.Now) ||
		g.Type != "Selector" || !slices.Equal(g.All, []string{node}) || g.Now != node || !strings.EqualFold(n.Type, "Socks5") {
		return "mismatch"
	}
	if p.Now == group {
		return "selected"
	}
	return "other"
}

func controllerSelection(parent string) string {
	port := ocOption("cn_port")
	core, err := os.Stat(clashBinary)
	if err != nil || !number(port, 1, 65535) {
		return "unknown"
	}
	var ids []int
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		id, e := strconv.Atoi(entry.Name())
		if e != nil || id <= 0 {
			continue
		}
		exe, e := os.Stat("/proc/" + entry.Name() + "/exe")
		if e == nil && os.SameFile(core, exe) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return "unknown"
	}
	client := localClient(port, 2*time.Second, func(conn net.Conn) bool {
		for _, id := range ids {
			if acceptedBy(id, conn) {
				exe, e := os.Stat(fmt.Sprintf("/proc/%d/exe", id))
				return e == nil && os.SameFile(core, exe)
			}
		}
		return false
	}, false)
	data, _ := limitedGET(client, "http://127.0.0.1:"+port+"/proxies", ocOption("dashboard_password"), 4<<20)
	return selection(data, parent)
}

func exitVerdict(data []byte, trace bool, host string) string {
	ip := strings.TrimSpace(string(data))
	if trace {
		var found []string
		for _, line := range strings.Split(ip, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "ip="); ok {
				found = append(found, v)
			}
		}
		if len(found) != 1 {
			return "invalid"
		}
		ip = found[0]
	}
	if !publicEndpoint(ip) {
		return "invalid"
	}
	if !publicEndpoint(host) {
		return "public"
	}
	if ip == host {
		return "match"
	}
	return "different"
}

func checkExits(client *http.Client, host string) response {
	// Only fixed targets; ipify's hostname is passed to SOCKS, not resolved locally.
	type reading struct {
		name   string
		result response
	}
	ch := make(chan reading, 2)
	for name, target := range map[string]string{"cloudflare": "https://1.1.1.1/cdn-cgi/trace", "ipify": "https://api.ipify.org/"} {
		go func() {
			start := time.Now()
			data, code := limitedGET(client, target, "", 4096)
			if code == "" {
				code = exitVerdict(data, name == "cloudflare", host)
			}
			ch <- reading{name, response{"code": code, "ms": time.Since(start).Milliseconds()}}
		}()
	}
	r := response{}
	for range 2 {
		v := <-ch
		r[v.name] = v.result
	}
	return r
}

func exitCheck(req request) response {
	stale := response{"state": "stale"}
	if !revisionPattern.MatchString(req.Revision) || req.Instance == "" {
		return stale
	}
	// Separate, nonblocking lock on the runtime generation; never hold the
	// write/guard lock during external I/O. No probe data is persisted.
	unlock, err := probeLock()
	if err != nil {
		return response{"state": "unavailable"}
	}
	defer unlock()
	c, err := load()
	if err != nil || c.Revision != req.Revision {
		return stale
	}
	linked := readLink(linkPath).Parent != ""
	id, _, err := readProcd(linked)
	valid := func() bool {
		active, e := os.ReadFile(runtimeDir + "/revision")
		return e == nil && string(active) == c.Revision && instanceID(id) == req.Instance && ownedPort(id) == c.Listen
	}
	if err != nil || !valid() {
		return stale
	}
	client := localClient(c.Listen, 8*time.Second, func(conn net.Conn) bool {
		return acceptedBy(id, conn) && instanceID(id) == req.Instance
	}, true)
	result := checkExits(client, c.Host)
	now, e := load()
	if e != nil || now != c || !valid() {
		return stale
	}
	result["state"] = "complete"
	return result
}
