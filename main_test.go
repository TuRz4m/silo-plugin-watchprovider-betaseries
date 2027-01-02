package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/config"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

// loadCapability returns the capability that syncs profiles.
func loadCapability(t *testing.T) *pluginv1.CapabilityDescriptor {
	t.Helper()
	return loadCapabilities(t)[0]
}

func loadCapabilities(t *testing.T) []*pluginv1.CapabilityDescriptor {
	t.Helper()
	m, err := manifest.Load(manifestJSON)
	if err != nil {
		t.Fatalf("manifest.json is invalid: %v", err)
	}
	if len(m.GetCapabilities()) != 2 {
		t.Fatalf("got %d capabilities, want 2", len(m.GetCapabilities()))
	}
	return m.GetCapabilities()
}

// Silo drops what it does not understand here without a word.
func TestPublicRatingsAreDeclared(t *testing.T) {
	c := loadCapabilities(t)[1]
	if c.GetType() != capability.MetadataProvider || c.GetId() != "betaseries" {
		t.Fatalf("got %s %s", c.GetType(), c.GetId())
	}
	want := map[string]any{
		"lookup_provider_ids": []any{"tmdb", "imdb", "tvdb"},
		// Nothing is looked up, nor sent, until an administrator asks for it.
		"default_enabled":   false,
		"bulk_lookup_limit": 2.0,
		"default_priority":  map[string]any{"movie": 9.0, "series": 9.0},
		"rating_sources":    []any{map[string]any{"id": "betaseries", "name": "BetaSeries", "label": "BetaSeries", "scale": 5.0}},
	}
	if got := c.GetMetadata().AsMap(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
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
	if !d.GetSyncDropped() {
		t.Fatal("abandoned shows must be on")
	}
	if d.GetExportUnwatched() || d.GetImportProgress() || d.GetProvidesWatchlistOrder() {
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
	want := map[string]bool{"send_old_history": false, "send_rewatches": false, "request_missing_movies": true, "request_missing_shows": true, "skip_my_platforms": false, "skip_specials": false, "round_ratings_down": false, "follow_archives": false, "archive_finished_shows": false}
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

func TestExtensionSettings(t *testing.T) {
	m, err := manifest.Load(manifestJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !manifest.SupportsConfigurationCheck(m) {
		t.Error("the settings cannot be checked")
	}
	if len(m.GetGlobalConfigSchema()) != 1 || m.GetGlobalConfigSchema()[0].GetRequired() {
		t.Fatal("there must be one form, and profiles must be able to connect without it")
	}
	shownFor := map[string]string{"method": "", "service_url": "service", "api_key": "own_key", "api_secret": "own_key"}
	fields := m.GetGlobalConfigSchema()[0].GetAdminForm().GetFields()
	if len(fields) != len(shownFor) {
		t.Fatalf("%d fields, want %d", len(fields), len(shownFor))
	}
	for _, field := range fields {
		shown := ""
		if when := field.GetShowWhen(); len(when) == 1 && when[0].GetField() == "method" {
			shown = strings.Join(when[0].GetEquals(), ",")
		}
		if want, known := shownFor[field.GetKey()]; !known || shown != want || field.GetRequired() {
			t.Errorf("%s is declared as %v", field.GetKey(), field)
		}
		// Silo encrypts and never shows again only what is declared secret.
		if field.GetSecret() != (field.GetKey() == "api_secret") {
			t.Errorf("%s: secret = %v", field.GetKey(), field.GetSecret())
		}
	}
	for name, c := range map[string]struct {
		value map[string]any
		valid bool
	}{
		"untouched": {map[string]any{"method": "service"}, true},
		"cleared":   {map[string]any{"method": "service", "service_url": ""}, true},
		"own key":   {map[string]any{"method": "own_key", "api_key": "k", "api_secret": "s", "service_url": "https://a.example"}, true},
		"unknown":   {map[string]any{"token": "x"}, false},
	} {
		if err := config.ValidateManifestGlobalValue(m, "login", c.value); (err == nil) != c.valid {
			t.Errorf("%s: %v", name, err)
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
		"capability": c.GetDescription(), "ratings": m.GetCapabilities()[1].GetDescription(), "summary": p.GetSummary(),
		"description": p.GetDescriptionMarkdown(), "setup": p.GetSetupMarkdown(),
	}
	for _, setting := range c.GetWatchSyncProvider().GetConnectionSettings() {
		texts[setting.GetKey()] = setting.GetDescription()
	}
	for _, field := range m.GetGlobalConfigSchema()[0].GetAdminForm().GetFields() {
		texts[field.GetKey()] = field.GetDescription()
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
