package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	betaSeriesURL    = "https://api.betaseries.com"
	apiVersion       = "3.0"
	userAgent        = "silo-betaseries-relay"
	upstreamTimeout  = 15 * time.Second
	maxUpstreamBytes = 64 << 10

	// BetaSeries uses this code for a bad token everywhere else. During a login
	// it means that the member has not approved the code yet.
	codePending = 2001
	codeExpired = 4003
	codeDenied  = 4004
)

// Login statuses, as the plugin receives them.
const (
	statusPending    = "pending"
	statusExpired    = "expired"
	statusDenied     = "denied"
	statusAuthorized = "authorized"
)

var tokenPattern = regexp.MustCompile(`^[!-~]{1,1000}$`)

// deviceLogin is a started login: the member types UserCode at
// VerificationURL, and DeviceCode is then exchanged for a token.
type deviceLogin struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// loginClient makes the two BetaSeries calls that log a member in. Its errors
// are safe to log: they never include text from BetaSeries, which could repeat
// the secret, a code or a token.
type loginClient struct {
	http         *http.Client
	baseURL      string
	clientID     string
	clientSecret string
}

func newLoginClient(config Config, baseURL string) *loginClient {
	return &loginClient{
		baseURL:      baseURL,
		clientID:     config.ClientID,
		clientSecret: config.ClientSecret,
		http: &http.Client{
			Timeout: upstreamTimeout,
			// Following a redirect could hand the secret to another site.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *loginClient) startDevice(ctx context.Context) (deviceLogin, error) {
	answer, err := c.post(ctx, "/oauth/device", url.Values{"client_id": {c.clientID}})
	if err != nil {
		return deviceLogin{}, err
	}
	var login deviceLogin
	if answer.failed() || json.Unmarshal(answer.body, &login) != nil ||
		login.DeviceCode == "" || login.UserCode == "" || login.VerificationURL == "" {
		return deviceLogin{}, answer.unexpected()
	}
	return login, nil
}

// exchange asks whether the member has approved the login. The token is set
// only with statusAuthorized.
func (c *loginClient) exchange(ctx context.Context, deviceCode string) (status, token string, err error) {
	answer, err := c.post(ctx, "/oauth/access_token", url.Values{
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret},
		"code":          {deviceCode},
	})
	if err != nil {
		return "", "", err
	}
	if answer.failed() {
		status, known := map[int]string{
			codePending: statusPending, codeExpired: statusExpired, codeDenied: statusDenied,
		}[answer.code]
		if !known || answer.status >= http.StatusInternalServerError {
			return "", "", answer.unexpected()
		}
		return status, "", nil
	}
	if token = parseToken(answer.body); token == "" {
		return "", "", answer.unexpected()
	}
	return statusAuthorized, token, nil
}

// parseToken accepts both forms the BetaSeries documentation shows: JSON and
// access_token=...&token_type=bearer.
func parseToken(body []byte) string {
	var answer struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(body, &answer) != nil {
		if form, err := url.ParseQuery(strings.TrimSpace(string(body))); err == nil {
			answer.AccessToken = form.Get("access_token")
		}
	}
	if !tokenPattern.MatchString(answer.AccessToken) {
		return ""
	}
	return answer.AccessToken
}

type upstreamAnswer struct {
	status int
	code   int // first BetaSeries error code, 0 if none
	body   []byte
}

func (a upstreamAnswer) failed() bool { return a.status != http.StatusOK || a.code != 0 }

func (a upstreamAnswer) unexpected() error {
	return fmt.Errorf("unexpected answer from BetaSeries (HTTP %d, code %d)", a.status, a.code)
}

func (c *loginClient) post(ctx context.Context, path string, form url.Values) (upstreamAnswer, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return upstreamAnswer{}, errors.New("could not build the BetaSeries request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("X-BetaSeries-Version", apiVersion)
	request.Header.Set("X-BetaSeries-Key", c.clientID)
	response, err := c.http.Do(request)
	if err != nil {
		return upstreamAnswer{}, unreachable(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxUpstreamBytes))
	if err != nil {
		return upstreamAnswer{}, unreachable(err)
	}
	return upstreamAnswer{status: response.StatusCode, code: errorCode(body), body: body}, nil
}

func errorCode(body []byte) int {
	var answer struct {
		Errors []struct {
			Code int `json:"code"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &answer) != nil || len(answer.Errors) == 0 {
		return 0
	}
	return answer.Errors[0].Code
}

// unreachable keeps the cause only for connection errors. Others can quote what
// the server sent.
func unreachable(err error) error {
	var connection *net.OpError
	if errors.As(err, &connection) {
		return fmt.Errorf("could not reach BetaSeries: %w", connection)
	}
	return errors.New("could not reach BetaSeries")
}
