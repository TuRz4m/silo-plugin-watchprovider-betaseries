package provider

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	watchedKind   = pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_WATCHED
	watchlistKind = pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_WATCHLIST
	favoriteKind  = pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_FAVORITE
	droppedKind   = pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_DROPPED
)

// seenShow returns a show whose first episodes are watched.
func seenShow(id, seen, total int) *fakeShow {
	show := &fakeShow{id: id, title: "Show " + strconv.Itoa(id)}
	for n := 1; n <= total; n++ {
		episode := fakeWatch{id: id*1000 + n, tvdbID: id*10000 + n, season: 1, number: n, title: "Episode", seen: n <= seen}
		if episode.seen {
			episode.date = "2026-01-02 21:00:00"
		}
		show.episodes = append(show.episodes, episode)
	}
	return show
}

func seenMovie(id int) fakeWatch {
	return fakeWatch{id: id, title: "Movie " + strconv.Itoa(id), date: "2026-01-02 21:00:00"}
}

func listState(server *Server, cursor, pageToken string, size int32) *pluginv1.WatchSyncListRemoteStateResponse {
	return listKind(server, watchedKind, cursor, pageToken, size)
}

func listKind(server *Server, kind pluginv1.WatchSyncRemoteStateKind, cursor, pageToken string, size int32) *pluginv1.WatchSyncListRemoteStateResponse {
	return listKindAs(server, authContext(), kind, cursor, pageToken, size)
}

func listKindAs(server *Server, authenticated *pluginv1.WatchSyncAuthenticatedContext, kind pluginv1.WatchSyncRemoteStateKind, cursor, pageToken string, size int32) *pluginv1.WatchSyncListRemoteStateResponse {
	response, err := server.ListRemoteState(context.Background(), &pluginv1.WatchSyncListRemoteStateRequest{
		Context: authenticated, Cursor: cursor, PageToken: pageToken, PageSize: size,
		StateKinds: []pluginv1.WatchSyncRemoteStateKind{kind},
	})
	if err != nil {
		panic(err)
	}
	return response
}

func syncWatched(t *testing.T, server *Server, cursor string, size int32) (items []*pluginv1.WatchSyncRemoteState, last *pluginv1.WatchSyncListRemoteStateResponse, pages int) {
	t.Helper()
	return syncKind(t, server, watchedKind, cursor, size)
}

func syncKind(t *testing.T, server *Server, kind pluginv1.WatchSyncRemoteStateKind, cursor string, size int32) (items []*pluginv1.WatchSyncRemoteState, last *pluginv1.WatchSyncListRemoteStateResponse, pages int) {
	t.Helper()
	return syncKindAs(t, server, authContext(), kind, cursor, size)
}

// syncKindAs reads every page, as Silo does and with its rules.
func syncKindAs(t *testing.T, server *Server, authenticated *pluginv1.WatchSyncAuthenticatedContext, kind pluginv1.WatchSyncRemoteStateKind, cursor string, size int32) (items []*pluginv1.WatchSyncRemoteState, last *pluginv1.WatchSyncListRemoteStateResponse, pages int) {
	t.Helper()
	var tokens []string
	token := ""
	for {
		response := listKindAs(server, authenticated, kind, cursor, token, size)
		if response.GetFault() != nil {
			t.Fatalf("fault = %v", response.GetFault())
		}
		if len(response.GetItems()) > int(size) {
			t.Fatalf("%d items on a page of %d", len(response.GetItems()), size)
		}
		if response.GetCompleteSnapshot() && kind != favoriteKind && kind != droppedKind {
			t.Fatal("a title that is missing here must not count as removed")
		}
		items, pages, token = append(items, response.GetItems()...), pages+1, response.GetNextPageToken()
		if token == "" {
			if response.GetNextCursor() == "" {
				t.Fatal("no cursor on the last page")
			}
			return items, response, pages
		}
		if response.GetNextCursor() != "" || slices.Contains(tokens, token) {
			t.Fatal("cursor before the last page, or repeated page token")
		}
		tokens = append(tokens, token)
	}
}

func keys(items []*pluginv1.WatchSyncRemoteState) []string {
	var found []string
	for _, item := range items {
		found = append(found, item.GetProviderItemKey())
	}
	return found
}

