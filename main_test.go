package main

import (
	"slices"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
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

func TestManifestDeclaresOnlyWhatWorks(t *testing.T) {
	d := loadCapability(t).GetWatchSyncProvider()
	if !d.GetExportWatched() || !d.GetImportWatched() || !d.GetScrobblePlayback() {
		t.Fatal("watched export and import and playback scrobbling must be on")
	}
	if !d.GetImportFavorites() || !d.GetExportFavorites() || !d.GetRemoveFavorites() ||
		!d.GetImportWatchlist() || !d.GetExportWatchlist() || !d.GetRemoveWatchlist() {
		t.Fatal("favorites and the watchlist must be on, removals included")
	}
	if !d.GetImportRatings() || !d.GetExportRatings() {
		t.Fatal("ratings must be on")
	}
	if d.GetExportUnwatched() || d.GetImportProgress() || d.GetProvidesWatchlistOrder() || d.GetSyncDropped() {
		t.Fatal("the manifest promises something the provider does not do")
	}
}

// Silo accepts one way to log in, and a form only with an API key.
func TestLoginIsByDeviceCode(t *testing.T) {
	c := loadCapability(t)
	methods := c.GetWatchSyncProvider().GetAuthMethods()
	if len(methods) != 1 || methods[0] != pluginv1.WatchSyncAuthMethod_WATCH_SYNC_AUTH_METHOD_DEVICE_CODE {
		t.Fatalf("auth methods = %v, want device code only", methods)
	}
	if len(c.GetConfigSchema()) != 0 {
		t.Fatal("a device login has no form")
	}
}

func containsWord(text string, words ...string) bool {
	for _, word := range strings.Fields(strings.ToLower(text)) {
		if slices.Contains(words, strings.Trim(word, ".,:;*()")) {
			return true
		}
	}
	return false
}

func TestSettingsAndTheirDefaults(t *testing.T) {
	want := map[string]bool{"send_old_history": false, "request_missing_movies": true, "request_missing_shows": true, "skip_my_platforms": false}
	settings := loadCapability(t).GetWatchSyncProvider().GetConnectionSettings()
	if len(settings) != len(want) {
		t.Fatalf("%d settings, want %d", len(settings), len(want))
	}
	for _, setting := range settings {
		if value, known := want[setting.GetKey()]; !known || setting.GetDefaultValue().GetBoolValue() != value ||
			setting.GetType() != pluginv1.WatchSyncConnectionSettingType_WATCH_SYNC_CONNECTION_SETTING_TYPE_BOOLEAN {
			t.Errorf("%s is declared as %v", setting.GetKey(), setting)
		}
	}
}

// The plugin is in French only, like the site it is for.
func TestTextsAreInFrench(t *testing.T) {
	m, err := manifest.Load(manifestJSON)
	if err != nil {
		t.Fatal(err)
	}
	c, p := m.GetCapabilities()[0], m.GetPresentation()
	texts := map[string]string{
		"capability": c.GetDescription(), "summary": p.GetSummary(),
		"description": p.GetDescriptionMarkdown(), "setup": p.GetSetupMarkdown(),
	}
	for _, setting := range c.GetWatchSyncProvider().GetConnectionSettings() {
		texts[setting.GetKey()] = setting.GetDescription()
	}
	for name, text := range texts {
		if !containsWord(text, "vous", "votre") || containsWord(text, "the", "you", "your") {
			t.Errorf("%s is not in French: %q", name, text)
		}
	}
	// BetaSeries asks apps that use its API to credit it with a link.
	if !strings.Contains(p.GetDescriptionMarkdown(), "https://www.betaseries.com") {
		t.Error("the description does not link to BetaSeries")
	}
}
