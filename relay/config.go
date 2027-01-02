// Package relay performs the BetaSeries calls that need the app's secret or its
// key without a member: logins, and the public ratings of titles. Both stay on
// one server instead of in every plugin.
package relay

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"strings"
)

const (
	envClientID         = "BETASERIES_CLIENT_ID"
	envClientSecret     = "BETASERIES_CLIENT_SECRET"
	envClientSecretFile = "BETASERIES_CLIENT_SECRET_FILE"
	envAllowedIPs       = "RELAY_ALLOWED_IPS"
	envTrustedProxies   = "RELAY_TRUSTED_PROXIES"
	envAddr             = "RELAY_ADDR"

	// DefaultAddr is where the relay listens unless RELAY_ADDR says otherwise.
	DefaultAddr = ":8020"
)

// Config holds the relay's settings.
type Config struct {
	ClientID       string
	ClientSecret   string
	Addr           string
	Access         AccessList
	TrustedProxies []netip.Prefix
}

// LoadConfig reads the settings and refuses incomplete ones. In particular the
// access list is required, so that the relay is never open by accident. Errors
// name the setting, never its value.
func LoadConfig(getenv func(string) string) (Config, error) {
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }

	clientID := get(envClientID)
	if clientID == "" {
		return Config{}, fmt.Errorf("%s is required", envClientID)
	}
	secret, err := loadSecret(get)
	if err != nil {
		return Config{}, err
	}
	access, err := parseAccessList(get(envAllowedIPs))
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", envAllowedIPs, err)
	}
	proxies, err := parsePrefixes(get(envTrustedProxies))
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", envTrustedProxies, err)
	}
	addr := get(envAddr)
	if addr == "" {
		addr = DefaultAddr
	}
	return Config{ClientID: clientID, ClientSecret: secret, Addr: addr, Access: access, TrustedProxies: proxies}, nil
}

func loadSecret(get func(string) string) (string, error) {
	if secret := get(envClientSecret); secret != "" {
		return secret, nil
	}
	path := get(envClientSecretFile)
	if path == "" {
		return "", fmt.Errorf("%s or %s is required", envClientSecret, envClientSecretFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		// Without the path: it may be the secret, pasted into the wrong setting.
		var cause *fs.PathError
		if errors.As(err, &cause) {
			err = cause.Err
		}
		return "", fmt.Errorf("%s: cannot read the file: %w", envClientSecretFile, err)
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		return "", fmt.Errorf("%s: the file is empty", envClientSecretFile)
	}
	return secret, nil
}

// parsePrefixes reads a comma-separated list of IP addresses and networks.
func parsePrefixes(value string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for field := range strings.SplitSeq(value, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		if addr, err := netip.ParseAddr(field); err == nil {
			addr = addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(field)
		if err != nil {
			return nil, errors.New("must list IP addresses or networks, such as 192.168.1.10 or 10.0.0.0/8")
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}