func TestFirstSyncImportsEverythingWatched(t *testing.T) {
	fake := newFakeBetaSeries(t)
	show := seenShow(7, 2, 3)
	show.episodes[0].date = "2026-07-01 21:00:00" // summer time
	show.episodes[1].rewatches = []string{"2026-03-01 20:00:00", "2026-02-01 20:00:00"}
	fake.shows = []*fakeShow{show}
	fake.watchedMovies = []fakeWatch{seenMovie(9)}

	items, _, _ := syncWatched(t, newTestServer(fake.URL), "", 50)

	if got := keys(items); !slices.Equal(got, []string{"bs:episode:7001", "bs:episode:7002", "bs:movie:9"}) {
		t.Fatalf("items = %v", got)
	}
	first, second, movie := items[0], items[1], items[2]
	media := first.GetMedia()
	if media.GetMediaType() != pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE || media.GetExternalIds()["tvdb"] != "70001" ||
		media.GetSeasonNumber() != 1 || media.GetEpisodeNumber() != 1 || media.GetSeriesTitle() != "Show 7" || media.GetSeriesYear() != 2005 ||
		media.GetSeriesExternalIds()["tvdb"] != "1007" || media.GetSeriesExternalIds()["tmdb"] != "2007" || media.GetSeriesExternalIds()["imdb"] != "tt3007" {
		t.Errorf("episode = %v", media)
	}
	if got := first.GetWatched().GetLastWatchedAt().AsTime(); !got.Equal(time.Date(2026, 7, 1, 19, 0, 0, 0, time.UTC)) || first.GetWatched().GetPlayCount() != 1 {
		t.Errorf("watched = %v, %d plays", got, first.GetWatched().GetPlayCount())
	}
	if got := second.GetWatched().GetLastWatchedAt().AsTime(); !got.Equal(time.Date(2026, 3, 1, 19, 0, 0, 0, time.UTC)) || second.GetWatched().GetPlayCount() != 3 {
		t.Errorf("rewatched = %v, %d plays", got, second.GetWatched().GetPlayCount())
	}
	media = movie.GetMedia()
	if media.GetMediaType() != pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE || media.GetTitle() != "Movie 9" || media.GetYear() != 1998 ||
		media.GetExternalIds()["tmdb"] != "5009" || media.GetExternalIds()["imdb"] != "tt6009" {
		t.Errorf("movie = %v", media)
	}
	if got := movie.GetWatched().GetLastWatchedAt().AsTime(); !got.Equal(time.Date(2026, 1, 2, 20, 0, 0, 0, time.UTC)) {
		t.Errorf("movie watched = %v", got)
	}
}

func TestLongListsAreSplitIntoPages(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 7, 12), seenShow(2, 3, 3), seenShow(3, 1, 1)}
	for id := 1; id <= 8; id++ {
		fake.watchedMovies = append(fake.watchedMovies, seenMovie(id))
	}
	items, _, pages := syncWatched(t, newTestServer(fake.URL), "", 3)
	got := keys(items)
	slices.Sort(got)
	if len(got) != 19 || len(slices.Compact(got)) != 19 {
		t.Fatalf("%d items, want 19 different ones: %v", len(items), keys(items))
	}
	if pages != 7 {
		t.Errorf("%d pages, want 7 full ones", pages)
	}
}

func TestLargeAccountsAreListedCompletely(t *testing.T) {
	fake := newFakeBetaSeries(t)
	for id := 1; id <= 450; id++ {
		fake.shows = append(fake.shows, seenShow(id, 0, 1))
	}
	fake.shows[449] = seenShow(450, 1, 1)
	for id := 1; id <= 1001; id++ {
		fake.watchedMovies = append(fake.watchedMovies, seenMovie(id))
	}
	server := newTestServer(fake.URL)
	items, last, _ := syncWatched(t, server, "", 50)
	if len(items) != 1002 || items[0].GetProviderItemKey() != "bs:episode:450001" {
		t.Fatalf("%d items, first %v", len(items), items[0].GetProviderItemKey())
	}
	if n := len(fake.received("GET /shows/episodes")); n != 1 {
		t.Errorf("read %d shows, want only the one with a watched episode", n)
	}
	fake.watchedMovies[1000].date = "2026-05-05 10:00:00"
	if items, _, _ = syncWatched(t, server, last.GetNextCursor(), 50); len(items) != 1001 {
		t.Errorf("%d items after a change to the last movie, want all 1001 movies", len(items))
	}
}

