// Command plugin is a Silo plugin that syncs profiles with BetaSeries and shows
// its public ratings.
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
	ratings := provider.NewPublicRatings()
	runtime.ServeManifestWithOptions(manifestJSON, version,
		runtime.CapabilityServers{WatchSyncProvider: provider.NewServer(), MetadataProvider: ratings},
		runtime.WithWatchSyncDeviceAuthorization(login),
		runtime.WithConfigure(ratings.Configure),
		runtime.WithConfigurationChecks(login.ConfigurationCheck()))
}
