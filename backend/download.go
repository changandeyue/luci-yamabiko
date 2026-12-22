package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const coreCache = "/var/run/tsubasa-cores"
const coreLimit = 8 << 20
const noPackage = "没有匹配的 IPK，请检查发布源或更新 opkg 软件列表"

// Only an administrator or the package builder can set a distribution directory.
// Do not accept a URL, filename, checksum or opkg argument from RPC.
func coreURL(base string, p corePackage) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	raw := base + "/" + p.filename()
	if strings.Contains(base, "?") || !subscriptionURL(raw) {
		return ""
	}
	return raw
}

var feedName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Consult already downloaded opkg lists only; opening a page must not run
// opkg update, contact a server or trust an index to select executable code.
func coreSources() map[string]string {
	urls := map[string]string{}
	for _, path := range []string{privateDir + "/core-source", "/usr/share/tsubasa/core-source"} {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		for _, p := range corePackages {
			urls[p.version] = coreURL(string(data), p)
		}
		return urls
	}
	configs, _ := filepath.Glob("/etc/opkg/*.conf")
	for _, path := range append(configs, "/etc/opkg.conf") {
		data, _ := os.ReadFile(path)
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 3 || (f[0] != "src/gz" && f[0] != "src") || !feedName.MatchString(f[1]) || !strings.HasPrefix(f[2], "https://") {
				continue
			}
			index, err := os.Open(filepath.Join("/var/opkg-lists", f[1]))
			if err != nil {
				continue
			}
			indexCoreURLs(index, f[2], urls)
			index.Close()
		}
	}
	for _, p := range corePackages {
		if urls[p.version] == "" {
			urls[p.version] = releaseBase + "yamabiko-v" + p.version + "/" + p.filename()
		}
	}
	return urls
}

func indexCoreURLs(input io.Reader, base string, urls map[string]string) {
	reader := bufio.NewReader(input)
	var src io.Reader = reader
	if head, _ := reader.Peek(2); string(head) == "\x1f\x8b" {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			return
		}
		defer gz.Close()
		src = gz
	}
	s := bufio.NewScanner(io.LimitReader(src, 32<<20))
	for s.Scan() {
		if !bytes.HasPrefix(s.Bytes(), []byte("Filename: ")) {
			continue
		}
		name := strings.TrimPrefix(s.Text(), "Filename: ")
		for _, p := range corePackages {
			if name == p.filename() && urls[p.version] == "" {
				urls[p.version] = coreURL(base, p)
			}
		}
	}
}

func coreCached(p corePackage) bool {
	return checkCorePackage(p, coreCache, "") || checkCorePackage(p, "/tmp", "")
}

// Fetch one pinned file per call to stay within the rpcd timeout. Downloading
// never mutates the service or takes the guard lock; coreInstall rechecks both.
func coreFetch(version string) (response, error) {
	if !compatible(version) {
		return nil, errors.New("不支持的核心版本")
	}
	unlock, err := downloadLock()
	if err != nil {
		return nil, errors.New("正在下载内核，请稍后重试")
	}
	defer unlock()
	for _, p := range corePackages {
		if p.version != version {
			continue
		}
		if !coreCached(p) {
			raw := coreSources()[version]
			if raw == "" {
				return nil, errors.New(noPackage)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
			defer cancel()
			req, transport, err := packageRequest(ctx, raw)
			if err != nil {
				return nil, errors.New("无法连接 HTTPS 软件源，请检查 DNS 和网络")
			}
			if err := downloadIPK(req, transport, p, coreCache); err != nil {
				return nil, err
			}
		}
		return response{"ok": true}, nil
	}
	return nil, errors.New(noPackage)
}

// GitHub release attachments use a signed redirect to a separate CDN. Pin the
// second host independently; never let http.Client reuse the first pinned dialer.
func releaseAssetURL(from, to *url.URL) bool {
	return from.Host == "github.com" && strings.Contains(from.Path, "/releases/download/") &&
		to.Host == "release-assets.githubusercontent.com" && subscriptionURL(to.String())
}

func downloadIPK(req *http.Request, transport http.RoundTripper, p corePackage, dir string) error {
	return downloadPackage(req, transport, p.filename(), p.digest, dir)
}

func downloadPackage(req *http.Request, transport http.RoundTripper, filename, expected, dir string) error {
	failed := errors.New("下载 IPK 失败，请检查软件源、证书、网络和可用空间")
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return failed
	}
	if resp.StatusCode == http.StatusFound {
		resp.Body.Close()
		to, err := resp.Location()
		if err != nil || !releaseAssetURL(req.URL, to) {
			return failed
		}
		next, pinned, err := packageRequest(req.Context(), to.String())
		if err != nil {
			return failed
		}
		client.Transport = pinned
		resp, err = client.Do(next)
		if err != nil {
			return failed
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errors.New(noPackage)
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > coreLimit || resp.ContentLength == 0 {
		return failed
	}
	if os.MkdirAll(dir, 0700) != nil || os.Chmod(dir, 0700) != nil {
		return failed
	}
	f, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return failed
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, coreLimit+1))
	if f.Close() != nil || err != nil || n <= 0 || n > coreLimit {
		return failed
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return errors.New("IPK 的 SHA256 与预期校验值不符，已拒绝安装")
	}
	if os.Rename(f.Name(), filepath.Join(dir, filename)) != nil {
		return failed
	}
	return nil
}
