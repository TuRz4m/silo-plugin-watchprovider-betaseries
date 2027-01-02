package betalogin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const (
	testKey    = "public-key"
	testSecret = "fake-secret-for-tests"
	testCode   = "device-code-0123456789"
)

// newClient returns a client whose BetaSeries always gives the same answer, and
// the last form and headers it received.
func newClient(t *testing.T, status int, body string) (*Client, *http.Request) {
	t.Helper()
	received := &http.Request{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		*received = *r
		w.Header().Set("Location", "/elsewhere")
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(api.Close)
	return New(Options{ClientID: testKey, ClientSecret: testSecret, UserAgent: "test-agent", BaseURL: api.URL}), received
}

func TestStartNeverSendsTheSecret(t *testing.T) {
	client, received := newClient(t, 200, `{"device_code":"d","user_code":"u","verification_url":"v","expires_in":1800,"interval":5}`)
	login, err := client.Start(t.Context())
	if err != nil || login != (DeviceLogin{DeviceCode: "d", UserCode: "u", VerificationURL: "v", ExpiresIn: 1800, Interval: 5}) {
		t.Fatalf("got %v, %v", login, err)
	}
	if received.URL.Path != "/oauth/device" || received.PostForm.Encode() != (url.Values{"client_id": {testKey}}).Encode() {
		t.Errorf("sent %s %v", received.URL, received.PostForm)
	}
	if received.Header.Get("X-BetaSeries-Key") != testKey || received.Header.Get("User-Agent") != "test-agent" {
		t.Errorf("headers = %v", received.Header)
	}
}

// These are real answers. BetaSeries gives the first one whatever the secret is,
// until the member approves the code.
func TestExchangeStatuses(t *testing.T) {
	for body, want := range map[string]string{
		`{"errors":[{"code":2001,"text":"En attente de l'identification."}]}`:       StatusPending,
		`{"errors":[{"code":2001,"text":"Données d'identification incorrectes."}]}`: StatusRefused,
		`{"errors":[{"code":2001}]}`:                  StatusPending,
		`{"errors":[{"code":4003,"text":"expired"}]}`: StatusExpired,
		`{"errors":[{"code":4004,"text":"denied"}]}`:  StatusDenied,
	} {
		client, received := newClient(t, 400, body)
		status, token, err := client.Exchange(t.Context(), testCode)
		if err != nil || status != want || token != "" {
			t.Errorf("%s: got %q, %q, %v", body, status, token, err)
		}
		if form := received.PostForm; form.Get("client_secret") != testSecret || form.Get("code") != testCode || form.Get("client_id") != testKey {
			t.Errorf("sent %v", form)
		}
	}
}

func TestUnexpectedAnswers(t *testing.T) {
	leak := testSecret + " " + testCode
	for name, c := range map[string]struct {
		status int
		body   string
		code   int
	}{
		"bad key":        {400, `{"errors":[{"code":1001,"text":"` + leak + `"}]}`, CodeBadKey},
		"rate limited":   {429, leak, 0},
		"pending in 500": {500, `{"errors":[{"code":2001}]}`, 2001},
		"redirect":       {302, leak, 0},
		"empty":          {200, ``, 0},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := newClient(t, c.status, c.body)
			_, startErr := client.Start(t.Context())
			_, _, exchangeErr := client.Exchange(t.Context(), testCode)
			for _, err := range []error{startErr, exchangeErr} {
				var unexpected *Error
				if !errors.As(err, &unexpected) || unexpected.HTTPStatus != c.status || unexpected.Code != c.code || unexpected.RetryAfter != "30" {
					t.Fatalf("got %v", err)
				}
				if strings.Contains(err.Error(), testSecret) || strings.Contains(err.Error(), testCode) {
					t.Errorf("leaked in %v", err)
				}
			}
		})
	}
}

func TestTheDefaultAddressIsBetaSeries(t *testing.T) {
	if got := New(Options{}).options.BaseURL; got != "https://api.betaseries.com" {
		t.Fatalf("the secret would go to %s", got)
	}
}

func TestExchangeReturnsTheToken(t *testing.T) {
	for _, body := range []string{`{"access_token":"member-token","token_type":"bearer"}`, "access_token=member-token&token_type=bearer"} {
		client, _ := newClient(t, 200, body)
		if status, token, err := client.Exchange(t.Context(), testCode); err != nil || status != StatusAuthorized || token != "member-token" {
			t.Errorf("%s: got %q, %q, %v", body, status, token, err)
		}
	}
}
