package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGateLimitsLookupsPerMinute(t *testing.T) {
	now := limiterStart
	gate := newLookupGate(5, 3, func() time.Time { return now })
	for range 3 {
		leave, _ := gate.enter()
		if leave == nil {
			t.Fatal("refused under the limit")
		}
		leave()
	}
	now = now.Add(20 * time.Second)
	if leave, wait := gate.enter(); leave != nil || wait != 40*time.Second {
		t.Fatalf("wait = %v, want a refusal for 40s", wait)
	}
	now = now.Add(40 * time.Second)
	if leave, _ := gate.enter(); leave == nil {
		t.Fatal("still refused after a minute")
	}
}

func TestGateLimitsLookupsAtOnce(t *testing.T) {
	gate := newLookupGate(2, 3, time.Now)
	first, _ := gate.enter()
	second, _ := gate.enter()
	for range 10 {
		if leave, wait := gate.enter(); leave != nil || wait <= 0 {
			t.Fatalf("a third lookup started, wait %v", wait)
		}
	}
	first()
	if leave, _ := gate.enter(); leave == nil {
		t.Fatal("refusals must not use up the minute, and a finished lookup must make room")
	}
	second()
}

func TestGatePausesAsLongAsBetaSeriesAsks(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"": time.Minute, "nonsense": time.Minute, "0": time.Minute, "-5": time.Minute,
		"600": 10 * time.Minute, "999999": time.Hour, "99999999999999999999": time.Minute,
		limiterStart.Add(90 * time.Second).Format(http.TimeFormat): 90 * time.Second,
		limiterStart.Add(-time.Hour).Format(http.TimeFormat):       time.Minute,
	} {
		now := limiterStart
		gate := newLookupGate(2, 10, func() time.Time { return now })
		if got := gate.pause(header); got != want {
			t.Errorf("%q: paused for %v, want %v", header, got, want)
		}
		now = now.Add(want - time.Second)
		if leave, wait := gate.enter(); leave != nil || wait != time.Second {
			t.Errorf("%q: wait = %v before the end", header, wait)
		}
		now = now.Add(time.Second)
		if leave, _ := gate.enter(); leave == nil {
			t.Errorf("%q: still paused", header)
		}
	}
}

// Logins use the same key, so ratings must leave BetaSeries alone once it asks.
func TestRatingsStopWhenBetaSeriesAsks(t *testing.T) {
	calls := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			calls++
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(deviceAnswer))
	}))
	t.Cleanup(api.Close)
	relay := relayWithAPI(t, api.URL, &[]url.Values{}, &[]string{})
	for i := range 20 {
		recorder := relay.send("POST", "/v1/rating", allowedPeer, `{"type":"movie","tmdb":"`+strconv.Itoa(i+1)+`"}`)
		wantError(t, recorder, 429, "rate_limited")
		if wait, _ := strconv.Atoi(recorder.Header().Get("Retry-After")); wait < 590 || wait > 600 {
			t.Fatalf("Retry-After = %d", wait)
		}
	}
	if calls != 1 {
		t.Errorf("BetaSeries was called %d times", calls)
	}
	if got := relay.send("POST", "/v1/device", allowedPeer, ""); got.Code != 200 {
		t.Errorf("login: got %d", got.Code)
	}
}

func TestAbandonedRatingIsNotAnError(t *testing.T) {
	relay := newRelay(t, 200, movieAnswer)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequestWithContext(ctx, "POST", "/v1/rating", strings.NewReader(movieBody))
	request.RemoteAddr = allowedPeer
	relay.handler.ServeHTTP(httptest.NewRecorder(), request)
	if relay.logs.Len() != 0 {
		t.Errorf("logged %s", relay.logs)
	}
}
