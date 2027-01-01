package provider

import (
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef"

func TestParseTokenAcceptsWebhookURLsAndBareTokens(t *testing.T) {
	cases := map[string]string{
		"webhook URL":        "https://www.betaseries.com/plex/webhook?token=" + testToken,
		"without www":        "https://betaseries.com/plex/webhook?token=" + testToken,
		"upper-case host":    "https://WWW.BetaSeries.com/plex/webhook?token=" + testToken,
		"trailing slash":     "https://www.betaseries.com/plex/webhook/?token=" + testToken,
		"surrounding spaces": "  https://www.betaseries.com/plex/webhook?token=" + testToken + "\n",
		"bare token":         testToken,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			token, err := parseToken(input)
			if err != nil {
				t.Fatalf("parseToken returned error: %v", err)
			}
			if token != testToken {
				t.Fatalf("token = %q, want %q", token, testToken)
			}
		})
	}
}

func TestParseTokenRejectsAnythingElse(t *testing.T) {
	cases := map[string]string{
		"empty":            "   ",
		"plain http":       "http://www.betaseries.com/plex/webhook?token=" + testToken,
		"other host":       "https://example.com/plex/webhook?token=" + testToken,
		"lookalike host":   "https://www.betaseries.com.example.com/plex/webhook?token=" + testToken,
		"user info":        "https://www.betaseries.com@example.com/plex/webhook?token=" + testToken,
		"explicit port":    "https://www.betaseries.com:8443/plex/webhook?token=" + testToken,
		"other path":       "https://www.betaseries.com/membre/moi/prefs?token=" + testToken,
		"missing token":    "https://www.betaseries.com/plex/webhook",
		"empty token":      "https://www.betaseries.com/plex/webhook?token=",
		"two tokens":       "https://www.betaseries.com/plex/webhook?token=" + testToken + "&token=" + testToken,
		"short token":      "abc",
		"token with slash": testToken + "/x",
		"unparsable":       "https://www.betaseries.com/%zz?token=" + testToken,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			token, err := parseToken(input)
			if err == nil {
				t.Fatalf("parseToken accepted the value and returned %q", token)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatalf("error reveals the token: %v", err)
			}
		})
	}
}

func TestParseUsername(t *testing.T) {
	if got, err := parseUsername("  Zoé 42 "); err != nil || got != "Zoé 42" {
		t.Fatalf("parseUsername = %q, %v; want the trimmed name", got, err)
	}
	if got, err := parseUsername("  "); err != nil || got != "" {
		t.Fatalf("parseUsername = %q, %v; want an empty name to be allowed", got, err)
	}
	for name, input := range map[string]string{
		"control character":  "a\nb",
		"webhook URL":        "https://www.betaseries.com/plex/webhook?token=" + testToken,
		"URL without scheme": "www.betaseries.com/plex/webhook?token=" + testToken,
		"too long":           strings.Repeat("é", maxUsernameRunes+1),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := parseUsername(input); err == nil {
				t.Fatalf("parseUsername accepted %q", got)
			}
		})
	}
}
