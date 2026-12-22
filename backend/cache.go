package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// RAM-only cache for read-only polling metadata. Never stores secrets, URLs,
// configs or event lines; write/mutation paths always bypass these caches.
var statusCacheDir = "/var/run/tsubasa-cache"

func ensureCacheDir(dir string) bool {
	if cacheDirSafe(dir) {
		return true
	}
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return false
	}
	return cacheDirSafe(dir)
}

func readCache(dir, name string, dst any) bool {
	if !cacheDirSafe(dir) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || len(data) > 4096 {
		return false
	}
	return json.Unmarshal(data, dst) == nil
}

func writeCache(dir, name string, src any) {
	if !ensureCacheDir(dir) {
		return
	}
	data, err := json.Marshal(src)
	if err != nil || len(data) > 4096 {
		return
	}
	path := filepath.Join(dir, name)
	f, err := os.CreateTemp(dir, ".c-*")
	if err != nil {
		return
	}
	tmp := f.Name()
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(0600)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil || os.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
	}
}

type versionCacheEntry struct {
	Stamp   string `json:"s"`
	Version string `json:"v"`
}

func cachedVersion(cacheDir, bin string, probe func() string) string {
	stamp, ok := fileStamp(bin)
	if ok {
		var entry versionCacheEntry
		if readCache(cacheDir, "version.json", &entry) && entry.Stamp == stamp &&
			(entry.Version == "unknown" || versionRE.MatchString("yamabiko "+entry.Version+" (wire protocol ")) {
			return entry.Version
		}
	}
	v := probe()
	if ok && v != "" {
		// Re-check stamp to avoid caching a version from a binary replaced mid-probe.
		if after, same := fileStamp(bin); same && after == stamp {
			writeCache(cacheDir, "version.json", versionCacheEntry{Stamp: stamp, Version: v})
		}
	}
	return v
}

type libraryCacheEntry struct {
	Stamp      string `json:"s"`
	Generation string `json:"g"`
	NodeCount  int    `json:"n"`
	HasError   bool   `json:"e"`
}

func cachedLibrarySummary(cacheDir, dir string) (string, int, bool) {
	path := filepath.Join(dir, libraryFile)
	stamp, ok := fileStamp(path)
	if !ok {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return "", 0, false
		}
		b, err := readLibrary(dir)
		return b.Generation, len(b.Nodes), err != nil
	}
	var entry libraryCacheEntry
	if readCache(cacheDir, "library.json", &entry) && entry.Stamp == stamp &&
		(entry.HasError || (revisionPattern.MatchString(entry.Generation) && entry.NodeCount >= 0 && entry.NodeCount <= manualLimit+48)) {
		return entry.Generation, entry.NodeCount, entry.HasError
	}
	b, err := readLibrary(dir)
	if after, same := fileStamp(path); same && after == stamp {
		writeCache(cacheDir, "library.json", libraryCacheEntry{
			Stamp: stamp, Generation: b.Generation, NodeCount: len(b.Nodes), HasError: err != nil,
		})
	}
	return b.Generation, len(b.Nodes), err != nil
}

type scopeCacheEntry struct {
	Key string `json:"k"`
	OK  bool   `json:"o"`
	Msg string `json:"m"`
}

func cachedVerifyScope(cacheDir, path, scriptPath, parent, port, isolation string, run func() (string, error)) (bool, string) {
	fileSt, fileOK := fileStamp(path)
	scriptSt, scriptOK := fileStamp(scriptPath)
	canCache := fileOK && scriptOK
	var key string
	if canCache {
		key = digest([]byte(strings.Join([]string{fileSt, scriptSt, path, parent, port, isolation}, "\x00")))
		var entry scopeCacheEntry
		if readCache(cacheDir, "scope.json", &entry) && entry.Key == key {
			return entry.OK, entry.Msg
		}
	}
	names, err := run()
	var ok bool
	var msg string
	switch {
	case err != nil:
		ok, msg = false, "尚未在最终生成配置中确认联动，请检查其他覆写"
	case isolationScope(splitGroups(names)) != isolation:
		ok, msg = false, "最终生成配置的自动组范围已改变，请检查其他覆写并重新预览"
	default:
		ok, msg = true, ""
	}
	if canCache {
		if afterFile, fOK := fileStamp(path); fOK && afterFile == fileSt {
			if afterScript, sOK := fileStamp(scriptPath); sOK && afterScript == scriptSt {
				writeCache(cacheDir, "scope.json", scopeCacheEntry{Key: key, OK: ok, Msg: msg})
			}
		}
	}
	return ok, msg
}
