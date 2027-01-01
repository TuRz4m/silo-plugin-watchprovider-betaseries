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
	if !d.GetImportWatchlist() {
		t.Fatal("watchlist import must be on")
	}
	if d.GetExportUnwatched() || d.GetImportProgress() || d.GetImportRatings() ||
		d.GetExportRatings() || d.GetImportFavorites() || d.GetExportWatchlist() || d.GetRemoveWatchlist() || d.GetProvidesWatchlistOrder() || d.GetSyncDropped() {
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

func TestOldHistorySwitchIsOnByDefault(t *testing.T) {
	settings := loadCapability(t).GetWatchSyncProvider().GetConnectionSettings()
	if len(settings) != 1 || settings[0].GetKey() != "send_old_history" || !settings[0].GetDefaultValue().GetBoolValue() ||
		settings[0].GetType() != pluginv1.WatchSyncConnectionSettingType_WATCH_SYNC_CONNECTION_SETTING_TYPE_BOOLEAN {
		t.Fatalf("settings = %v", settings)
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

// Silo has no translations for plugin texts, so each one holds both languages.
func TestTextsAreInFrenchAndEnglish(t *testing.T) {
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
		if !containsWord(text, "vous", "votre", "ouvrez", "collez", "laissez") {
			t.Errorf("%s has no French text: %q", name, text)
		}
		if !containsWord(text, "the", "you", "your") {
			t.Errorf("%s has no English text: %q", name, text)
		}
	}
	// BetaSeries asks apps that use its API to credit it with a link.
	if !strings.Contains(p.GetDescriptionMarkdown(), "https://www.betaseries.com") {
		t.Error("the description does not link to BetaSeries")
	}
}
