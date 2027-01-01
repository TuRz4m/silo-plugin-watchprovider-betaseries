package relay

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSecret = "fake-secret-for-tests"

func validEnv() map[string]string {
	return map[string]string{
		"BETASERIES_CLIENT_ID":     "fakekey",
		"BETASERIES_CLIENT_SECRET": testSecret,
		"RELAY_ALLOWED_IPS":        "203.0.113.7, 10.0.0.0/8",
		"RELAY_TRUSTED_PROXIES":    "172.18.0.1",
	}
}

func load(env map[string]string) (Config, error) {
	return LoadConfig(func(name string) string { return env[name] })
}

func TestLoadConfig(t *testing.T) {
	config, err := load(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	if config.ClientID != "fakekey" || config.ClientSecret != testSecret || config.Addr != ":8020" {
		t.Fatalf("unexpected config for %q on %q", config.ClientID, config.Addr)
	}
	if !config.Access.Allows(netip.MustParseAddr("10.1.2.3")) || config.Access.Allows(netip.MustParseAddr("203.0.113.8")) {
		t.Fatal("the access list does not match RELAY_ALLOWED_IPS")
	}
	if len(config.TrustedProxies) != 1 {
		t.Fatalf("trusted proxies = %v", config.TrustedProxies)
	}
}

func TestLoadConfigRefusesIncompleteSettings(t *testing.T) {
	for name, change := range map[string][2]string{
		"no key":           {"BETASERIES_CLIENT_ID", " "},
		"no secret":        {"BETASERIES_CLIENT_SECRET", ""},
		"no access list":   {"RELAY_ALLOWED_IPS", ""},
		"only commas":      {"RELAY_ALLOWED_IPS", " , "},
		"bad address":      {"RELAY_ALLOWED_IPS", "silo.local"},
		"star and address": {"RELAY_ALLOWED_IPS", "*,10.0.0.1"},
		"trust everyone":   {"RELAY_TRUSTED_PROXIES", "*"},
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env[change[0]] = change[1]
			_, err := load(env)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), change[0]) || strings.Contains(err.Error(), testSecret) {
				t.Fatalf("the error must name the setting and hide the secret: %v", err)
			}
		})
	}
}

func TestLoadConfigReadsTheSecretFromAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(testSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := validEnv()
	env["BETASERIES_CLIENT_SECRET"] = ""
	env["BETASERIES_CLIENT_SECRET_FILE"] = path
	config, err := load(env)
	if err != nil || config.ClientSecret != testSecret {
		t.Fatalf("secret not read from the file: %v", err)
	}
	env["BETASERIES_CLIENT_SECRET_FILE"] = path + ".missing"
	if _, err := load(env); err == nil {
		t.Fatal("a missing secret file must be an error")
	}
}

func TestMissingSecretFileIsNotRepeated(t *testing.T) {
	_, err := LoadConfig(func(name string) string {
		return map[string]string{"BETASERIES_CLIENT_ID": "k", "BETASERIES_CLIENT_SECRET_FILE": testSecret, "RELAY_ALLOWED_IPS": "*"}[name]
	})
	if err == nil || strings.Contains(err.Error(), testSecret) {
		t.Fatalf("got %v; the setting may hold the secret by mistake", err)
	}
}
