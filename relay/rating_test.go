package relay

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betarating"
)

const (
	movieBody   = `{"type":"movie","tmdb":"603","imdb":"tt0133093"}`
	movieAnswer = `{"movie":{"id":200,"title":"Matrix","notes":{"total":6560,"mean":4.35,"user":0}},"errors":[]}`
)

func TestRatingOfATitle(t *testing.T) {
	relay := newRelay(t, 200, movieAnswer)
	for range 2 { // the second answer comes from memory
		recorder := relay.send("POST", "/v1/rating", allowedPeer, movieBody)
		if want := `{"found":true,"mean":4.35,"votes":6560}`; recorder.Code != 200 || strings.TrimSpace(recorder.Body.String()) != want {
			t.Fatalf("got %d %s, want %s", recorder.Code, recorder.Body, want)
		}
	}
	if len(*relay.paths) != 1 || (*relay.paths)[0] != "GET /movies/movie?tmdb_id=603" {
		t.Errorf("called %v", *relay.paths)
	}
	relay.send("POST", "/v1/rating", allowedPeer, `{"type":"show","tvdb":"81189"}`)
	if len(*relay.paths) != 2 || (*relay.paths)[1] != "GET /shows/display?thetvdb_id=81189" {
		t.Errorf("called %v", *relay.paths)
	}
}

func TestUnknownTitleIsRemembered(t *testing.T) {
	relay := newRelay(t, 400, `{"errors":[{"code":4001,"text":"?"}]}`)
	for range 2 {
		recorder := relay.send("POST", "/v1/rating", allowedPeer, `{"type":"show","tvdb":"81189"}`)
		if recorder.Code != 200 || strings.TrimSpace(recorder.Body.String()) != `{"found":false}` {
			t.Fatalf("got %d %s", recorder.Code, recorder.Body)
		}
	}
	if len(*relay.paths) != 1 {
		t.Errorf("called %v", *relay.paths)
	}
}

// The key must never leave the relay with a rating, even if BetaSeries repeats
// it, and a failure must not be remembered as an answer.
func TestRatingFailuresStayGenericAndPrivate(t *testing.T) {
	leak := testClientID + " " + testSecret
	for name, c := range map[string]struct {
		status int
		body   string
		want   int
		code   string
	}{
		"bad key":       {400, `{"errors":[{"code":1001,"text":"` + leak + `"}]}`, 502, "upstream"},
		"broken title":  {500, leak, 502, "title_failed"},
		"outage":        {503, leak, 502, "upstream"},
		"HTML with 200": {200, "<html>" + leak, 502, "upstream"},
		"redirect":      {302, leak, 502, "upstream"},
		"slow down":     {429, leak, 429, "rate_limited"},
	} {
		t.Run(name, func(t *testing.T) {
			relay := newRelay(t, c.status, c.body)
			for range 2 {
				recorder := relay.send("POST", "/v1/rating", allowedPeer, movieBody)
				wantError(t, recorder, c.want, c.code)
				if (recorder.Header().Get("Retry-After") != "") != (c.want == 429) {
					t.Errorf("Retry-After = %q", recorder.Header().Get("Retry-After"))
				}
				wantPrivate(t, relay, recorder.Body.String(), recorder.Header())
			}
			calls := 2
			if c.want == 429 { // the relay stops asking
				calls = 1
			}
			if len(*relay.paths) != calls {
				t.Errorf("called %v", *relay.paths)
			}
		})
	}
	relay := newRelay(t, 200, `{"movie":{"id":1,"title":"`+leak+`","notes":{"total":1,"mean":4}}}`)
	recorder := relay.send("POST", "/v1/rating", allowedPeer, movieBody)
	if recorder.Code != 200 {
		t.Fatalf("got %d", recorder.Code)
	}
	wantPrivate(t, relay, recorder.Body.String(), recorder.Header())
}

