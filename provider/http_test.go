package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"120": 2 * time.Minute, " 5 ": 5 * time.Second, "": defaultRetryAfter, "-3": defaultRetryAfter, "0": defaultRetryAfter,
		"soon": defaultRetryAfter, "86400": maxRetryAfter,
		connectedAt.Add(10 * time.Minute).Format(http.TimeFormat): 10 * time.Minute,
		connectedAt.Add(-time.Minute).Format(http.TimeFormat):     defaultRetryAfter,
	} {
		if got := parseRetryAfter(value, connectedAt); got != want {
			t.Errorf("%q: got %v, want %v", value, got, want)
		}
	}
}

func TestRedirectsNeverCarryTheToken(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the redirect was followed") }))
	defer other.Close()
	first := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer first.Close()
	client := apiClient{http: newHTTPClient(), baseURL: first.URL}
	conn := connection{token: testToken, clientID: testClientID, connectedAt: connectedAt}
	if err := client.get(t.Context(), conn, "/members/infos", nil, nil); asFailure(err).kind != failureUnavailable {
		t.Errorf("got %v", err)
	}
}
