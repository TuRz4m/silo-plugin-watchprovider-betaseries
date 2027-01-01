package provider

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	webhookPath      = "/plex/webhook"
	maxUsernameRunes = 100
)

var (
	tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

	// Neither message may repeat the input: it can hold the token.
	errInvalidWebhookURL = errors.New("Paste the full webhook URL shown in the Plex section of your BetaSeries preferences. It starts with https://www.betaseries.com/plex/webhook?token=")
	errInvalidUsername   = errors.New("Enter the Plex username selected in your BetaSeries preferences, up to 100 characters")
)

// parseToken reads the BetaSeries token from a pasted webhook URL or from the
// token alone. Only the token is kept: requests always go to the fixed
// BetaSeries address, whatever was pasted.
func parseToken(input string) (string, error) {
	input = strings.TrimSpace(input)
	if tokenPattern.MatchString(input) {
		return input, nil
	}
	parsed, err := url.Parse(input)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || !isBetaSeriesHost(parsed.Host) {
		return "", errInvalidWebhookURL
	}
	if strings.TrimSuffix(parsed.Path, "/") != webhookPath {
		return "", errInvalidWebhookURL
	}
	tokens := parsed.Query()["token"]
	if len(tokens) != 1 || !tokenPattern.MatchString(tokens[0]) {
		return "", errInvalidWebhookURL
	}
	return tokens[0], nil
}

func isBetaSeriesHost(host string) bool {
	host = strings.ToLower(host)
	return host == "www.betaseries.com" || host == "betaseries.com"
}

// parseUsername checks the Plex username BetaSeries compares with the one in
// each webhook. A pasted URL is refused, because Silo shows the username and
// the URL contains the token.
func parseUsername(input string) (string, error) {
	username := strings.TrimSpace(input)
	if username == "" || utf8.RuneCountInString(username) > maxUsernameRunes ||
		strings.ContainsFunc(username, unicode.IsControl) ||
		strings.Contains(username, "://") || strings.Contains(username, "token=") {
		return "", errInvalidUsername
	}
	return username, nil
}
