package provider

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

func TestUnreadableTitlesDoNotStopTheRest(t *testing.T) {
	for _, status := range []int{400, 500, 502} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.shows = []*fakeShow{seenShow(1, 1, 1), seenShow(2, 1, 1)}
			fake.watchedMovies = []fakeWatch{seenMovie(1)}
			fake.intercept = func(route string, values url.Values, _ int) *answer {
				isMovies := route == "GET /movies/member" && values.Get("summary") != "true"
				if isMovies || route == "GET /shows/episodes" && values.Get("id") == "1" {
					return &answer{status, "{}"}
				}
				return nil
			}
			server := newTestServer(fake.URL)
			items, last, _ := syncWatched(t, server, "", 50)
			if got := keys(items); !slices.Equal(got, []string{"bs:episode:2001"}) {
				t.Fatalf("items = %v", got)
			}
			if len(last.GetWarnings()) != 1 {
				t.Fatalf("warnings = %q", last.GetWarnings())
			}
			fake.intercept = nil
			items, _, _ = syncWatched(t, server, last.GetNextCursor(), 50)
			if got := keys(items); !slices.Equal(got, []string{"bs:episode:1001", "bs:movie:1"}) {
				t.Fatalf("next sync = %v, want what was left out", got)
			}
		})
	}
}

func TestImportFaults(t *testing.T) {
	always := func(wanted string, reply *answer) func(string, url.Values, int) *answer {
		return func(route string, _ url.Values, _ int) *answer {
			if wanted == "" || route == wanted {
				return reply
			}
			return nil
		}
	}
	for name, test := range map[string]struct {
		intercept func(string, url.Values, int) *answer
		want      pluginv1.WatchSyncFaultCode
	}{
		"outage":          {always("", &answer{503, ""}), pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY},
		"refused token":   {always("GET /members/infos", apiError("2001")), pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL},
		"shows unlisted":  {always("GET /shows/member", &answer{500, ""}), pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY},
		"movies unlisted": {always("GET /movies/member", &answer{500, ""}), pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY},
		"slow down":       {always("GET /shows/episodes", &answer{429, ""}), pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_RATE_LIMITED},
		"outage while reading": {func(route string, _ url.Values, n int) *answer {
			if route == "GET /shows/episodes" || route == "GET /members/infos" && n > 1 {
				return &answer{503, ""}
			}
			return nil
		}, pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.shows = []*fakeShow{seenShow(1, 1, 1)}
			fake.intercept = test.intercept
			response := listState(newTestServer(fake.URL), "", "", 50)
			if response.GetFault().GetCode() != test.want || response.GetNextCursor() != "" || len(response.GetItems()) != 0 {
				t.Fatalf("response = %v", response)
			}
			if strings.Contains(response.String(), testToken) {
				t.Fatal("the fault shows the token")
			}
		})
	}
}

// With a refused token BetaSeries says that nothing is watched, so each page
// checks it.
func TestTokenRefusedBetweenPages(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 2, 2)}
	server := newTestServer(fake.URL)
	first := listState(server, "", "", 1)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /members/infos" {
			return apiError("2001")
		}
		return nil
	}
	second := listState(server, "", first.GetNextPageToken(), 1)
	if second.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL {
		t.Fatalf("response = %v", second)
	}
}

func TestShowFailingHalfwayDoesNotShortenTheNext(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 4, 4), seenShow(2, 3, 3)}
	fake.intercept = func(route string, values url.Values, n int) *answer {
		if route == "GET /shows/episodes" && values.Get("id") == "1" && n > 1 {
			return &answer{500, "{}"}
		}
		return nil
	}
	items, _, _ := syncWatched(t, newTestServer(fake.URL), "", 2)
	if got := keys(items); !slices.Equal(got, []string{"bs:episode:1001", "bs:episode:1002", "bs:episode:2001", "bs:episode:2002", "bs:episode:2003"}) {
		t.Fatalf("items = %v", got)
	}
}

// BetaSeries is written in PHP, where numbers can be text and empty objects can
// be lists.
func TestUnusualFormatsAreAccepted(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 1, 1)}
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route != "GET /shows/episodes" {
			return nil
		}
		return &answer{200, `{"episodes":[
			{"id":"11","thetvdb_id":"","season":"1","episode":"2","user":{"seen":true,"seen_date":"2026-01-02 21:00:00","rewatch":[]}},
			{"id":12,"thetvdb_id":null,"season":1,"episode":3,"user":{"seen":true,"seen_date":"2026-01-02 21:00:00","rewatch":{"total":"1","dates":{}}}}],"errors":[]}`}
	}
	items, _, _ := syncWatched(t, newTestServer(fake.URL), "", 50)
	if got := keys(items); !slices.Equal(got, []string{"bs:episode:11", "bs:episode:12"}) {
		t.Fatalf("items = %v", got)
	}
	if _, has := items[0].GetMedia().GetExternalIds()["tvdb"]; has || items[0].GetMedia().GetEpisodeNumber() != 2 || items[1].GetWatched().GetPlayCount() != 2 {
		t.Fatalf("items = %v", items)
	}
}

