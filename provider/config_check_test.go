package provider

import (
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

func check(t *testing.T, login loginUnderTest, settings map[string]any) *pluginv1.TestConfigurationResponse {
	t.Helper()
	value, err := structpb.NewStruct(settings)
	if err != nil {
		t.Fatal(err)
	}
	response, err := login.ConfigurationCheck().TestConfiguration(t.Context(), &pluginv1.TestConfigurationRequest{
		Config: []*pluginv1.ConfigEntry{{Key: "login", Value: value}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestConfigurationCheck(t *testing.T) {
	ownKeySettings := map[string]any{"method": "own_key", "api_key": ownKey, "api_secret": testSecret}
	badKey := `{"errors":[{"code":1001,"text":"` + testSecret + `"}]}`
	for name, c := range map[string]struct {
		status   int
		body     string
		own      bool
		settings map[string]any // nil for working ones
		message  string         // empty if the check succeeds
	}{
		"relay":         {status: 200, body: loginAnswer},
		"private relay": {status: 403, body: `{"error":"private"}`, message: "sa propre clé"},
		"not a relay":   {status: 200, body: `<html>`, message: "ne répond pas"},
		"bad address":   {settings: map[string]any{"service_url": "http://relay.example"}, message: "https://"},
		"own key":       {status: 200, body: loginAnswer, own: true},
		"wrong key":     {status: 400, body: badKey, own: true, message: "clé API"},
		"no secret":     {settings: map[string]any{"method": "own_key", "api_key": ownKey}, message: "clé secrète"},
	} {
		t.Run(name, func(t *testing.T) {
			var received []string
			login, settings := newLogin(t, c.status, c.body, &received), c.settings
			if c.own {
				login, settings = newOwnKeyLogin(t, c.status, c.body, &received), ownKeySettings
			} else if settings == nil {
				settings = map[string]any{"service_url": login.config.GetValues()[settingServiceURL]}
			}
			got := check(t, login, settings)
			if got.GetOk() != (c.message == "") || !strings.Contains(got.GetMessage(), c.message) || strings.Contains(got.GetMessage(), testSecret) {
				t.Fatalf("got %v", got)
			}
			if (len(received) == 0) != (c.settings != nil) {
				t.Errorf("sent %v", received)
			}
		})
	}
}
