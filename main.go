// Command plugin is a Silo watch provider that syncs profiles with BetaSeries.
package main

import (
	_ "embed"

	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/provider"
)

//go:embed manifest.json
var manifestJSON []byte

// version is set by the release build. Empty keeps the manifest's version.
var version string

func main() {
	login := provider.NewDeviceAuthorization()
	runtime.ServeManifestWithOptions(manifestJSON, version,
		runtime.CapabilityServers{WatchSyncProvider: provider.NewServer()},
		runtime.WithWatchSyncDeviceAuthorization(login),
		runtime.WithConfigurationChecks(login.ConfigurationCheck()))
}
