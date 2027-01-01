package provider

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const netflix, primeVideo = 1, 3

var (
	skipPlatforms = requestSettings("true", "true", "true")
	requestNone   = requestSettings("false", "false", "true")
	requestAll    = requestSettings("true", "true", "false")
)

func requestSettings(movies, shows, skip string) map[string]string {
	return map[string]string{settingRequestMovies: movies, settingRequestShows: shows, settingSkipPlatforms: skip}
}

// syncRequests reads the whole watchlist with these settings. It describes the
// items as "+key" when Silo may request the title, "~key" when it cannot because
// the TMDB ID is missing, and "-key" when the title is removed.
func syncRequests(t *testing.T, server *Server, settings map[string]string, cursor string, size int32) ([]string, string) {
	t.Helper()
	authenticated := authContext()
	authenticated.ConnectionSettings = settings
	found, token := []string{}, ""
	for {
		response, err := server.ListRemoteState(t.Context(), &pluginv1.WatchSyncListRemoteStateRequest{
			Context: authenticated, Cursor: cursor, PageToken: token, PageSize: size,
			StateKinds: []pluginv1.WatchSyncRemoteStateKind{watchlistKind},
		})
		if err != nil || response.GetFault() != nil {
			t.Fatalf("response = %v, err = %v", response, err)
		}
		for _, item := range response.GetItems() {
			sign := "+"
			if ids := item.GetMedia().GetExternalIds(); item.GetWatchlist().GetRemoved() {
				sign = "-"
			} else if ids["tmdb"] == "" {
				if sign = "~"; ids["imdb"] == "" {
					t.Errorf("%s cannot be found in the library", item.GetProviderItemKey())
				}
			}
			found = append(found, sign+ourKey(item.GetProviderItemKey()))
		}
		if token = response.GetNextPageToken(); token == "" {
			slices.Sort(found)
			return found, response.GetNextCursor()
		}
	}
}

func wantRequests(t *testing.T, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// svod lists platforms as BetaSeries does for a movie.
func svod(ids ...int) []any {
	offers := []any{}
	for _, id := range ids {
		offers = append(offers, map[string]any{"id": id, "name": "Platform", "day": nil})
	}
	return offers
}

// addTitles adds the shows 11 to 14 and the movies 11 and 12. The show 11 and the
// movie 11 are on Netflix.
func addTitles(fake *fakeBetaSeries) {
	for id, platforms := range map[int]any{
		11: map[string]any{"svods": svod(primeVideo, netflix), "svod": map[string]any{"id": primeVideo}},
		12: map[string]any{"svods": svod(primeVideo)},
		13: nil,
		14: []any{}, // PHP's empty object
	} {
		show := seenShow(id, 0, 1)
		show.added, show.platforms = addedDate, platforms
		fake.shows = append(fake.shows, show)
	}
	for id, platforms := range map[int]any{11: svod(netflix), 12: svod(primeVideo)} {
		movie := seenMovie(id)
		movie.date, movie.platforms = addedDate, platforms
		fake.toWatch = append(fake.toWatch, movie)
	}
}

func TestTitlesOnMyPlatformsAreNotRequested(t *testing.T) {
	fake, server := newWatchlist(t, 1, 1)
	fake.subscribed = []int{netflix}
	_, cursor := syncRequests(t, server, skipPlatforms, "", 50)
	addTitles(fake)
	got, cursor := syncRequests(t, server, skipPlatforms, cursor, 2)
	wantRequests(t, got, "~bs:show:11", "+bs:show:12", "+bs:show:13", "+bs:show:14", "~bs:movie:11", "+bs:movie:12")

	// Silo would put back what the profile removed if it were given again.
	got, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got)

	fake.show("11").platforms = nil // it left Netflix
	got, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got, "+bs:show:11")
	got, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got)

	fake.subscribed = nil // no longer subscribed
	got, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got, "+bs:movie:11")
	got, _ = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got)
}

