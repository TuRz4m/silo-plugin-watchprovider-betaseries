package provider

import (
	"cmp"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// Keys of the extension's settings, declared in manifest.json. Silo calls them
// "<form>.<field>".
const (
	loginForm          = "login"
	settingLoginMethod = loginForm + ".method"
	settingServiceURL  = loginForm + ".service_url"
	settingAPIKey      = loginForm + ".api_key"
	settingAPISecret   = loginForm + ".api_secret"

	// methodOwnKey is the login method that uses the administrator's own key.
	// Any other value is the relay.
	methodOwnKey = "own_key"
)

var (
	errServiceURL    = errors.New("L'adresse du service de connexion doit ressembler à https://service.example, sans identifiants, « ? » ni « # ». Seuls une adresse IP locale, comme 192.168.1.20, ou un nom sans point peuvent commencer par http://")
	errMissingKey    = errors.New("La clé API BetaSeries est absente ou mal copiée dans les paramètres de l'extension")
	errMissingSecret = errors.New("La clé secrète BetaSeries est absente ou mal copiée dans les paramètres de l'extension : elle est nécessaire en plus de la clé API")

	// localNamePattern accepts a name of the local network. It starts with a
	// letter because some systems read "2130706433" as an IP address.
	localNamePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)
)

// loginSettings say how profiles log in: through the relay at serviceURL, or
// with the administrator's own key if serviceURL is empty. They matter only
// during a login, as each profile keeps the key it logged in with.
type loginSettings struct {
	serviceURL string
	apiKey     string
	apiSecret  string
}

// id names the way to log in, without the secret.
func (s loginSettings) id() string {
	if s.serviceURL != "" {
		return "service " + s.serviceURL
	}
	return "key " + s.apiKey
}

// configValues reads the settings as Silo gives them during a login.
func configValues(config *pluginv1.WatchSyncProviderConfig) func(key string) string {
	return func(key string) string {
		return cmp.Or(config.GetValues()[key], config.GetSecretValues()[key])
	}
}

// entryValues reads the settings as Silo gives them to check them.
func entryValues(entries []*pluginv1.ConfigEntry) func(key string) string {
	return func(key string) string {
		for _, entry := range entries {
			if field, ok := strings.CutPrefix(key, entry.GetKey()+"."); ok {
				return entry.GetValue().GetFields()[field].GetStringValue()
			}
		}
		return ""
	}
}

// readLoginSettings checks the settings. Its errors are shown to the user.
func readLoginSettings(value func(key string) string) (loginSettings, error) {
	get := func(key string) string { return strings.TrimSpace(value(key)) }
	if get(settingLoginMethod) != methodOwnKey {
		address, err := parseServiceURL(cmp.Or(get(settingServiceURL), relayURL))
		return loginSettings{serviceURL: address}, err
	}
	settings := loginSettings{apiKey: get(settingAPIKey), apiSecret: get(settingAPISecret)}
	if !headerValuePattern.MatchString(settings.apiKey) {
		return loginSettings{}, errMissingKey
	}
	if !headerValuePattern.MatchString(settings.apiSecret) {
		return loginSettings{}, errMissingSecret
	}
	return settings, nil
}

// parseServiceURL refuses an address that would send the members' tokens over
// the internet without encryption.
func parseServiceURL(address string) (string, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || strings.ContainsAny(address, "?#") {
		return "", errServiceURL
	}
	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !isLocalHost(parsed.Hostname())) {
		return "", errServiceURL
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func isLocalHost(host string) bool {
	if address, err := netip.ParseAddr(host); err == nil {
		return address.IsPrivate() || address.IsLoopback()
	}
	return localNamePattern.MatchString(host)
}
