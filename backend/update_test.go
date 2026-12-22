package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAppVersions(t *testing.T) {
	for _, next := range []string{"0.5.0-10", "0.6.0-1", "1.0.0-1"} {
		if !newerApp(next, "0.5.0-9") {
			t.Error(next)
		}
	}
	for _, next := range []string{"0.5.0-9", "0.4.9-999", "0.5.0-9/", "../v1", "0.6.0-1\n", ""} {
		if newerApp(next, "0.5.0-9") {
			t.Error(next)
		}
	}
}
func TestAppReleasePolicy(t *testing.T) {
	name := "luci-app-tsubasa_0.5.0-20_x86_64.ipk"
	sha := strings.Repeat("a", 64)
	good := `{"tag_name":"luci-v0.5.0-20","draft":false,"prerelease":false,"assets":[{"name":"` + name + `","state":"uploaded","size":3000,"browser_download_url":"` + releaseBase + `luci-v0.5.0-20/` + name + `","digest":"sha256:` + sha + `"}]}`
	r, err := parseRelease([]byte(good))
	if err != nil || r.digest != sha || r.filename != name || r.version != "0.5.0-20" {
		t.Fatal(r, err)
	}
	for _, x := range [][2]string{{"false", "true"}, {"prerelease\":false", "prerelease\":true"}, {repo, "other/repo"}, {"3000", "99999999"}, {sha, "bad"}, {"x86_64", "arm64"}, {"uploaded", "pending"}, {"luci-v", "yamabiko-v"}} {
		if _, err := parseRelease([]byte(strings.Replace(good, x[0], x[1], 1))); err == nil {
			t.Fatal("accepted invalid asset", x)
		}
	}
}

func TestLastUpdateReport(t *testing.T) {
	const good = `{"at":"2026-12-22T04:23:01Z","state":"deferred","automatic":true,"target":"0.5.1-2"}`
	result := parseUpdateResult([]byte(good))
	if result == nil || !result.Automatic || result.State != "deferred" || result.Target != "0.5.1-2" {
		t.Fatal("valid updater status not recognized")
	}
	for _, fragment := range []string{"2026-12-22T04:23:01Z", "deferred", "0.5.1-2"} {
		if parseUpdateResult([]byte(strings.Replace(good, fragment, "private-token", 1))) != nil {
			t.Fatal("unexpected status data reached the client")
		}
	}
}

func TestFixedReleaseRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, s := range []string{latestAPI, releaseBase + "luci-v0.5.0-1/file.ipk", "https://release-assets.githubusercontent.com/a"} {
		req, tr, err := packageRequest(ctx, s)
		if err != nil || tr.Proxy != nil || req.URL.String() != s {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"http://github.com/", "https://127.0.0.1/", "https://github.com@192.168.1.1/"} {
		if _, _, err := packageRequest(ctx, s); err == nil {
			t.Fatal(s)
		}
	}
}