// Silo never requests what the first sync gives, so nothing has to be held back.
func TestFirstSyncGivesEverything(t *testing.T) {
	for _, settings := range []map[string]string{skipPlatforms, requestNone, requestAll} {
		fake, server := newWatchlist(t, 0, 0)
		fake.subscribed = []int{netflix}
		addTitles(fake)
		got, cursor := syncRequests(t, server, settings, "", 50)
		wantRequests(t, got, "+bs:show:11", "+bs:show:12", "+bs:show:13", "+bs:show:14", "+bs:movie:11", "+bs:movie:12")
		got, _ = syncRequests(t, server, settings, cursor, 50)
		wantRequests(t, got)
	}
}

func TestPlatformsDoNotMatterByDefault(t *testing.T) {
	for _, settings := range []map[string]string{nil, requestAll} {
		fake, server := newWatchlist(t, 1, 0)
		fake.subscribed = []int{netflix}
		_, cursor := syncRequests(t, server, settings, "", 50)
		addTitles(fake)
		got, _ := syncRequests(t, server, settings, cursor, 50)
		wantRequests(t, got, "+bs:show:11", "+bs:show:12", "+bs:show:13", "+bs:show:14", "+bs:movie:11", "+bs:movie:12")
		if n := len(fake.received("GET /platforms/services")); n != 0 {
			t.Errorf("read the platforms %d times", n)
		}
	}
}

func TestRequestsCanBeTurnedOff(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	_, cursor := syncRequests(t, server, requestNone, "", 50)
	addTitles(fake)
	got, cursor := syncRequests(t, server, requestNone, cursor, 50)
	wantRequests(t, got, "~bs:show:11", "~bs:show:12", "~bs:show:13", "~bs:show:14", "~bs:movie:11", "~bs:movie:12")

	// Turning it on must not request everything added meanwhile.
	got, cursor = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got)
	fake.shows = fake.shows[1:]
	got, _ = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "-bs:show:1")
}

func TestMoviesAndShowsAreRequestedApart(t *testing.T) {
	for name, test := range map[string]struct {
		settings map[string]string
		want     []string
	}{
		"movies only":                {requestSettings("true", "false", "false"), []string{"~bs:show:11", "~bs:show:12", "~bs:show:13", "~bs:show:14", "+bs:movie:11", "+bs:movie:12"}},
		"shows only":                 {requestSettings("false", "true", "false"), []string{"+bs:show:11", "+bs:show:12", "+bs:show:13", "+bs:show:14", "~bs:movie:11", "~bs:movie:12"}},
		"movies not on my platforms": {requestSettings("true", "false", "true"), []string{"~bs:show:11", "~bs:show:12", "~bs:show:13", "~bs:show:14", "~bs:movie:11", "+bs:movie:12"}},
		"shows not on my platforms":  {requestSettings("false", "true", "true"), []string{"~bs:show:11", "+bs:show:12", "+bs:show:13", "+bs:show:14", "~bs:movie:11", "~bs:movie:12"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newWatchlist(t, 1, 1)
			fake.subscribed = []int{netflix}
			_, cursor := syncRequests(t, server, test.settings, "", 50)
			addTitles(fake)
			got, cursor := syncRequests(t, server, test.settings, cursor, 2)
			wantRequests(t, got, test.want...)
			got, _ = syncRequests(t, server, test.settings, cursor, 50)
			wantRequests(t, got)
		})
	}
}

// A title waiting for its platform must not be given again while its kind is off.
func TestWaitingTitlesFollowTheSettingOfTheirKind(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	fake.subscribed = []int{netflix}
	_, cursor := syncRequests(t, server, skipPlatforms, "", 50)
	addTitles(fake)
	_, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	got, cursor := syncRequests(t, server, requestSettings("true", "false", "false"), cursor, 50)
	wantRequests(t, got, "+bs:movie:11")
	got, _ = syncRequests(t, server, requestSettings("false", "true", "false"), cursor, 50)
	wantRequests(t, got, "+bs:show:11")
}

func TestPlatformsAreNotReadWhenNothingIsRequested(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	_, cursor := syncRequests(t, server, requestNone, "", 50)
	addTitles(fake)
	syncRequests(t, server, requestNone, cursor, 50)
	if n := len(fake.received("GET /platforms/services")); n != 0 {
		t.Errorf("read the platforms %d times", n)
	}
}

