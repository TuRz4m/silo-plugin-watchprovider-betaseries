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

const addedDate = "2026-07-01 21:00:00"

// newWatchlist returns an account with the shows 1 to shows and the movies 1 to
// movies to watch.
func newWatchlist(t *testing.T, shows, movies int) (*fakeBetaSeries, *Server) {
	t.Helper()
	fake := newFakeBetaSeries(t)
	for id := 1; id <= shows; id++ {
		show := seenShow(id, 0, 3)
		show.added = addedDate
		fake.shows = append(fake.shows, show)
	}
	for id := 1; id <= movies; id++ {
		movie := seenMovie(id)
		movie.date = addedDate
		fake.toWatch = append(fake.toWatch, movie)
	}
	return fake, newTestServer(fake.URL)
}

// changes describes items as "+key" for an added title and "-key" for a removed one.
func changes(items []*pluginv1.WatchSyncRemoteState) []string {
	found := []string{}
	for _, item := range items {
		sign := "+"
		if item.GetWatchlist().GetRemoved() {
			sign = "-"
		}
		found = append(found, sign+ourKey(item.GetProviderItemKey()))
	}
	slices.Sort(found)
	return found
}

// ourKey names a title of the fake account by its BetaSeries ID.
func ourKey(key string) string {
	id, _ := strconv.Atoi(strings.TrimPrefix(key, "imdb:tt"))
	switch {
	case id > 6000:
		return movieKey + strconv.Itoa(id-6000)
	case id > 3000:
		return showKey + strconv.Itoa(id-3000)
	default:
		return key
	}
}

func wantChanges(t *testing.T, items []*pluginv1.WatchSyncRemoteState, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := changes(items); !slices.Equal(got, want) {
		t.Fatalf("changes = %v, want %v", got, want)
	}
}

func TestFirstSyncImportsTheWholeWatchlist(t *testing.T) {
	fake, server := newWatchlist(t, 2, 1)
	fake.shows[1].archived = true
	fake.watchedMovies = []fakeWatch{seenMovie(8)}
	items, _, _ := syncKind(t, server, watchlistKind, "", 50)
	wantChanges(t, items, "+bs:show:1", "+bs:movie:1")
	slices.SortFunc(items, func(a, b *pluginv1.WatchSyncRemoteState) int {
		return strings.Compare(a.GetProviderItemKey(), b.GetProviderItemKey())
	})
	show, movie := items[0].GetMedia(), items[1].GetMedia()
	if movie.GetMediaType() != pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE || movie.GetTitle() != "Movie 1" || movie.GetYear() != 1998 ||
		movie.GetExternalIds()["tmdb"] != "5001" || movie.GetExternalIds()["imdb"] != "tt6001" {
		t.Errorf("movie = %v", movie)
	}
	if show.GetMediaType() != pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES || show.GetTitle() != "Show 1" || show.GetYear() != 2005 ||
		show.GetExternalIds()["tvdb"] != "1001" || show.GetExternalIds()["tmdb"] != "2001" || show.GetExternalIds()["imdb"] != "tt3001" {
		t.Errorf("show = %v", show)
	}
	for _, item := range items {
		if got := item.GetWatchlist().GetListedAt().AsTime(); !got.Equal(time.Date(2026, 7, 1, 19, 0, 0, 0, time.UTC)) {
			t.Errorf("%s added at %v", item.GetProviderItemKey(), got)
		}
	}
}

// Silo puts back every title it is given, so a title removed there must not be
// given again.
func TestLaterSyncGivesOnlyTheChanges(t *testing.T) {
	fake, server := newWatchlist(t, 2, 2)
	cursor := ""
	next := func(want ...string) {
		t.Helper()
		items, last, _ := syncKind(t, server, watchlistKind, cursor, 50)
		cursor = last.GetNextCursor()
		wantChanges(t, items, want...)
	}
	next("+bs:show:1", "+bs:show:2", "+bs:movie:1", "+bs:movie:2")
	next()

	fake.shows[0].episodes[0].seen = true
	next() // watching a show does not add it again

	fake.toWatch = fake.toWatch[1:] // movie 1 is now watched
	fake.shows[1].archived = true
	next("-bs:movie:1", "-bs:show:2")
	next()

	fake.shows[1].archived = false
	fake.toWatch = append(fake.toWatch, fakeWatch{id: 3, title: "Movie 3", date: addedDate})
	next("+bs:show:2", "+bs:movie:3")

	fake.shows[0].added = "2026-08-01 10:00:00" // removed and added again
	next("+bs:show:1")
}

