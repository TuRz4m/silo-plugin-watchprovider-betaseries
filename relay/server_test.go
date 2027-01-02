package relay

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

const (
	testClientID   = "public-app-key"
	testDeviceCode = "device-code-0123456789"
	testToken      = "member-token-abcdef"
	allowedPeer    = "203.0.113.7:5000"

	deviceAnswer = `{"device_code":"device-code-0123456789","user_code":"ABC123","verification_url":"https://www.betaseries.com/device","expires_in":1800,"interval":5}`
	deviceBody   = `{"device_code":"` + testDeviceCode + `"}`
)

type relayUnderTest struct {
	handler  http.Handler
	logs     *bytes.Buffer
	upstream *[]url.Values // forms BetaSeries received
	paths    *[]string
}

// newRelay builds a relay whose BetaSeries always gives the same answer.
func newRelay(t *testing.T, status int, body string) relayUnderTest {
	t.Helper()
	var forms []url.Values
	var paths []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		forms = append(forms, r.PostForm)
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(api.Close)
	return relayWithAPI(t, api.URL, &forms, &paths)
}

func relayWithAPI(t *testing.T, apiURL string, forms *[]url.Values, paths *[]string) relayUnderTest {
	t.Helper()
	access, err := parseAccessList("203.0.113.7")
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	config := Config{
		ClientID: testClientID, ClientSecret: testSecret, Access: access,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("172.18.0.1/32")},
	}
	handler := newHandler(config, slog.New(slog.NewTextHandler(logs, nil)), apiURL)
	return relayUnderTest{handler: handler, logs: logs, upstream: forms, paths: paths}
}

func (r relayUnderTest) send(method, path, peer, body string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr = peer
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	r.handler.ServeHTTP(recorder, request)
	return recorder
}

func decode(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("answer is not JSON: %q", recorder.Body)
	}
	return got
}

func wantError(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if got := decode(t, recorder); recorder.Code != status || got["error"] != code {
		t.Fatalf("got %d %v, want %d %q", recorder.Code, got, status, code)
	}
}

func TestDeviceStartsALogin(t *testing.T) {
	relay := newRelay(t, 200, deviceAnswer)
	recorder := relay.send("POST", "/v1/device", allowedPeer, "")
	got := decode(t, recorder)
	if recorder.Code != 200 || got["device_code"] != testDeviceCode || got["user_code"] != "ABC123" ||
		got["verification_url"] != "https://www.betaseries.com/device" || got["expires_in"] != 1800.0 || got["interval"] != 5.0 {
		t.Fatalf("got %d %v", recorder.Code, got)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Error("a login answer must not be cached")
	}
	if (*relay.paths)[0] != "POST /oauth/device" {
		t.Errorf("called %v", *relay.paths)
	}
	form := (*relay.upstream)[0]
	if form.Get("client_id") != testClientID || form.Has("client_secret") {
		t.Errorf("sent %v", form)
	}
}

func TestTokenStatuses(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"pending":    {400, `{"errors":[{"code":2001,"text":"waiting"}]}`, "pending"},
		"refused":    {400, `{"errors":[{"code":2001,"text":"Données d'identification incorrectes."}]}`, "pending"},
		"expired":    {400, `{"errors":[{"code":4003,"text":"expired"}]}`, "expired"},
		"denied":     {400, `{"errors":[{"code":4004,"text":"denied"}]}`, "denied"},
		"authorized": {200, `{"access_token":"` + testToken + `","token_type":"bearer"}`, "authorized"},
		"urlencoded": {200, `access_token=` + testToken + `&token_type=bearer`, "authorized"},
	} {
		t.Run(name, func(t *testing.T) {
			relay := newRelay(t, c.status, c.body)
			recorder := relay.send("POST", "/v1/token", allowedPeer, deviceBody)
			got := decode(t, recorder)
			if recorder.Code != 200 || got["status"] != c.want {
				t.Fatalf("got %d %v", recorder.Code, got)
			}
			if logged := strings.Contains(relay.logs.String(), "BETASERIES_CLIENT_SECRET"); logged != (name == "refused") {
				t.Errorf("log = %s", relay.logs)
			}
			if c.want == "authorized" {
				if got["access_token"] != testToken || got["client_id"] != testClientID {
					t.Fatalf("got %v", got)
				}
			} else if len(got) != 1 {
				t.Fatalf("only the status is expected, got %v", got)
			}
			form := (*relay.upstream)[0]
			if (*relay.paths)[0] != "POST /oauth/access_token" || form.Get("code") != testDeviceCode ||
				form.Get("client_id") != testClientID || form.Get("client_secret") != testSecret {
				t.Errorf("sent %v %v", *relay.paths, form)
			}
		})
	}
}

// Whatever BetaSeries answers, its text must reach neither the caller nor the
// logs: it could repeat the secret, the code or a token.
func TestUpstreamFailuresStayGenericAndPrivate(t *testing.T) {
	leak := testSecret + " " + testDeviceCode + " " + testToken
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"bad key":           {400, `{"errors":[{"code":1001,"text":"` + leak + `"}]}`},
		"unknown code":      {400, `{"errors":[{"code":9999,"text":"` + leak + `"}]}`},
		"HTML error":        {502, "<html>" + leak + "</html>"},
		"HTML with 200":     {200, "<html>" + leak + "</html>"},
		"error with 200":    {200, `{"errors":[{"code":1001}],"access_token":"` + testToken + `"}`},
		"pending in a 500":  {500, `{"errors":[{"code":2001}]}`},
		"redirect":          {302, leak},
		"empty":             {200, ""},
		"no fields":         {200, "{}"},
		"token with spaces": {200, `{"access_token":"a b"}`},
		"too long":          {200, `{"access_token":"` + strings.Repeat("a", 100_000) + `"}`},
	} {
		t.Run(name, func(t *testing.T) {
			for path, body := range map[string]string{"/v1/token": deviceBody, "/v1/device": ""} {
				relay := newRelay(t, c.status, c.body)
				recorder := relay.send("POST", path, allowedPeer, body)
				wantError(t, recorder, 502, "upstream")
				if len(*relay.paths) != 1 {
					t.Errorf("expected one call, got %v", *relay.paths)
				}
				for _, private := range []string{testSecret, testDeviceCode, testToken} {
					if strings.Contains(recorder.Body.String()+relay.logs.String(), private) {
						t.Errorf("%s leaked %q", path, private)
					}
				}
			}
		})
	}
}

