package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"strings"
)

// Only handle the small gzip/tar IPK format produced by build.py. Read
// metadata in memory, never unpack an archive onto the router filesystem.
func ipkMember(src io.Reader, name string, archiveLimit, memberLimit int64) ([]byte, bool) {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, false
	}
	defer gz.Close()
	t := tar.NewReader(io.LimitReader(gz, archiveLimit))
	var data []byte
	for {
		h, err := t.Next()
		if err == io.EOF {
			return data, data != nil
		}
		if err != nil || h.Typeflag != tar.TypeReg {
			return nil, false
		}
		if strings.TrimPrefix(h.Name, "./") != name {
			continue
		}
		if data != nil || h.Size <= 0 || h.Size > memberLimit {
			return nil, false
		}
		data, err = io.ReadAll(t)
		if err != nil {
			return nil, false
		}
	}
}

// The GitHub digest identifies the bytes but cannot catch a publisher
// accidentally uploading the wrong package under the expected filename.
func managerIPK(path, version string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	control, ok := ipkMember(f, "control.tar.gz", coreLimit+128<<10, 64<<10)
	if !ok {
		return false
	}
	metadata, ok := ipkMember(bytes.NewReader(control), "control", 128<<10, 8192)
	return ok && managerMetadata(string(metadata), version)
}

func managerMetadata(metadata, version string) bool {
	required := map[string]string{"package": "luci-app-tsubasa", "version": version, "architecture": "x86_64"}
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSuffix(metadata, "\n"), "\n") {
		key, value, ok := strings.Cut(line, ": ")
		key = strings.ToLower(key)
		if !ok || key == "" || strings.TrimSpace(key) != key || seen[key] {
			return false
		}
		seen[key] = true
		if want, check := required[key]; check && value != want {
			return false
		}
	}
	return seen["package"] && seen["version"] && seen["architecture"]
}