func TestLaterSyncReadsOnlyWhatChanged(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 2, 3), seenShow(2, 1, 3)}
	fake.watchedMovies = []fakeWatch{seenMovie(1)}
	server := newTestServer(fake.URL)
	_, last, _ := syncWatched(t, server, "", 50)

	items, last, _ := syncWatched(t, server, last.GetNextCursor(), 50)
	if len(items) != 0 || len(fake.received("GET /shows/episodes")) != 2 {
		t.Fatalf("nothing changed, but got %v and %d reads of shows", keys(items), len(fake.received("GET /shows/episodes")))
	}

	fake.shows[1] = seenShow(2, 2, 3)
	items, last, _ = syncWatched(t, server, last.GetNextCursor(), 50)
	if got := keys(items); !slices.Equal(got, []string{"bs:episode:2001", "bs:episode:2002"}) {
		t.Fatalf("items = %v, want the changed show", got)
	}

	fake.watchedMovies = append(fake.watchedMovies, seenMovie(2))
	items, _, _ = syncWatched(t, server, last.GetNextCursor(), 50)
	if got := keys(items); !slices.Equal(got, []string{"bs:movie:1", "bs:movie:2"}) {
		t.Fatalf("items = %v, want the movies", got)
	}
}

func TestWatchDuringASyncIsFoundByTheNext(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 2, 3), seenShow(2, 1, 1)}
	server := newTestServer(fake.URL)
	first := listState(server, "", "", 2) // show 1 is read
	fake.shows[0] = seenShow(1, 3, 3)
	second := listState(server, "", first.GetNextPageToken(), 2)
	items, _, _ := syncWatched(t, server, second.GetNextCursor(), 50)
	if !slices.Contains(keys(items), "bs:episode:1003") {
		t.Fatalf("items = %v, want the episode watched during the sync", keys(items))
	}
}

func TestEverythingIsReadAgainWhenNeeded(t *testing.T) {
	for name, change := range map[string]func(*fakeBetaSeries, *Server, string) string{
		"after a week": func(_ *fakeBetaSeries, server *Server, cursor string) string {
			server.now = func() time.Time { return connectedAt.Add(7 * 24 * time.Hour) }
			return cursor
		},
		"for another member": func(fake *fakeBetaSeries, _ *Server, cursor string) string {
			fake.intercept = func(route string, _ url.Values, _ int) *answer {
				if route == "GET /members/infos" {
					return success("member", map[string]any{"id": 5, "login": "Other"})
				}
				return nil
			}
			return cursor
		},
		"with an unreadable cursor": func(*fakeBetaSeries, *Server, string) string { return "not ours" },
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.shows = []*fakeShow{seenShow(1, 2, 3)}
			server := newTestServer(fake.URL)
			_, last, _ := syncWatched(t, server, "", 50)
			cursor := change(fake, server, last.GetNextCursor())
			items, last, _ := syncWatched(t, server, cursor, 50)
			if len(items) != 2 {
				t.Fatalf("items = %v, want everything", keys(items))
			}
			if items, _, _ = syncWatched(t, server, last.GetNextCursor(), 50); len(items) != 0 {
				t.Fatalf("items = %v, want nothing right after", keys(items))
			}
		})
	}
}

// Silo cannot use a watch without a date.
func TestWatchesWithoutADateAreCounted(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 4, 4)}
	fake.shows[0].episodes[0].date = nil
	fake.shows[0].episodes[1].date = "0000-00-00 00:00:00"
	fake.watchedMovies = []fakeWatch{{id: 1, title: "Movie", date: "1970-01-01 01:00:00"}}
	items, last, _ := syncWatched(t, newTestServer(fake.URL), "", 1)
	if got := keys(items); !slices.Equal(got, []string{"bs:episode:1003", "bs:episode:1004"}) {
		t.Fatalf("items = %v", got)
	}
	if warnings := last.GetWarnings(); len(warnings) != 1 || !strings.HasPrefix(warnings[0], "3 ") {
		t.Fatalf("warnings = %q", warnings)
	}
}