func TestWaitingTitlesFollowTheSettings(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	fake.subscribed = []int{netflix}
	_, cursor := syncRequests(t, server, skipPlatforms, "", 50)
	addTitles(fake)
	_, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)

	fake.show("11").added = "2026-08-01 10:00:00" // removed and added again
	got, cursor := syncRequests(t, server, requestNone, cursor, 50)
	wantRequests(t, got)
	got, cursor = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "+bs:show:11", "+bs:movie:11")

	fake.show("11").archived = true
	got, _ = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "-bs:show:11")
}

func TestARemovedTitleNoLongerWaits(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	fake.subscribed = []int{netflix}
	_, cursor := syncRequests(t, server, skipPlatforms, "", 50)
	addTitles(fake)
	_, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	fake.show("11").archived = true
	got, cursor := syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got, "-bs:show:11")
	fake.show("11").archived = false
	got, _ = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got, "~bs:show:11")
}

func TestAnUnreadableTitleKeepsWaiting(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	fake.subscribed = []int{netflix}
	_, cursor := syncRequests(t, server, skipPlatforms, "", 50)
	addTitles(fake)
	_, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/display" {
			return &answer{200, `{"shows":[],"errors":[{"code":4001}]}`}
		}
		return nil
	}
	got, cursor := syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got)
	fake.intercept = nil
	got, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got)
	fake.subscribed = nil
	got, _ = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got, "+bs:show:11", "+bs:movie:11")
}

func TestATitleMissingFromTheListKeepsWaiting(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	fake.subscribed = []int{netflix}
	_, cursor := syncRequests(t, server, skipPlatforms, "", 50)
	addTitles(fake)
	_, cursor = syncRequests(t, server, skipPlatforms, cursor, 50)
	all := fake.shows
	fake.shows, fake.hidden = nil, map[string]int{"shows": len(all)}
	got, cursor := syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got)
	fake.shows, fake.hidden, fake.subscribed = all, nil, nil
	got, _ = syncRequests(t, server, skipPlatforms, cursor, 50)
	wantRequests(t, got, "+bs:show:11", "+bs:movie:11")
}

// Silo requests nothing of its first import, then everything new. So a first sync
// that reads nothing must fail, or the next one would request the whole account.
func TestAFailedFirstSyncIsNotAFirstSync(t *testing.T) {
	for route, reply := range map[string]*answer{
		"GET /shows/member":  {200, `{}`},
		"GET /movies/member": {200, `{}`},
		"GET /shows/display": {500, `{}`},
		"GET /movies/movie":  {500, `{}`},
	} {
		fake, server := newWatchlist(t, 2, 2)
		fake.intercept = func(called string, _ url.Values, _ int) *answer {
			if called == route {
				return reply
			}
			return nil
		}
		response := listKind(server, watchlistKind, "", "", 50)
		if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY || response.GetNextCursor() != "" {
			t.Errorf("%s: response = %v", route, response)
		}
	}
}

func TestATitleTheFirstSyncCouldNotReadIsNotRequested(t *testing.T) {
	fake, server := newWatchlist(t, 3, 0)
	fake.intercept = func(route string, values url.Values, _ int) *answer {
		if route == "GET /shows/display" && slices.Contains(strings.Split(values.Get("id"), ","), "2") {
			return &answer{500, "{}"}
		}
		return nil
	}
	got, cursor := syncRequests(t, server, requestAll, "", 50)
	wantRequests(t, got, "+bs:show:1", "+bs:show:3")
	got, cursor = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got) // still unreadable
	fake.intercept = nil
	got, cursor = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "~bs:show:2")
	fake.shows[1].added = "2026-08-01 10:00:00" // removed and added again
	got, _ = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "+bs:show:2")
}

