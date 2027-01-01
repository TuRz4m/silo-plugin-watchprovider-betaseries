package main

import (
	"context"
	"slices"
	"strings"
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

const plexPage = "https://www.betaseries.com/compte/plex"

// Silo always shows its own "API key" box below the plugin's form blocks, and
// its label cannot be changed. The last block must therefore introduce it.
func TestFormLeadsToTheWebhookURLBox(t *testing.T) {
	schemas := loadCapability(t).GetConfigSchema()
	if len(schemas) != 2 {
		t.Fatalf("got %d form blocks, want 2", len(schemas))
	}
	first, last := schemas[0], schemas[1]
	if !strings.Contains(first.GetDescription(), plexPage) {
		t.Fatalf("the first block does not link to %s", plexPage)
	}
	if !strings.Contains(last.GetTitle(), "URL") || !strings.Contains(last.GetDescription(), "API key") {
		t.Fatalf("the last block does not introduce the API key box: %q %q", last.GetTitle(), last.GetDescription())
	}
	// An optional block without fields is shown but never sent to the plugin.
	if last.GetRequired() || len(last.GetAdminForm().GetFields()) != 0 || last.GetJsonSchema() != `{"type":"object","properties":{}}` {
		t.Fatal("the last block must only hold text")
	}
}

func TestUsernameIsOptional(t *testing.T) {
	schema := loadCapability(t).GetConfigSchema()[0]
	if schema.GetRequired() || schema.GetAdminForm().GetFields()[0].GetRequired() || strings.Contains(schema.GetJsonSchema(), "required") {
		t.Fatal("the Plex username must be optional")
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
	for _, schema := range c.GetConfigSchema() {
		texts[schema.GetKey()] = schema.GetDescription()
		for _, field := range schema.GetAdminForm().GetFields() {
			texts[field.GetKey()] = field.GetDescription()
		}
	}
	for name, text := range texts {
		if !containsWord(text, "vous", "votre", "ouvrez", "collez", "laissez") {
			t.Errorf("%s has no French text: %q", name, text)
		}
		if !containsWord(text, "the", "you", "your") {
			t.Errorf("%s has no English text: %q", name, text)
		}
	}
	if !strings.Contains(p.GetSetupMarkdown(), plexPage) {
		t.Errorf("the setup guide does not link to %s", plexPage)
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