func TestLongWatchlistIsSplitIntoPages(t *testing.T) {
	fake, server := newWatchlist(t, 230, 30)
	items, last, pages := syncKind(t, server, watchlistKind, "", 50)
	if got := slices.Compact(changes(items)); len(got) != 260 || pages != 6 {
		t.Fatalf("%d titles in %d pages, want 260 in 6", len(got), pages)
	}
	fake.shows, fake.toWatch = nil, nil
	items, _, _ = syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
	if got := slices.Compact(changes(items)); len(got) != 260 || !strings.HasPrefix(got[259], "-") {
		t.Fatalf("%d removals, want 260", len(got))
	}
}

// With a refused token, BetaSeries lists no movie.
func TestRefusedTokenRemovesNothing(t *testing.T) {
	fake, server := newWatchlist(t, 0, 2)
	_, last, _ := syncKind(t, server, watchlistKind, "", 50)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/member" {
			defer func() { fake.refused = true }() // right after the first check
			return &answer{200, `{"shows":[],"total":0,"errors":[]}`}
		}
		return nil
	}
	response := listKind(server, watchlistKind, last.GetNextCursor(), "", 50)
	if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL || len(response.GetItems()) != 0 {
		t.Fatalf("response = %v", response)
	}
}

func TestIncompleteListRemovesNothing(t *testing.T) {
	for _, list := range []string{"shows", "movies"} {
		t.Run(list, func(t *testing.T) {
			fake, server := newWatchlist(t, 1, 1)
			_, last, _ := syncKind(t, server, watchlistKind, "", 50)
			fake.shows[0] = seenShow(2, 0, 1)
			fake.toWatch, fake.hidden = nil, map[string]int{list: 1}
			items, last, _ := syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items, "+bs:show:2")
			fake.hidden = nil
			items, _, _ = syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items, "-bs:show:1", "-bs:movie:1")
		})
	}
}

// A title that leaves the account between two pages moves another one to the page
// already read. That one is missing from the list, but is still followed.
func TestListThatChangesWhileItIsReadRemovesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		shows, movies int
		route         string
		leave         func(*fakeBetaSeries)
		want          string
	}{
		"shows":  {showsPerCall + 2, 0, "GET /shows/member", func(fake *fakeBetaSeries) { fake.shows = fake.shows[1:] }, "-bs:show:1"},
		"movies": {0, moviesPerCall + 2, "GET /movies/member", func(fake *fakeBetaSeries) { fake.toWatch = fake.toWatch[1:] }, "-bs:movie:1"},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newWatchlist(t, c.shows, c.movies)
			_, last, _ := syncKind(t, server, watchlistKind, "", 50)
			hasLeft := false
			fake.intercept = func(route string, values url.Values, _ int) *answer {
				isSecondPage := values.Get("offset")+values.Get("start") != "0"
				if route == c.route && isSecondPage && !hasLeft {
					hasLeft = true
					c.leave(fake)
				}
				return nil
			}
			items, last, _ := syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items)
			items, _, _ = syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items, c.want)
		})
	}
}

func TestListWithAnErrorRemovesNothing(t *testing.T) {
	for route, body := range map[string]string{
		"GET /shows/member":  `{"shows":[],"total":0,"errors":[{"code":0}]}`,
		"GET /movies/member": `{"movies":[],"total":0,"errors":[{"code":0}]}`,
	} {
		t.Run(route, func(t *testing.T) {
			fake, server := newWatchlist(t, 2, 2)
			_, last, _ := syncKind(t, server, watchlistKind, "", 50)
			fake.intercept = func(asked string, _ url.Values, _ int) *answer {
				if asked == route {
					return &answer{200, body}
				}
				return nil
			}
			items, last, _ := syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items)
			fake.intercept = nil
			items, _, _ = syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items) // nothing is new either, so nothing is requested
		})
	}
}

func TestUnknownTitleDoesNotHideTheOthers(t *testing.T) {
	fake, server := newWatchlist(t, 2, 0)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/display" { // show 1 is gone
			return &answer{200, `{"shows":[{"id":2,"title":"Show 2"}],"errors":[{"code":4001},{"code":4001}]}`}
		}
		return nil
	}
	items, _, _ := syncKind(t, server, watchlistKind, "", 50)
	wantChanges(t, items, "+bs:show:2")
}