func TestUnreachableUpstream(t *testing.T) {
	api := httptest.NewServer(http.NotFoundHandler())
	api.Close()
	relay := relayWithAPI(t, api.URL, nil, nil)
	wantError(t, relay.send("POST", "/v1/token", allowedPeer, deviceBody), 502, "upstream")
	if logs := relay.logs.String(); strings.Contains(logs, testSecret) || strings.Contains(logs, testDeviceCode) {
		t.Errorf("leaked in %s", logs)
	}
}

func TestTokenRefusesInvalidRequests(t *testing.T) {
	for name, body := range map[string]string{
		"empty":      "",
		"no code":    `{}`,
		"not JSON":   `device_code=` + testDeviceCode,
		"short code": `{"device_code":"abc"}`,
		"spaces":     `{"device_code":"device code 0123456789"}`,
		"two values": deviceBody + deviceBody,
		"huge":       `{"device_code":"` + strings.Repeat("a", 5000) + `"}`,
		"padded":     deviceBody + strings.Repeat(" ", 5000),
	} {
		t.Run(name, func(t *testing.T) {
			relay := newRelay(t, 200, "")
			wantError(t, relay.send("POST", "/v1/token", allowedPeer, body), 400, "invalid_request")
			if len(*relay.paths) != 0 {
				t.Error("BetaSeries was called")
			}
		})
	}
}

func TestDeviceCodeCannotAddParameters(t *testing.T) {
	relay := newRelay(t, 400, `{"errors":[{"code":2001}]}`)
	relay.send("POST", "/v1/token", allowedPeer, `{"device_code":"0123456789&client_id=x"}`)
	form := (*relay.upstream)[0]
	if form.Get("code") != "0123456789&client_id=x" || len(form["client_id"]) != 1 || form.Get("client_id") != testClientID {
		t.Fatalf("sent %v", form)
	}
}

func TestStrangersAreRefused(t *testing.T) {
	for name, c := range map[string]struct{ peer, forwarded, logged string }{
		"direct":            {"198.51.100.9:5000", "", "198.51.100.9"},
		"fake header":       {"198.51.100.9:5000", "203.0.113.7", "RELAY_TRUSTED_PROXIES"},
		"through the proxy": {"172.18.0.1:5000", "203.0.113.7, 198.51.100.9", "198.51.100.9"},
	} {
		t.Run(name, func(t *testing.T) {
			relay := newRelay(t, 200, deviceAnswer)
			var headers []string
			if c.forwarded != "" {
				headers = []string{"X-Forwarded-For", c.forwarded}
			}
			wantError(t, relay.send("POST", "/v1/device", c.peer, "", headers...), 403, "private")
			wantError(t, relay.send("POST", "/v1/token", c.peer, deviceBody, headers...), 403, "private")
			if len(*relay.paths) != 0 {
				t.Error("BetaSeries was called")
			}
			if !strings.Contains(relay.logs.String(), c.logged) {
				t.Errorf("the log must help find the cause: %s", relay.logs)
			}
		})
	}
	relay := newRelay(t, 200, deviceAnswer)
	if got := relay.send("POST", "/v1/device", "172.18.0.1:5000", "", "X-Forwarded-For", "203.0.113.7"); got.Code != 200 {
		t.Errorf("the allowed address was refused through the proxy: %d", got.Code)
	}
}

func TestRateLimits(t *testing.T) {
	relay := newRelay(t, 200, deviceAnswer)
	for range deviceLimits.client {
		if got := relay.send("POST", "/v1/device", allowedPeer, ""); got.Code != 200 {
			t.Fatalf("refused too early: %d", got.Code)
		}
	}
	refused := relay.send("POST", "/v1/device", allowedPeer, "")
	wantError(t, refused, 429, "rate_limited")
	if wait, err := time.ParseDuration(refused.Header().Get("Retry-After") + "s"); err != nil || wait < time.Second || wait > time.Minute {
		t.Errorf("Retry-After = %q", refused.Header().Get("Retry-After"))
	}
	if got := relay.send("POST", "/v1/token", allowedPeer, `{}`); got.Code != 400 {
		t.Errorf("polling has its own limit, got %d", got.Code)
	}
}

func TestOnlyTheLoginRoutesExist(t *testing.T) {
	relay := newRelay(t, 200, deviceAnswer)
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/healthz", 200},
		{"GET", "/v1/device", 405},
		{"GET", "/v1/token", 405},
		{"POST", "/oauth/access_token", 404},
		{"POST", "/v1/token/extra", 404},
		{"GET", "/", 404},
	} {
		// A stranger on purpose: the health check must not need access.
		if got := relay.send(c.method, c.path, "198.51.100.9:5000", ""); got.Code != c.want {
			t.Errorf("%s %s: got %d, want %d", c.method, c.path, got.Code, c.want)
		}
	}
	if len(*relay.paths) != 0 {
		t.Error("BetaSeries was called")
	}
}
