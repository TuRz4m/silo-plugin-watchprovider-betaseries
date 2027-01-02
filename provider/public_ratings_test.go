package provider

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betarating"
)

const (
	relayRating  = `{"found":true,"mean":4.7,"votes":14171}`
	directRating = `{"show":{"id":481,"notes":{"total":14171,"mean":4.7}},"errors":[]}`
)

// unreachableURL proves that a way is not used.
const unreachableURL = "http://127.0.0.1:1"

func newPublic(t *testing.T, apiURL string, settings map[string]any) *PublicRatings {
	t.Helper()
	ratings := newPublicRatings(apiURL)
	value, err := structpb.NewStruct(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := ratings.Configure(t.Context(), []*pluginv1.ConfigEntry{{Key: loginForm, Value: value}}); err != nil {
		t.Fatal(err)
	}
	return ratings
}

func relayRatingsOf(t *testing.T, status int, body string, received *[]string) *PublicRatings {
	t.Helper()
	return newPublic(t, unreachableURL, map[string]any{"service_url": newFakeSite(t, status, body, received)})
}

func ownKeyRatings(t *testing.T, status int, body string, received *[]string) *PublicRatings {
	t.Helper()
	return newPublic(t, newFakeSite(t, status, body, received), map[string]any{
		"method": methodOwnKey, "service_url": unreachableURL, "api_key": ownKey, "api_secret": testSecret,
	})
}

func metadataRequest(t *testing.T, itemType string, ids map[string]any) *pluginv1.GetMetadataRequest {
	t.Helper()
	providerIDs, err := structpb.NewStruct(ids)
	if err != nil {
		t.Fatal(err)
	}
	return &pluginv1.GetMetadataRequest{ItemType: itemType, ProviderIds: providerIDs}
}

func TestPublicRatingIsAllThatIsGiven(t *testing.T) {
	sources, err := structpb.NewStruct(map[string]any{"sources": map[string]any{"betaseries": map[string]any{"score": 94.0, "votes": 14171.0}}})
	if err != nil {
		t.Fatal(err)
	}
	// Anything more could change the title in Silo.
	want := &pluginv1.GetMetadataResponse{Item: &pluginv1.MetadataItem{Ratings: sources}}
	for name, c := range map[string]struct {
		newRatings func(*testing.T, int, string, *[]string) *PublicRatings
		body, call string
	}{
		"relay":   {relayRatingsOf, relayRating, `POST /v1/rating {"type":"show","tvdb":"81189"}`},
		"own key": {ownKeyRatings, directRating, "GET /shows/display "},
	} {
		t.Run(name, func(t *testing.T) {
			var received []string
			got, err := c.newRatings(t, 200, c.body, &received).GetMetadata(t.Context(), metadataRequest(t, "series", map[string]any{"tvdb": "81189"}))
			if err != nil || !proto.Equal(got, want) {
				t.Fatalf("got %v, %v, want %v", got, err, want)
			}
			if !slices.Equal(received, []string{c.call}) {
				t.Errorf("sent %q, want %q", received, c.call)
			}
		})
	}
}

func TestOnlyUsefulIDsAreSent(t *testing.T) {
	for name, c := range map[string]struct {
		itemType string
		ids      map[string]any
		want     string // empty if nothing is asked
	}{
		"movie":        {"movie", map[string]any{"tmdb": "603", "imdb": "tt0133093", "tvdb": "1"}, `{"type":"movie","tmdb":"603","imdb":"tt0133093"}`},
		"series":       {"series", map[string]any{"tmdb": "1396", "imdb": "tt0903747", "tvdb": "81189"}, `{"type":"show","imdb":"tt0903747","tvdb":"81189"}`},
		"bad IMDb ID":  {"movie", map[string]any{"tmdb": "603", "imdb": "603"}, `{"type":"movie","tmdb":"603"}`},
		"number":       {"movie", map[string]any{"tmdb": 603.0}, ""},
		"no useful ID": {"series", map[string]any{"tmdb": "1396"}, ""},
		"no ID":        {"movie", nil, ""},
		"episode":      {"episode", map[string]any{"imdb": "tt0133093"}, ""},
		"audiobook":    {"audiobook", map[string]any{"imdb": "tt0133093"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var received []string
			got, err := relayRatingsOf(t, 200, `{"found":false}`, &received).GetMetadata(t.Context(), metadataRequest(t, c.itemType, c.ids))
			if err != nil || got == nil || got.GetItem() != nil {
				t.Fatalf("got %v, %v, want no title", got, err)
			}
			if sent := strings.TrimPrefix(strings.Join(received, "|"), "POST /v1/rating "); sent != c.want {
				t.Errorf("sent %s, want %s", sent, c.want)
			}
		})
	}
}

func TestPublicRatingFailures(t *testing.T) {
	leak := ownKey + " " + testSecret
	for name, c := range map[string]struct {
		newRatings func(*testing.T, int, string, *[]string) *PublicRatings
		status     int
		body       string
		want       codes.Code
		pauses     bool
	}{
		"private relay":       {relayRatingsOf, 403, `{"error":"private"}`, codes.PermissionDenied, true},
		"busy relay":          {relayRatingsOf, 429, `{"error":"rate_limited"}`, codes.ResourceExhausted, true},
		"relay without route": {relayRatingsOf, 404, "404 page not found", codes.FailedPrecondition, true},
		"relay upstream":      {relayRatingsOf, 502, `{"error":"upstream"}`, codes.Unavailable, true},
		"relay title":         {relayRatingsOf, 502, `{"error":"title_failed"}`, codes.NotFound, false},
		"relay refusal":       {relayRatingsOf, 400, `{"error":"invalid_request"}`, codes.NotFound, false},
		"not a relay":         {relayRatingsOf, 200, "<html>", codes.Unavailable, true},
		"impossible mean":     {relayRatingsOf, 200, `{"found":true,"mean":9,"votes":2}`, codes.Unavailable, true},
		"impossible votes":    {relayRatingsOf, 200, `{"found":true,"mean":4,"votes":0}`, codes.Unavailable, true},
		"refused key":         {ownKeyRatings, 400, `{"errors":[{"code":1001,"text":"` + leak + `"}]}`, codes.PermissionDenied, true},
		"busy BetaSeries":     {ownKeyRatings, 429, leak, codes.ResourceExhausted, true},
		"outage":              {ownKeyRatings, 503, leak, codes.Unavailable, true},
		"broken title":        {ownKeyRatings, 500, leak, codes.NotFound, false},
	} {
		t.Run(name, func(t *testing.T) {
			var received []string
			ratings := c.newRatings(t, c.status, c.body, &received)
			for range 2 {
				_, err := ratings.GetMetadata(t.Context(), metadataRequest(t, "series", map[string]any{"tvdb": "81189"}))
				if grpcstatus.Code(err) != c.want {
					t.Fatalf("got %v, want %v", err, c.want)
				}
				if strings.Contains(err.Error(), ownKey) || strings.Contains(err.Error(), testSecret) {
					t.Errorf("leaked in %v", err)
				}
			}
			if paused := len(received) == 1; paused != c.pauses {
				t.Errorf("%d calls, want a pause: %v", len(received), c.pauses)
			}
		})
	}
}

func TestLookupsResumeAfterAPause(t *testing.T) {
	var received []string
	ratings := relayRatingsOf(t, 429, `{"error":"rate_limited"}`, &received)
	now := connectedAt
	ratings.now = func() time.Time { return now }
	request := metadataRequest(t, "movie", map[string]any{"tmdb": "603"})
	for _, c := range []struct {
		after time.Duration
		calls int
	}{{0, 1}, {29 * time.Second, 1}, {2 * time.Second, 2}} { // the relay said 30 seconds
		now = now.Add(c.after)
		if _, err := ratings.GetMetadata(t.Context(), request); grpcstatus.Code(err) != codes.ResourceExhausted || len(received) != c.calls {
			t.Fatalf("after %v: %v, %d calls, want %d", c.after, err, len(received), c.calls)
		}
	}
}

func TestBadSettingsStopRatingsOnly(t *testing.T) {
	for name, settings := range map[string]map[string]any{
		"no secret":   {"method": methodOwnKey, "api_key": ownKey},
		"bad address": {"service_url": "http://relay.example"},
	} {
		t.Run(name, func(t *testing.T) {
			ratings := newPublic(t, unreachableURL, settings)
			_, err := ratings.GetMetadata(t.Context(), metadataRequest(t, "movie", map[string]any{"tmdb": "603"}))
			if grpcstatus.Code(err) != codes.FailedPrecondition || strings.Contains(err.Error(), ownKey) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestRatingsUseTheRelayByDefault(t *testing.T) {
	ratings := NewPublicRatings()
	check := func() {
		t.Helper()
		source, ok := ratings.source.(relayRatings)
		if !ok || source.relay.baseURL != relayURL {
			t.Fatalf("source = %#v", ratings.source)
		}
	}
	check()
	if err := ratings.Configure(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestPaceSpreadsLookups(t *testing.T) {
	start := connectedAt
	p := pace{interval: time.Second, maxWait: 2 * time.Second}
	for i, want := range []time.Duration{0, time.Second, 2 * time.Second} {
		if wait, ok := p.reserve(start); !ok || wait != want {
			t.Fatalf("lookup %d waits %v, %v, want %v", i, wait, ok, want)
		}
	}
	if _, ok := p.reserve(start); ok {
		t.Fatal("a long queue must be refused")
	}
	if wait, ok := p.reserve(start.Add(time.Second)); !ok || wait != 2*time.Second {
		t.Fatalf("a refusal must not take a turn, wait = %v, %v", wait, ok)
	}
	if wait, _ := p.reserve(start.Add(time.Minute)); wait != 0 {
		t.Fatalf("an old queue is over, wait = %v", wait)
	}
}

func TestWaitingStopsWithTheRequest(t *testing.T) {
	var received []string
	ratings := relayRatingsOf(t, 200, relayRating, &received)
	ratings.pace = pace{interval: time.Hour, maxWait: 2 * time.Hour}
	request := metadataRequest(t, "movie", map[string]any{"tmdb": "603"})
	if _, err := ratings.GetMetadata(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ratings.GetMetadata(ctx, request); grpcstatus.Code(err) != codes.Canceled {
		t.Fatalf("err = %v", err)
	}
	ratings.pace.maxWait = time.Minute
	if _, err := ratings.GetMetadata(t.Context(), request); grpcstatus.Code(err) != codes.ResourceExhausted {
		t.Fatalf("err = %v", err)
	}
	if len(received) != 1 {
		t.Errorf("%d calls, want 1", len(received))
	}
}

// fakeSource answers lookups with a function.
type fakeSource func(ctx context.Context) error

func (f fakeSource) lookup(ctx context.Context, _ betarating.Query) (betarating.Rating, bool, error) {
	return betarating.Rating{Mean: 4, Votes: 2}, true, f(ctx)
}

// Silo cancels the other lookups of a page when one fails. That says nothing
// about the service.
func TestACancelledLookupDoesNotPause(t *testing.T) {
	ratings := NewPublicRatings()
	request := metadataRequest(t, "movie", map[string]any{"tmdb": "603"})
	ctx, cancel := context.WithCancel(t.Context())
	ratings.source = fakeSource(func(context.Context) error {
		cancel() // once the call has started
		return &ratingFailure{code: codes.Unavailable, message: unreachableText}
	})
	if _, err := ratings.GetMetadata(ctx, request); grpcstatus.Code(err) != codes.Canceled {
		t.Fatalf("err = %v", err)
	}
	ratings.source = fakeSource(func(context.Context) error { return nil })
	if _, err := ratings.GetMetadata(t.Context(), request); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestAPauseAlsoStopsWaitingLookups(t *testing.T) {
	ratings := NewPublicRatings()
	ratings.pace = pace{interval: 300 * time.Millisecond, maxWait: time.Second}
	request := metadataRequest(t, "movie", map[string]any{"tmdb": "603"})
	var calls atomic.Int32
	waiting := make(chan error, 1)
	ratings.source = fakeSource(func(context.Context) error {
		if calls.Add(1) > 1 {
			return nil
		}
		ratings.mu.Lock()
		before := ratings.pace.next
		ratings.mu.Unlock()
		go func() {
			_, err := ratings.GetMetadata(t.Context(), request)
			waiting <- err
		}()
		for queued := false; !queued; time.Sleep(time.Millisecond) {
			ratings.mu.Lock()
			queued = ratings.pace.next.After(before)
			ratings.mu.Unlock()
		}
		return &ratingFailure{code: codes.PermissionDenied, message: relayPrivateText}
	})
	for _, err := range []error{second(ratings.GetMetadata(t.Context(), request)), <-waiting} {
		if grpcstatus.Code(err) != codes.PermissionDenied {
			t.Errorf("err = %v", err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("%d calls, want 1", calls.Load())
	}
}

func second[T any](_ T, err error) error { return err }

func TestALaterFailureDoesNotShortenAPause(t *testing.T) {
	ratings := NewPublicRatings()
	now := connectedAt
	ratings.now = func() time.Time { return now }
	_ = ratings.failed(t.Context(), &ratingFailure{code: codes.ResourceExhausted, retryAfter: 10 * time.Minute})
	_ = ratings.failed(t.Context(), &ratingFailure{code: codes.Unavailable})
	now = now.Add(9 * time.Minute)
	if _, err := ratings.takeTurn(t.Context()); grpcstatus.Code(err) != codes.ResourceExhausted {
		t.Errorf("err = %v", err)
	}
}

// Silo looks titles up while it scans, so a queue must not hold the scan up.
func TestAQueueHardlySlowsAScan(t *testing.T) {
	p := NewPublicRatings().pace
	for range 50 {
		if wait, _ := p.reserve(connectedAt); wait > time.Second {
			t.Fatalf("a lookup waits %v", wait)
		}
	}
}

func TestTheOtherMethodsGiveNothing(t *testing.T) {
	ratings := NewPublicRatings()
	ctx := t.Context()
	for name, call := range map[string]func() (proto.Message, error){
		"search": func() (proto.Message, error) {
			return ratings.Search(ctx, &pluginv1.SearchMetadataRequest{Query: "Matrix"})
		},
		"person":   func() (proto.Message, error) { return ratings.GetPersonDetail(ctx, nil) },
		"seasons":  func() (proto.Message, error) { return ratings.GetSeasons(ctx, nil) },
		"episodes": func() (proto.Message, error) { return ratings.GetEpisodes(ctx, nil) },
		"images":   func() (proto.Message, error) { return ratings.GetImages(ctx, nil) },
		"image":    func() (proto.Message, error) { return ratings.ResolveImageURL(ctx, nil) },
		"image URLs": func() (proto.Message, error) {
			return ratings.ResolveImageURLs(ctx, nil)
		},
	} {
		got, err := call()
		if data, _ := json.Marshal(got); err != nil || string(data) != "{}" {
			t.Errorf("%s: got %s, %v", name, data, err)
		}
	}
}
