// Package betalogin logs a member in to BetaSeries with a code. It needs the
// app's secret, so it runs in the relay, or in the plugin when an administrator
// gives their own key.
package betalogin

import (
	"cmp"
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
	defaultBaseURL = "https://api.betaseries.com"
	apiVersion     = "3.0"
	timeout        = 15 * time.Second
	maxAnswerBytes = 64 << 10

	// BetaSeries uses this code for a bad token everywhere else. During a login
	// it means that the member has not approved the code yet, or that the login
	// is refused: only the text tells them apart.
	codePending = 2001
	codeExpired = 4003
	codeDenied  = 4004

	// CodeBadKey is the code of an Error when BetaSeries does not know the key.
	CodeBadKey = 1001

	// refusedText is part of "Données d'identification incorrectes."
	refusedText = "identification incorrectes"
)

// Login statuses.
const (
	StatusPending    = "pending"
	StatusExpired    = "expired"
	StatusDenied     = "denied"
	StatusAuthorized = "authorized"
	// StatusRefused means that the secret or the device code is wrong.
	StatusRefused = "refused"
)

var tokenPattern = regexp.MustCompile(`^[!-~]{1,1000}$`)

// DeviceLogin is a started login: the member types UserCode at
// VerificationURL, and DeviceCode is then exchanged for a token.
type DeviceLogin struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// Options are the app's credentials and how to call BetaSeries.
type Options struct {
	ClientID     string
	ClientSecret string
	UserAgent    string
	BaseURL      string // empty for BetaSeries, set by tests
}

// Client makes the two BetaSeries calls that log a member in. Its errors are
// safe to log: they never include text from BetaSeries, which could repeat the
// secret, a code or a token.
type Client struct {
	options Options
	http    *http.Client
}

// New returns a client for one app.
func New(options Options) *Client {
	options.BaseURL = cmp.Or(options.BaseURL, defaultBaseURL)
	return &Client{
		options: options,
		http: &http.Client{
			Timeout: timeout,
			// Following a redirect could hand the secret to another site.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Error is an answer that does not fit the login.
type Error struct {
	HTTPStatus int
	Code       int    // first BetaSeries error code, 0 if none
	RetryAfter string // the header, if any
}

func (e *Error) Error() string {
	return fmt.Sprintf("unexpected answer from BetaSeries (HTTP %d, code %d)", e.HTTPStatus, e.Code)
}

// Start asks for a code to show to the member.
func (c *Client) Start(ctx context.Context) (DeviceLogin, error) {
	answer, err := c.post(ctx, "/oauth/device", url.Values{"client_id": {c.options.ClientID}})
	if err != nil {
		return DeviceLogin{}, err
	}
	var login DeviceLogin
	if answer.failed() || json.Unmarshal(answer.body, &login) != nil ||
		login.DeviceCode == "" || login.UserCode == "" || login.VerificationURL == "" {
		return DeviceLogin{}, answer.unexpected()
	}
	return login, nil
}

// Exchange asks whether the member has approved the login. The token is set
// only with StatusAuthorized.
func (c *Client) Exchange(ctx context.Context, deviceCode string) (status, token string, err error) {
	answer, err := c.post(ctx, "/oauth/access_token", url.Values{
		"client_id":     {c.options.ClientID},
		"client_secret": {c.options.ClientSecret},
		"code":          {deviceCode},
	})
	if err != nil {
		return "", "", err
	}
	if answer.failed() {
		status := answer.loginStatus()
		if status == "" {
			return "", "", answer.unexpected()
		}
		return status, "", nil
	}
	if token = parseToken(answer.body); token == "" {
		return "", "", answer.unexpected()
	}
	return StatusAuthorized, token, nil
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

type answer struct {
	status     int
	code       int // first BetaSeries error code, 0 if none
	text       string
	retryAfter string
	body       []byte
}

func (a answer) failed() bool { return a.status != http.StatusOK || a.code != 0 }

// loginStatus returns "" if the answer says nothing about the login.
func (a answer) loginStatus() string {
	switch {
	case a.status >= http.StatusInternalServerError:
		return ""
	case a.code == codePending && strings.Contains(a.text, refusedText):
		return StatusRefused
	case a.code == codePending:
		return StatusPending
	case a.code == codeExpired:
		return StatusExpired
	case a.code == codeDenied:
		return StatusDenied
	}
	return ""
}

func (a answer) unexpected() error {
	return &Error{HTTPStatus: a.status, Code: a.code, RetryAfter: a.retryAfter}
}

func (c *Client) post(ctx context.Context, path string, form url.Values) (answer, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.options.BaseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return answer{}, errors.New("could not build the BetaSeries request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.options.UserAgent)
	request.Header.Set("X-BetaSeries-Version", apiVersion)
	request.Header.Set("X-BetaSeries-Key", c.options.ClientID)
	response, err := c.http.Do(request)
	if err != nil {
		return answer{}, unreachable(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes))
	if err != nil {
		return answer{}, unreachable(err)
	}
	code, text := firstError(body)
	return answer{
		status: response.StatusCode, code: code, text: text,
		retryAfter: response.Header.Get("Retry-After"), body: body,
	}, nil
}

func firstError(body []byte) (code int, text string) {
	var answer struct {
		Errors []struct {
			Code int    `json:"code"`
			Text string `json:"text"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &answer) != nil || len(answer.Errors) == 0 {
		return 0, ""
	}
	return answer.Errors[0].Code, answer.Errors[0].Text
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
