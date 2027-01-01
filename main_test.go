package main

import (
	"context"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/provider"
)

func loadCapability(t *testing.T) *pluginv1.CapabilityDescriptor {
	t.Helper()
	m, err := manifest.Load(manifestJSON)
	if err != nil {
		t.Fatalf("manifest.json is invalid: %v", err)
	}
	if len(m.GetCapabilities()) != 1 {
		t.Fatalf("got %d capabilities, want 1", len(m.GetCapabilities()))
	}
	return m.GetCapabilities()[0]
}

func TestManifestDeclaresOnlyWhatTheWebhookCanDo(t *testing.T) {
	d := loadCapability(t).GetWatchSyncProvider()
	if !d.GetExportWatched() || !d.GetScrobblePlayback() {
		t.Fatal("watched export and playback scrobbling must be on")
	}
	if d.GetExportUnwatched() || d.GetImportWatched() || d.GetImportProgress() || d.GetImportRatings() ||
		d.GetExportRatings() || d.GetImportFavorites() || d.GetImportWatchlist() {
		t.Fatal("the webhook can only mark items as watched")
	}
	if len(d.GetAuthMethods()) != 1 || d.GetAuthMethods()[0] != pluginv1.WatchSyncAuthMethod_WATCH_SYNC_AUTH_METHOD_API_KEY {
		t.Fatalf("auth methods = %v, want API key only", d.GetAuthMethods())
	}
}

// Silo flattens form fields to "<schema key>.<field key>". This connects the
// way Silo does, so a renamed field in manifest.json fails here.
func TestConnectionFormMatchesTheProvider(t *testing.T) {
	c := loadCapability(t)
	values := map[string]string{}
	for _, schema := range c.GetConfigSchema() {
		for _, field := range schema.GetAdminForm().GetFields() {
			values[schema.GetKey()+"."+field.GetKey()] = "PlexUser"
		}
	}
	response, err := provider.NewServer().ExchangeAPIKey(context.Background(), &pluginv1.WatchSyncExchangeAPIKeyRequest{
		CapabilityId:   c.GetId(),
		ApiKey:         "https://www.betaseries.com/plex/webhook?token=0123456789abcdef0123456789abcdef",
		ProviderConfig: &pluginv1.WatchSyncProviderConfig{Values: values},
	})
	if err != nil || response.GetFault() != nil {
		t.Fatalf("connect failed: %v %v", err, response.GetFault())
	}
}
