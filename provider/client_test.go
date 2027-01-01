package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendPostsTheFormBetaSeriesAccepts(t *testing.T) {
	fake := newFakeBetaSeries(t)
	client := newWebhookClient()
	client.endpoint = fake.URL + webhookPath

	got := client.send(context.Background(), testToken, []byte(`{"title":"cœur"}`))

	if got.outcome != outcomeSent {
		t.Fatalf("outcome = %v, want sent", got.outcome)
	}
	requests := fake.received()
	if len(requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(requests))
	}
	r := requests[0]
	if r.method != http.MethodPost || r.path != webhookPath || r.token != testToken || r.payload != `{"title":"cœur"}` {
		t.Fatalf("unexpected request: %+v", r)
	}
	if r.userAgent != userAgent {
		t.Fatalf("user agent = %q", r.userAgent)
	}
	if !strings.HasPrefix(r.contentType, "multipart/form-data; boundary=") {
		t.Fatalf("content type = %q", r.contentType)
	}
}

func TestSendClassifiesResponses(t *testing.T) {
	cases := map[int]outcome{
		http.StatusOK:                    outcomeSent,
		http.StatusNoContent:             outcomeSent,
		http.StatusBadRequest:            outcomeRejected,
		http.StatusRequestEntityTooLarge: outcomeRejected,
		http.StatusUnprocessableEntity:   outcomeRejected,
		http.StatusUnauthorized:          outcomeUnauthorized,
		// The address is the same for every event, so these are about
		// BetaSeries as a whole and not about one title.
		http.StatusFound:               outcomeUnavailable,
		http.StatusForbidden:           outcomeUnavailable,
		http.StatusNotFound:            outcomeUnavailable,
		http.StatusRequestTimeout:      outcomeUnavailable,
		http.StatusTooManyRequests:     outcomeRateLimited,
		http.StatusInternalServerError: outcomeFailed,
		http.StatusBadGateway:          outcomeUnavailable,
		http.StatusServiceUnavailable:  outcomeUnavailable,
		http.StatusGatewayTimeout:      outcomeUnavailable,
	}
	for status, want := range cases {
		t.Run(http.StatusText(status), func(t *testing.T) {
			fake := newFakeBetaSeries(t, status)
			client := newWebhookClient()
			client.endpoint = fake.URL + webhookPath
			if got := client.send(context.Background(), testToken, []byte("{}")); got.outcome != want {
				t.Fatalf("status %d: outcome = %v, want %v", status, got.outcome, want)
			}
		})
	}
}

func TestSendDoesNotFollowRedirects(t *testing.T) {
	other := newFakeBetaSeries(t)
	fake := newFakeBetaSeries(t, http.StatusTemporaryRedirect)
	fake.headers.Set("Location", other.URL+"/elsewhere")
	client := newWebhookClient()
	client.endpoint = fake.URL + webhookPath

	client.send(context.Background(), testToken, []byte("{}"))

	if n := len(other.received()); n != 0 {
		t.Fatalf("redirect was followed %d times", n)
	}
}

func TestSendReportsNetworkFailureAndTimeoutAsUnavailable(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(release) })

	for name, url := range map[string]string{"refused": closed.URL, "timeout": slow.URL} {
		t.Run(name, func(t *testing.T) {
			client := newWebhookClient()
			client.endpoint = url + webhookPath
			client.http.Timeout = 100 * time.Millisecond
			if got := client.send(context.Background(), testToken, []byte("{}")); got.outcome != outcomeUnavailable {
				t.Fatalf("outcome = %v, want unavailable", got.outcome)
			}
		})
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := connectedAt
	cases := map[string]time.Duration{
		"":                              defaultRetryAfter,
		"soon":                          defaultRetryAfter,
		"-5":                            defaultRetryAfter,
		"120":                           2 * time.Minute,
		"999999999":                     maxRetryAfter,
		"Fri, 01 Jan 2027 12:05:00 GMT": 5 * time.Minute,
		"Fri, 01 Jan 2027 11:00:00 GMT": defaultRetryAfter,
	}
	for value, want := range cases {
		if got := parseRetryAfter(value, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestClientLimitsEachRequestTo15Seconds(t *testing.T) {
	if got := newWebhookClient().http.Timeout; got != 15*time.Second {
		t.Fatalf("timeout = %v, want 15s", got)
	}
}
