package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoreDistribution(t *testing.T) {
	p := corePackages[1]
	if _, err := coreFetch("../bad"); err == nil {
		t.Fatal("invalid version accepted")
	}
	for _, base := range []string{"", "http://feed.example", "https://user@feed.example", "https://feed.example/?key", "https://127.0.0.1", "https://feed.example:8443", "https://feed.example/#key"} {
		if coreURL(base, p) != "" {
			t.Errorf("accepted %q", base)
		}
	}
	list := "Filename: ../" + corePackages[0].filename() + "\n\nPackage: yamabiko\nFilename: " + p.filename() + "\n"
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	io.WriteString(z, list)
	z.Close()
	for _, data := range [][]byte{[]byte(list), packed.Bytes()} {
		urls := map[string]string{}
		indexCoreURLs(bytes.NewReader(data), "https://mirror.example/dist/", urls)
		if len(urls) != 1 || urls[p.version] != "https://mirror.example/dist/"+p.filename() {
			t.Fatal(urls)
		}
	}
}

func TestReleaseRedirect(t *testing.T) {
	from, _ := http.NewRequest("GET", "https://github.com/org/project/releases/download/v1/test.ipk", nil)
	for _, raw := range []string{"https://release-assets.githubusercontent.com/a?sig=x", "https://release-assets.githubusercontent.com.example.org/a", "http://release-assets.githubusercontent.com/a", "https://user@release-assets.githubusercontent.com/a", "https://127.0.0.1/a"} {
		to, _ := http.NewRequest("GET", raw, nil)
		if releaseAssetURL(from.URL, to.URL) != strings.HasSuffix(raw, "?sig=x") {
			t.Fatal(raw)
		}
	}
}

func TestCoreHTTPS(t *testing.T) {
	p := corePackage{core301, digest([]byte("expected"))}
	dir := t.TempDir()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			io.WriteString(w, "expected")
		case "/redirect":
			http.Redirect(w, r, "/forbidden", 302)
		case "/missing":
			http.NotFound(w, r)
		case "/bad":
			io.WriteString(w, "private")
		case "/oversize":
			w.Header().Set("Content-Length", fmt.Sprint(coreLimit+1))
		default:
			t.Error("unexpected request")
		}
	}))
	defer s.Close()
	for _, path := range []string{"/ok", "/redirect", "/missing", "/bad", "/oversize"} {
		req, _ := http.NewRequest(http.MethodGet, s.URL+path+"?private", nil)
		err := downloadIPK(req, s.Client().Transport, p, dir)
		if (err == nil) != (path == "/ok") || (err != nil && strings.Contains(err.Error(), "private")) {
			t.Fatal(path, err)
		}
		files, _ := os.ReadDir(dir)
		if len(files) != 1 || !checkCorePackage(p, dir, "") {
			t.Fatal("cache replaced or temporary file left behind")
		}
	}
}

func TestCoreReleaseDownload(t *testing.T) {
	for _, p := range corePackages {
		path := filepath.Join("..", "dist", p.filename())
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skip("build the core packages first")
		}
		s := httptest.NewTLSServer(http.FileServer(http.Dir(filepath.Dir(path))))
		req, _ := http.NewRequest(http.MethodGet, s.URL+"/"+p.filename(), nil)
		dir := t.TempDir()
		err := downloadIPK(req, s.Client().Transport, p, dir)
		s.Close()
		if err != nil || !checkCorePackage(p, dir, t.TempDir()) {
			t.Fatalf("%s: %v", p.version, err)
		}
	}
}