func wantPrivate(t *testing.T, relay relayUnderTest, body string, headers http.Header) {
	t.Helper()
	var all strings.Builder
	_ = headers.Write(&all)
	for _, private := range []string{testClientID, testSecret} {
		if strings.Contains(body+all.String()+relay.logs.String(), private) {
			t.Errorf("leaked %q in %s %s %s", private, body, all.String(), relay.logs)
		}
	}
}

func TestRatingRefusesInvalidRequests(t *testing.T) {
	for name, body := range map[string]string{
		"empty":         "",
		"no type":       `{"tmdb":"603"}`,
		"unknown type":  `{"type":"member","tmdb":"603"}`,
		"no ID":         `{"type":"movie"}`,
		"bad ID":        `{"type":"movie","tmdb":"603&id=1"}`,
		"number":        `{"type":"movie","tmdb":603}`,
		"unknown field": `{"type":"movie","tmdb":"603","path":"/members/infos"}`,
		"BetaSeries ID": `{"type":"movie","id":"200"}`,
		"two values":    movieBody + movieBody,
		"padded":        movieBody + strings.Repeat(" ", 5000),
	} {
		t.Run(name, func(t *testing.T) {
			relay := newRelay(t, 200, movieAnswer)
			wantError(t, relay.send("POST", "/v1/rating", allowedPeer, body), 400, "invalid_request")
			if len(*relay.paths) != 0 {
				t.Errorf("called %v", *relay.paths)
			}
		})
	}
}

func TestRatingIsClosedToStrangers(t *testing.T) {
	relay := newRelay(t, 200, movieAnswer)
	wantError(t, relay.send("POST", "/v1/rating", "198.51.100.9:5000", movieBody), 403, "private")
	if got := relay.send("GET", "/v1/rating", allowedPeer, ""); got.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: got %d", got.Code)
	}
	if len(*relay.paths) != 0 {
		t.Errorf("called %v", *relay.paths)
	}
}

func TestRatingsCannotBlockLogins(t *testing.T) {
	relay := newRelay(t, 200, deviceAnswer)
	for range ratingLimits.client {
		if got := relay.send("POST", "/v1/rating", allowedPeer, `{}`); got.Code != 400 {
			t.Fatalf("refused too early: %d", got.Code)
		}
	}
	wantError(t, relay.send("POST", "/v1/rating", allowedPeer, movieBody), 429, "rate_limited")
	if got := relay.send("POST", "/v1/device", allowedPeer, ""); got.Code != 200 {
		t.Errorf("login: got %d", got.Code)
	}
}

func TestRatingCacheForgetsAndStaysSmall(t *testing.T) {
	now := limiterStart
	cache := newRatingCache(2, time.Hour, func() time.Time { return now })
	query := func(id string) betarating.Query { return betarating.Query{Type: betarating.Movie, TMDB: id} }
	known := func(id string) bool { _, known := cache.get(query(id)); return known }

	cache.put(query("1"), ratingAnswer{Found: true, Mean: 4, Votes: 2})
	now = now.Add(30 * time.Minute)
	cache.put(query("2"), ratingAnswer{})
	if got, _ := cache.get(query("1")); got.Mean != 4 || !known("2") {
		t.Fatalf("entries = %v", cache.entries)
	}
	now = now.Add(30 * time.Minute)
	if known("1") || !known("2") {
		t.Fatal("an answer lasts one hour")
	}
	cache.put(query("3"), ratingAnswer{})
	if !known("2") || !known("3") || len(cache.entries) != 2 {
		t.Fatalf("an old answer must make room first: %v", cache.entries)
	}
	// Otherwise one caller could fill the cache and make it useless for a day.
	cache.put(query("4"), ratingAnswer{})
	if !known("4") || len(cache.entries) != 2 {
		t.Fatalf("a full cache must take a new answer: %v", cache.entries)
	}
	cache.put(query("4"), ratingAnswer{Found: true})
	if got, _ := cache.get(query("4")); !got.Found || len(cache.entries) != 2 {
		t.Fatalf("a known title must be updated in place: %v", cache.entries)
	}
}