// At the end of summer time an hour happens twice, and nothing tells which one a
// date means.
func TestRepeatedHourIsReadAsTheFirst(t *testing.T) {
	at, ok := parseWatchDate("2026-10-25 02:30:00")
	if !ok || !at.Equal(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)) {
		t.Fatalf("got %v, %v", at.UTC(), ok)
	}
}

func TestSlowPageEndsEarly(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 1, 1), seenShow(2, 1, 1), seenShow(3, 1, 1)}
	server := newTestServer(fake.URL)
	now := connectedAt
	server.now = func() time.Time { now = now.Add(40 * time.Second); return now }
	items, _, pages := syncWatched(t, server, "", 50)
	if len(items) != 3 || pages < 2 {
		t.Fatalf("%d items in %d pages, want 3 in several", len(items), pages)
	}
}

func TestRequestsThatReadNothing(t *testing.T) {
	fake := newFakeBetaSeries(t)
	server := newTestServer(fake.URL)
	response, _ := server.ListRemoteState(context.Background(), &pluginv1.WatchSyncListRemoteStateRequest{
		Context: authContext(), Cursor: "kept",
		StateKinds: []pluginv1.WatchSyncRemoteStateKind{pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_PROGRESS},
	})
	if response.GetNextCursor() != "kept" || len(response.GetItems()) != 0 || len(fake.received("")) != 0 {
		t.Fatalf("progress = %v", response)
	}
	if code := listState(server, "", "not ours", 50).GetFault().GetCode(); code != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST {
		t.Fatalf("bad page token = %v", code)
	}
	old := authContext()
	old.Credentials.SecretAttributes = nil
	response, _ = server.ListRemoteState(context.Background(), &pluginv1.WatchSyncListRemoteStateRequest{Context: old})
	if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL {
		t.Fatalf("old connection = %v", response)
	}
}

// Each of these leaves the number of watched titles as it was.
func TestChangedDatesAndRewatchesAreFound(t *testing.T) {
	for name, change := range map[string]func(*fakeBetaSeries){
		"episode date":    func(fake *fakeBetaSeries) { fake.shows[0].episodes[0].date = "2026-06-01 10:00:00" },
		"episode rewatch": func(fake *fakeBetaSeries) { fake.shows[0].episodes[0].rewatches = []string{"2025-01-01 10:00:00"} },
		"movie date":      func(fake *fakeBetaSeries) { fake.watchedMovies[0].date = "2026-06-01 10:00:00" },
		"movie rewatch":   func(fake *fakeBetaSeries) { fake.watchedMovies[0].rewatches = []string{"2025-01-01 10:00:00"} },
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.shows = []*fakeShow{seenShow(1, 1, 2)}
			fake.watchedMovies = []fakeWatch{seenMovie(1)}
			server := newTestServer(fake.URL)
			_, last, _ := syncWatched(t, server, "", 50)
			change(fake)
			if items, _, _ := syncWatched(t, server, last.GetNextCursor(), 50); len(items) != 1 {
				t.Fatalf("items = %v, want the changed title", keys(items))
			}
		})
	}
}

func TestMovieAddedBetweenPages(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.watchedMovies = []fakeWatch{seenMovie(3), seenMovie(2), seenMovie(1)}
	server := newTestServer(fake.URL)
	first := listState(server, "", "", 2)
	fake.watchedMovies = append([]fakeWatch{seenMovie(4)}, fake.watchedMovies...)
	second := listState(server, "", first.GetNextPageToken(), 2)
	items, _, _ := syncWatched(t, server, second.GetNextCursor(), 50)
	if len(items) != 4 {
		t.Fatalf("items = %v, want all the movies again", keys(items))
	}
}

// A page that starts its last read just in time still makes three calls.
func TestAPageEndsBeforeSiloGivesUp(t *testing.T) {
	if pageBudget+3*requestTimeout > batchLimit {
		t.Errorf("a page may take %v", pageBudget+3*requestTimeout)
	}
}