func TestATitleOfTheBacklogIsNewOnceAddedAgain(t *testing.T) {
	fake, server := newWatchlist(t, 3, 0)
	fake.intercept = func(route string, values url.Values, _ int) *answer {
		if route == "GET /shows/display" && slices.Contains(strings.Split(values.Get("id"), ","), "2") {
			return &answer{500, "{}"}
		}
		return nil
	}
	_, cursor := syncRequests(t, server, requestAll, "", 50)
	fake.intercept, fake.shows[1].archived = nil, true
	got, cursor := syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "-bs:show:2")
	fake.shows[1].archived = false
	got, _ = syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "+bs:show:2")
}

// After the first sync, unreadable titles must not hold back the rest.
func TestALaterSyncGoesOnWithoutTheUnreadableTitles(t *testing.T) {
	fake, server := newWatchlist(t, 1, 0)
	_, cursor := syncRequests(t, server, requestAll, "", 50)
	addTitles(fake)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/display" {
			return &answer{500, "{}"}
		}
		return nil
	}
	got, _ := syncRequests(t, server, requestAll, cursor, 50)
	wantRequests(t, got, "+bs:movie:11", "+bs:movie:12")
}

// Silo keeps the date of its first import when the account changes.
func TestTheAccountOfAnotherMemberIsNotRequested(t *testing.T) {
	for _, settings := range []map[string]string{requestAll, skipPlatforms, requestNone} {
		fake, server := newWatchlist(t, 1, 0)
		_, cursor := syncRequests(t, server, settings, "", 50)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			if route == "GET /members/infos" {
				return success("member", map[string]any{"id": 5, "login": "Other"})
			}
			return nil
		}
		addTitles(fake)
		got, cursor := syncRequests(t, server, settings, cursor, 50)
		wantRequests(t, got, "~bs:show:1", "~bs:show:11", "~bs:show:12", "~bs:show:13", "~bs:show:14", "~bs:movie:11", "~bs:movie:12")
		got, _ = syncRequests(t, server, settings, cursor, 50)
		wantRequests(t, got)
	}
}

func TestOddPlatformsDoNotHideTheOthers(t *testing.T) {
	var title offers
	if err := json.Unmarshal([]byte(`{"svods": [{"id": "x"}, {"id": 3, "day": false}, {"id": 1}], "svod": {"id": 9}, "vod": 4}`), &title); err != nil {
		t.Fatal(err)
	}
	if !title.isOnAny([]int{netflix}, time.Now()) || !title.isOnAny([]int{primeVideo}, time.Now()) {
		t.Fatalf("read %v", title)
	}
}

// Without the subscriptions, everything would be requested.
func TestNothingIsGivenWithoutTheSubscriptions(t *testing.T) {
	for name, intercept := range map[string]func(*fakeBetaSeries) *answer{
		"failing call":  func(*fakeBetaSeries) *answer { return &answer{503, ""} },
		"no list":       func(*fakeBetaSeries) *answer { return &answer{200, `{}`} },
		"refused token": func(fake *fakeBetaSeries) *answer { fake.refused = true; return nil },
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newWatchlist(t, 1, 0)
			fake.subscribed = []int{netflix}
			_, cursor := syncRequests(t, server, skipPlatforms, "", 50)
			addTitles(fake)
			fake.intercept = func(route string, _ url.Values, _ int) *answer {
				if route == "GET /platforms/services" {
					return intercept(fake)
				}
				return nil
			}
			authenticated := authContext()
			authenticated.ConnectionSettings = skipPlatforms
			response, err := server.ListRemoteState(t.Context(), &pluginv1.WatchSyncListRemoteStateRequest{
				Context: authenticated, Cursor: cursor, PageSize: 50, StateKinds: []pluginv1.WatchSyncRemoteStateKind{watchlistKind},
			})
			if err != nil || response.GetFault() == nil || len(response.GetItems()) != 0 {
				t.Fatalf("response = %v, err = %v", response, err)
			}
		})
	}
}

func TestAPlatformCountsFromItsFirstDay(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for day, want := range map[string]bool{"": true, "2026-07-31": true, "2026-08-01": true, "2026-08-02": false} {
		title := offers{{ID: netflix, Day: day}}
		if got := title.isOnAny([]int{primeVideo, netflix}, now); got != want {
			t.Errorf("from %q: %v, want %v", day, got, want)
		}
	}
}