func TestUnreadableWatchlistTitlesAreTriedAgain(t *testing.T) {
	for name, intercept := range map[string]func(string, url.Values, int) *answer{
		"unknown title": func(route string, values url.Values, _ int) *answer {
			if route == "GET /shows/display" {
				return &answer{200, `{"shows":[],"errors":[{"code":4001}]}`}
			}
			return nil
		},
		"failing call": func(route string, _ url.Values, _ int) *answer {
			if route == "GET /shows/display" {
				return &answer{500, "{}"}
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newWatchlist(t, 1, 1)
			fake.intercept = intercept
			items, last, _ := syncKind(t, server, watchlistKind, "", 50)
			wantChanges(t, items, "+bs:movie:1")
			if len(last.GetWarnings()) != 1 {
				t.Fatalf("warnings = %q", last.GetWarnings())
			}
			fake.intercept = nil
			items, _, _ = syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items, "+bs:show:1")
		})
	}
}

func TestWatchlistFaults(t *testing.T) {
	for _, route := range []string{"GET /members/infos", "GET /shows/member", "GET /movies/member", "GET /movies/movie"} {
		fake, server := newWatchlist(t, 1, 1)
		fake.intercept = func(called string, _ url.Values, _ int) *answer {
			if called == route {
				return &answer{429, ""}
			}
			return nil
		}
		response := listKind(server, watchlistKind, "", "", 50)
		if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_RATE_LIMITED || response.GetNextCursor() != "" {
			t.Errorf("%s: response = %v", route, response)
		}
	}
	_, server := newWatchlist(t, 1, 1)
	if code := listKind(server, watchlistKind, "", "not ours", 50).GetFault().GetCode(); code != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST {
		t.Errorf("bad page token = %v", code)
	}
}

func TestAnotherMemberStartsOver(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	_, last, _ := syncKind(t, server, watchlistKind, "", 50)
	fake.shows[0].id = 2
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /members/infos" {
			return success("member", map[string]any{"id": 5, "login": "Other"})
		}
		return nil
	}
	items, _, _ := syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
	wantChanges(t, items, "+bs:show:2")
}

// The requests for missing titles are made in this order, until the quota is used.
func TestOldestTitlesComeFirst(t *testing.T) {
	fake, server := newWatchlist(t, 2, 1)
	fake.shows[0].added = "2026-07-03 10:00:00"
	fake.shows[1].added = "2026-07-01 10:00:00"
	fake.toWatch[0].date = "2026-07-02 10:00:00"
	items, _, _ := syncKind(t, server, watchlistKind, "", 50)
	if got := keys(items); !slices.Equal(got, []string{"imdb:tt3002", "imdb:tt6001", "imdb:tt3001"}) {
		t.Fatalf("items = %v", got)
	}
}

func TestLargePagesKeepCallsSmall(t *testing.T) {
	fake, server := newWatchlist(t, 120, 0)
	if items, _, _ := syncKind(t, server, watchlistKind, "", 1000); len(items) != 120 {
		t.Fatalf("%d items, want 120", len(items))
	}
	for _, request := range fake.received("GET /shows/display") {
		if n := len(strings.Split(request.values.Get("id"), ",")); n > 51 {
			t.Errorf("one call asks for %d titles", n)
		}
	}
}

func TestAnswerWithoutTitlesRemovesNothing(t *testing.T) {
	for _, route := range []string{"GET /shows/member", "GET /movies/member"} {
		for _, body := range []string{`{}`, `{"errors":[{"code":0}]}`, `{"errors":[{"code":4001}]}`} {
			fake, server := newWatchlist(t, 1, 1)
			_, last, _ := syncKind(t, server, watchlistKind, "", 50)
			fake.intercept = func(called string, _ url.Values, _ int) *answer {
				if called == route {
					return &answer{200, body}
				}
				return nil
			}
			items, last, _ := syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items)
			fake.intercept = nil
			items, _, _ = syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
			wantChanges(t, items)
		}
	}
}

func TestOneFailingTitleDoesNotHideItsGroup(t *testing.T) {
	fake, server := newWatchlist(t, 5, 0)
	fake.intercept = func(route string, values url.Values, _ int) *answer {
		if route == "GET /shows/display" && slices.Contains(strings.Split(values.Get("id"), ","), "3") {
			return &answer{500, "{}"}
		}
		return nil
	}
	items, last, _ := syncKind(t, server, watchlistKind, "", 50)
	wantChanges(t, items, "+bs:show:1", "+bs:show:2", "+bs:show:4", "+bs:show:5")
	fake.shows = slices.Delete(fake.shows, 2, 3)
	items, _, _ = syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
	wantChanges(t, items, "-bs:show:3") // Silo may have it from an earlier sync
}
