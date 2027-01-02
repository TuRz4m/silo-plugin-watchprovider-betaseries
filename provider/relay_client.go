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

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betalogin"
)

// relayURL is the login relay used unless the extension's settings say
// otherwise. It holds the app's secret. Its code is in the relay folder of this
// repository.
const (
	relayURL            = "https://silo-sync.zzcraft.net"
	maxRelayAnswerBytes = 16 << 10
)

func isComplete(login betalogin.DeviceLogin) bool {
	return login.DeviceCode != "" && login.UserCode != "" && isBetaSeriesPage(login.VerificationURL)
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

func newRelayClient(baseURL string) *relayClient {
	return &relayClient{http: newHTTPClient(), baseURL: baseURL}
}

func (c *relayClient) startLogin(ctx context.Context) (betalogin.DeviceLogin, *pluginv1.WatchSyncFault) {
	var login betalogin.DeviceLogin
	if fault := c.post(ctx, "/v1/device", struct{}{}, &login); fault != nil {
		return betalogin.DeviceLogin{}, fault
	}
	if !isComplete(login) {
		return betalogin.DeviceLogin{}, relayUnavailable()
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
		return invalidRequest(errors.New("Connexion invalide"))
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
			"Le service de connexion est privé et n'accepte pas ce serveur Silo. Un administrateur peut saisir sa propre clé BetaSeries dans les paramètres de l'extension")
	case "rate_limited":
		return rateLimitedFault(parseRetryAfter(response.Header.Get("Retry-After"), time.Now()))
	default:
		return relayUnavailable()
	}
}

func relayUnavailable() *pluginv1.WatchSyncFault {
	return temporaryFault("Le service de connexion à BetaSeries ne répond pas, réessayez plus tard")
}

// isBetaSeriesPage protects the member, who types a login code on this page.
func isBetaSeriesPage(page string) bool {
	parsed, err := url.Parse(page)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return false
	}
	return parsed.Host == "betaseries.com" || strings.HasSuffix(parsed.Host, ".betaseries.com")
}
