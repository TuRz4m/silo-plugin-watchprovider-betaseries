package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testRepo = "https://github.com/owner/repo"

func writeDist(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readManifest(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func manifestVersion(t *testing.T) string {
	t.Helper()
	var m struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(readManifest(t), &m); err != nil {
		t.Fatal(err)
	}
	return m.Version
}

func TestBuildCatalog(t *testing.T) {
	version := manifestVersion(t)
	release := testRepo + "/releases/download/v" + version
	dist := writeDist(t, "plugin-linux-amd64", "plugin-linux-arm64")
	data, err := buildCatalog(readManifest(t), version, testRepo, dist)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Plugins []struct {
			Manifest struct {
				PluginID     string `json:"plugin_id"`
				Version      string `json:"version"`
				Checksum     string `json:"checksum"`
				Capabilities []struct {
					WatchSync struct {
						AuthMethods []any `json:"auth_methods"`
					} `json:"watch_sync_provider"`
				} `json:"capabilities"`
			} `json:"manifest"`
			RepoURL      string `json:"repo_url"`
			ChecksumsURL string `json:"checksums_url"`
			Binaries     map[string]struct{ URL, Checksum string }
		}
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("catalog is not valid JSON: %v", err)
	}
	if len(got.Plugins) != 1 {
		t.Fatalf("got %d plugins, want 1", len(got.Plugins))
	}
	p := got.Plugins[0]
	if p.Manifest.PluginID != "turz4m.watchprovider.betaseries" || p.Manifest.Version != version || p.Manifest.Checksum != "" {
		t.Fatalf("manifest = %+v", p.Manifest)
	}
	// Silo decodes catalogs with encoding/json, which reads enums as numbers.
	if method := p.Manifest.Capabilities[0].WatchSync.AuthMethods[0]; method != float64(2) {
		t.Fatalf("auth method = %v (%T), want the number 2", method, method)
	}
	if p.RepoURL != testRepo || p.ChecksumsURL != release+"/checksums.txt" {
		t.Fatalf("URLs = %q, %q", p.RepoURL, p.ChecksumsURL)
	}
	if len(p.Binaries) != 2 {
		t.Fatalf("binaries = %v, want 2", p.Binaries)
	}
	sum := sha256.Sum256([]byte("plugin-linux-arm64"))
	arm := p.Binaries["linux/arm64"]
	if arm.URL != release+"/plugin-linux-arm64" || arm.Checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("arm64 = %+v", arm)
	}
}

func TestBuildCatalogErrors(t *testing.T) {
	full := writeDist(t, "plugin-linux-amd64", "plugin-linux-arm64")
	cases := map[string]struct {
		manifest      []byte
		version, dist string
		want          string
	}{
		"version differs from manifest": {readManifest(t), "0.0.0-other", full, "version"},
		"missing binary":                {readManifest(t), manifestVersion(t), writeDist(t, "plugin-linux-amd64"), "plugin-linux-arm64"},
		"broken manifest":               {[]byte("{"), "1.0.0", full, "manifest"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := buildCatalog(tc.manifest, tc.version, testRepo, tc.dist)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}
