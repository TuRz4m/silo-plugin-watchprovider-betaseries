package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// relayURL is the login relay, which holds the app's secret. Its code is in the
// relay folder of this repository.
const (
	relayURL            = "https://silo-sync.zzcraft.net"
	maxRelayAnswerBytes = 16 << 10
)

// deviceLogin is a started login, as the relay returns it.
type deviceLogin struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

func (l deviceLogin) complete() bool {
	return l.DeviceCode != "" && l.UserCode != "" && isBetaSeriesPage(l.VerificationURL)
}

// loginStatus is the progress of a login. The token and the app's public key
// come only with "authorized".
type loginStatus struct {
	Status      string `json:"status"`
	AccessToken string `json:"access_token"`
	ClientID    string `json:"client_id"`
}

type relayClient struct {
	http    *http.Client
	baseURL string
}

func newRelayClient() *relayClient {
	return &relayClient{http: newHTTPClient(), baseURL: relayURL}
}

func (c *relayClient) startLogin(ctx context.Context) (deviceLogin, *pluginv1.WatchSyncFault) {
	var login deviceLogin
	if fault := c.post(ctx, "/v1/device", struct{}{}, &login); fault != nil {
		return deviceLogin{}, fault
	}
	if !login.complete() {
		return deviceLogin{}, relayUnavailable()
	}
	return login, nil
}

func (c *relayClient) checkLogin(ctx context.Context, deviceCode string) (loginStatus, *pluginv1.WatchSyncFault) {
	var status loginStatus
	fault := c.post(ctx, "/v1/token", map[string]string{"device_code": deviceCode}, &status)
	if fault != nil {
		return loginStatus{}, fault
	}
	return status, nil
}

func (c *relayClient) post(ctx context.Context, path string, in, out any) *pluginv1.WatchSyncFault {
	body, err := json.Marshal(in)
	if err != nil {
		return invalidRequest(errors.New("Connexion invalide / Invalid login"))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return relayUnavailable()
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", userAgent)
	response, err := c.http.Do(request)
	if err != nil {
		return relayUnavailable()
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxRelayAnswerBytes))
	if err != nil {
		return relayUnavailable()
	}
	if response.StatusCode != http.StatusOK {
		return relayFault(response, data)
	}
	if json.Unmarshal(data, out) != nil {
		return relayUnavailable()
	}
	return nil
}

func relayFault(response *http.Response, body []byte) *pluginv1.WatchSyncFault {
	var answer struct {
		Error string `json:"error"`
	}
	// An error page from a proxy is not JSON. It leaves the field empty.
	_ = json.Unmarshal(body, &answer)
	switch answer.Error {
	case "private":
		return newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_PERMISSION_DENIED,
			"Le service de connexion est privé et n'accepte pas ce serveur Silo / The login service is private and does not accept this Silo server")
	case "rate_limited":
		return rateLimitedFault(parseRetryAfter(response.Header.Get("Retry-After"), time.Now()))
	default:
		return relayUnavailable()
	}
}

func relayUnavailable() *pluginv1.WatchSyncFault {
	return temporaryFault("Le service de connexion à BetaSeries ne répond pas, réessayez plus tard / The BetaSeries login service is not responding, try again later")
}

// isBetaSeriesPage protects the member, who types a login code on this page.
func isBetaSeriesPage(page string) bool {
	parsed, err := url.Parse(page)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return false
	}
	return parsed.Host == "betaseries.com" || strings.HasSuffix(parsed.Host, ".betaseries.com")
}