// BetaSeries then says that nothing is watched, which must not be remembered.
func TestTokenRefusedDuringTheLastPage(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 1, 1), seenShow(2, 1, 1)}
	fake.intercept = func(route string, values url.Values, _ int) *answer {
		fake.refused = fake.refused || route == "GET /shows/display" && values.Get("id") == "2"
		return nil
	}
	response := listState(newTestServer(fake.URL), "", "", 50)
	if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL || response.GetNextCursor() != "" {
		t.Fatalf("response = %v", response)
	}
}

// Silo forgets every page of a sync that fails, so a large account would start
// over each time.
func TestInterruptedSyncKeepsWhatItRead(t *testing.T) {
	failing := func(status int) func(*fakeBetaSeries, *Server) {
		return func(fake *fakeBetaSeries, _ *Server) {
			fake.intercept = func(string, url.Values, int) *answer { return &answer{status, ""} }
		}
	}
	for name, interrupt := range map[string]func(*fakeBetaSeries, *Server){
		"slow down": failing(429),
		"outage":    failing(503),
		"too long": func(_ *fakeBetaSeries, server *Server) {
			server.now = func() time.Time { return connectedAt.Add(readBudget) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.shows = []*fakeShow{seenShow(1, 1, 1), seenShow(2, 3, 3), seenShow(3, 1, 1), seenShow(4, 1, 1)}
			fake.watchedMovies = []fakeWatch{seenMovie(1)}
			server := newTestServer(fake.URL)
			first := listState(server, "", "", 2) // ends within show 2
			interrupt(fake, server)
			last := listState(server, "", first.GetNextPageToken(), 1)
			if last.GetFault() != nil || last.GetNextCursor() == "" || len(last.GetWarnings()) != 1 {
				t.Fatalf("interrupted page = %v", last)
			}
			fake.intercept = nil
			items, _, _ := syncWatched(t, server, last.GetNextCursor(), 50)
			want := []string{"bs:episode:2001", "bs:episode:2002", "bs:episode:2003", "bs:episode:3001", "bs:episode:4001", "bs:movie:1"}
			if got := keys(items); !slices.Equal(got, want) {
				t.Fatalf("next sync = %v, want the rest", got)
			}
		})
	}
}

func TestInterruptedBeforeAnyShowIsAFault(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 3, 3)}
	server := newTestServer(fake.URL)
	first := listState(server, "", "", 1)
	fake.intercept = func(string, url.Values, int) *answer { return &answer{429, ""} }
	second := listState(server, "", first.GetNextPageToken(), 1)
	if second.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_RATE_LIMITED {
		t.Fatalf("response = %v, want Silo to know it must wait", second)
	}
}

func TestOneOddTitleDoesNotHideTheOthers(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route != "GET /movies/member" {
			return nil
		}
		return &answer{200, `{"movies":[
			{"id":1,"title":"No user","user":[]},
			{"id":2,"title":7,"imdb_id":false,"tmdb_id":20,"user":{"date":"2026-01-02 21:00:00"}},
			{"id":3,"title":"Fine","imdb_id":"tt3","user":{"date":"2026-01-02 21:00:00"}}],"errors":[]}`}
	}
	items, last, _ := syncWatched(t, newTestServer(fake.URL), "", 50)
	if got := keys(items); !slices.Equal(got, []string{"bs:movie:2", "bs:movie:3"}) || items[0].GetMedia().GetExternalIds()["tmdb"] != "20" {
		t.Fatalf("items = %v", items)
	}
	if len(last.GetWarnings()) != 1 {
		t.Fatalf("warnings = %q, want the movie without a date", last.GetWarnings())
	}
}

// An error instead of the episodes does not mean that none was watched.
func TestShowWithAnErrorIsReadAgain(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 1, 1), seenShow(2, 1, 1)}
	fake.intercept = func(route string, values url.Values, _ int) *answer {
		if route == "GET /shows/episodes" && values.Get("id") == "1" {
			return &answer{200, `{"episodes":[],"errors":[{"code":0}]}`}
		}
		return nil
	}
	server := newTestServer(fake.URL)
	items, last, _ := syncWatched(t, server, "", 50)
	if got := keys(items); !slices.Equal(got, []string{"bs:episode:2001"}) || len(last.GetWarnings()) != 1 {
		t.Fatalf("items = %v, warnings = %q", got, last.GetWarnings())
	}
	fake.intercept = nil
	items, _, _ = syncWatched(t, server, last.GetNextCursor(), 50)
	if got := keys(items); !slices.Equal(got, []string{"bs:episode:1001"}) {
		t.Fatalf("next sync = %v, want the show that failed", got)
	}
}

func TestAnswerWithoutAListIsAFailure(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/member" {
			return &answer{200, `{"shows":"none","errors":[]}`}
		}
		return nil
	}
	if response := listState(newTestServer(fake.URL), "", "", 50); response.GetFault() == nil {
		t.Fatalf("response = %v", response)
	}
}
