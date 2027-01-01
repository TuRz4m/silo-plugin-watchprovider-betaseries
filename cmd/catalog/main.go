// Command catalog writes the catalog.json that Silo reads to install and
// update this plugin.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

type catalog struct {
	Plugins []catalogPlugin `json:"plugins"`
}

type catalogPlugin struct {
	// Silo decodes this with encoding/json, not protojson, so enums must be
	// numbers. Marshalling the SDK type with encoding/json gives that form.
	Manifest     *pluginv1.PluginManifest `json:"manifest"`
	RepoURL      string                   `json:"repo_url"`
	ChecksumsURL string                   `json:"checksums_url"`
	Binaries     map[string]binary        `json:"binaries"`
}

type binary struct {
	URL      string `json:"url"`
	Checksum string `json:"checksum"`
}

func buildCatalog(manifestJSON []byte, version, repoURL, distDir string) ([]byte, error) {
	m, err := manifest.Load(manifestJSON)
	if err != nil {
		return nil, fmt.Errorf("load manifest: %w", err)
	}
	if m.GetVersion() != version {
		return nil, fmt.Errorf("version %q does not match manifest version %q", version, m.GetVersion())
	}
	m.Checksum = "" // differs per platform; each binary has its own below

	releaseURL := repoURL + "/releases/download/v" + version
	binaries := make(map[string]binary, len(m.GetSupportedPlatforms()))
	for _, platform := range m.GetSupportedPlatforms() {
		name := "plugin-" + platform.GetOs() + "-" + platform.GetArch()
		data, err := os.ReadFile(filepath.Join(distDir, name))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		sum := sha256.Sum256(data)
		binaries[platform.GetOs()+"/"+platform.GetArch()] = binary{
			URL:      releaseURL + "/" + name,
			Checksum: hex.EncodeToString(sum[:]),
		}
	}
	return json.MarshalIndent(catalog{Plugins: []catalogPlugin{{
		Manifest:     m,
		RepoURL:      repoURL,
		ChecksumsURL: releaseURL + "/checksums.txt",
		Binaries:     binaries,
	}}}, "", "  ")
}

func run() error {
	manifestPath := flag.String("manifest", "manifest.json", "plugin manifest")
	version := flag.String("version", "", "release version, without the v")
	repoURL := flag.String("repo", "", "GitHub repository URL")
	distDir := flag.String("dist", "dist", "directory with the built binaries")
	flag.Parse()

	manifestJSON, err := os.ReadFile(*manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	data, err := buildCatalog(manifestJSON, *version, *repoURL, *distDir)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(*distDir, "catalog.json"), append(data, '\n'), 0o644)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "catalog:", err)
		os.Exit(1)
	}
}
