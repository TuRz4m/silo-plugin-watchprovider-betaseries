package provider

import (
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

const testSecret = "fake-secret-for-tests"

func ownKeyConfig(key, secret string) *pluginv1.WatchSyncProviderConfig {
	return &pluginv1.WatchSyncProviderConfig{
		Values:       map[string]string{settingLoginMethod: methodOwnKey, settingAPIKey: key},
		SecretValues: map[string]string{settingAPISecret: secret},
	}
}

func TestWithoutSettingsThePublicRelayIsUsed(t *testing.T) {
	for name, config := range map[string]*pluginv1.WatchSyncProviderConfig{
		"no settings":      nil,
		"empty address":    serviceConfig("  "),
		"default method":   {Values: map[string]string{settingLoginMethod: "service"}},
		"key left unused":  {Values: map[string]string{settingAPIKey: "k"}, SecretValues: map[string]string{settingAPISecret: testSecret}},
		"default, written": serviceConfig(relayURL + "/"),
	} {
		settings, err := readLoginSettings(configValues(config))
		if err != nil || settings != (loginSettings{serviceURL: relayURL}) {
			t.Errorf("%s: got %v, %v", name, settings, err)
		}
	}
	if !strings.HasPrefix(relayURL, "https://") {
		t.Error("tokens travel through the relay, so it must use HTTPS")
	}
}

func TestServiceAddresses(t *testing.T) {
	for address, want := range map[string]string{
		"https://relay.example":            "https://relay.example",
		" https://relay.example:8443/bs/ ": "https://relay.example:8443/bs",
		"http://192.168.1.20:8020":         "http://192.168.1.20:8020",
		"http://127.0.0.1:8020":            "http://127.0.0.1:8020",
		"http://[fd00::1]:8020":            "http://[fd00::1]:8020",
		"http://localhost:8020":            "http://localhost:8020",
		"http://relay:8020":                "http://relay:8020",
		// A token must not cross the internet unencrypted.
		"http://relay.example":       "",
		"http://203.0.113.7:8020":    "",
		"http://[2001:db8::1]:8020":  "",
		"http://2130706433":          "", // an IP address as one number
		"http://0x8080808":           "",
		"http://169.254.169.254":     "",
		"ftp://relay.example":        "",
		"relay.example":              "",
		"https://":                   "",
		"https://:8020":              "",
		"https://u:p@relay.example":  "",
		"https://relay.example?a=b":  "",
		"https://relay.example?":     "",
		"https://relay.example/#top": "",
		"https://relay example":      "",
	} {
		settings, err := readLoginSettings(configValues(serviceConfig(address)))
		if (err != nil) != (want == "") || settings.serviceURL != want {
			t.Errorf("%q: got %q, %v", address, settings.serviceURL, err)
		}
	}
}

func TestOwnKeyNeedsBothParts(t *testing.T) {
	settings, err := readLoginSettings(configValues(ownKeyConfig(" my-key ", " "+testSecret+"\n")))
	if err != nil || settings != (loginSettings{apiKey: "my-key", apiSecret: testSecret}) {
		t.Fatalf("got %v, %v", settings, err)
	}
	for name, config := range map[string]*pluginv1.WatchSyncProviderConfig{
		"no key": ownKeyConfig("", testSecret), "no secret": ownKeyConfig("my-key", ""), "nothing": ownKeyConfig("", ""),
		"bad key": ownKeyConfig("a\nb", testSecret), "bad secret": ownKeyConfig("my-key", testSecret+"\n"+testSecret),
	} {
		_, err := readLoginSettings(configValues(config))
		if err == nil || strings.Contains(err.Error(), testSecret) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// Silo stores the name of a started login.
func TestTheNameOfALoginHidesTheSecret(t *testing.T) {
	settings := loginSettings{apiKey: "my-key", apiSecret: testSecret}
	if strings.Contains(settings.id(), testSecret) {
		t.Error("the name of the login contains the secret")
	}
}

func TestBothSourcesGiveTheSameSettings(t *testing.T) {
	value, err := structpb.NewStruct(map[string]any{"method": "own_key", "api_key": "my-key", "api_secret": testSecret, "service_url": nil})
	if err != nil {
		t.Fatal(err)
	}
	entries := []*pluginv1.ConfigEntry{{Key: "other", Value: value}, {Key: "login", Value: value}}
	got, err := readLoginSettings(entryValues(entries))
	if err != nil || got != (loginSettings{apiKey: "my-key", apiSecret: testSecret}) {
		t.Fatalf("got %v, %v", got, err)
	}
}
