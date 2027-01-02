package provider

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	addToWatchlist      = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_ADD_TO_WATCHLIST
	removeFromWatchlist = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_REMOVE_FROM_WATCHLIST
	episodeType         = pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE
)

// newAccount returns an account with one show of each sort: 1 never started, 2
// started, 3 archived, 4 favorite and 5 outside the account. Its movies are 1 to
// watch, 2 watched, 3 ignored, 4 to watch and favorite, and 5 outside the account.
func newAccount(t *testing.T) (*fakeBetaSeries, *Server) {
	t.Helper()
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 0, 2), seenShow(2, 1, 2), seenShow(3, 0, 2), seenShow(4, 0, 2), seenShow(5, 0, 2)}
	fake.shows[2].archived, fake.shows[3].favorite, fake.shows[4].outside = true, true, true
	favorite := seenMovie(4)
	favorite.favorite = true
	fake.toWatch = []fakeWatch{seenMovie(1), favorite}
	fake.watchedMovies = []fakeWatch{seenMovie(2)}
	fake.ignoredMovies = []fakeWatch{seenMovie(3)}
	fake.otherMovies = []fakeWatch{seenMovie(5)}
	return fake, newTestServer(fake.URL)
}

func TestWatchlistChangesAreSent(t *testing.T) {
	for name, test := range map[string]struct {
		event *pluginv1.WatchSyncEvent
		want  pluginv1.WatchSyncApplyStatus
		sent  string
	}{
		"add a show":              {favoriteEvent(addToWatchlist, seriesType, "tvdb:1005", nil), applied, "POST /shows/show 5"},
		"add a followed show":     {favoriteEvent(addToWatchlist, seriesType, "tvdb:1001", nil), noChange, ""},
		"add an archived show":    {favoriteEvent(addToWatchlist, seriesType, "tvdb:1003", nil), noChange, ""},
		"add an unknown show":     {favoriteEvent(addToWatchlist, seriesType, "tvdb:1009", nil), rejected, ""},
		"add a movie":             {favoriteEvent(addToWatchlist, movieType, "tmdb:5005", nil), applied, "POST /movies/movie 5"},
		"add a movie to watch":    {favoriteEvent(addToWatchlist, movieType, "tmdb:5001", nil), noChange, ""},
		"add a watched movie":     {favoriteEvent(addToWatchlist, movieType, "tmdb:5002", nil), noChange, ""},
		"add an ignored movie":    {favoriteEvent(addToWatchlist, movieType, "tmdb:5003", nil), noChange, ""},
		"add an episode":          {favoriteEvent(addToWatchlist, episodeType, "tvdb:2", nil), rejected, ""},
		"remove a show":           {favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3001", nil), applied, "DELETE /shows/show 1"},
		"remove by the TMDB key":  {favoriteEvent(removeFromWatchlist, seriesType, "tmdb:2001", nil), applied, "DELETE /shows/show 1"},
		"remove by our key":       {favoriteEvent(removeFromWatchlist, seriesType, "bs:show:1", nil), applied, "DELETE /shows/show 1"},
		"remove by an ID":         {favoriteEvent(removeFromWatchlist, seriesType, "", map[string]string{"tvdb": "1001"}), applied, "DELETE /shows/show 1"},
		"remove a started show":   {favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3002", nil), applied, "POST /shows/archive 2"},
		"remove an archived show": {favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3003", nil), noChange, ""},
		"remove a favorite show":  {favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3004", nil), applied, "POST /shows/archive 4"},
		"remove an absent show":   {favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3005", nil), noChange, ""},
		"remove a movie":          {favoriteEvent(removeFromWatchlist, movieType, "imdb:tt6001", nil), applied, "DELETE /movies/movie 1"},
		"remove a watched movie":  {favoriteEvent(removeFromWatchlist, movieType, "imdb:tt6002", nil), noChange, ""},
		"remove an ignored movie": {favoriteEvent(removeFromWatchlist, movieType, "imdb:tt6003", nil), noChange, ""},
		"remove a favorite movie": {favoriteEvent(removeFromWatchlist, movieType, "imdb:tt6004", nil), noChange, ""},
		"remove without an ID":    {favoriteEvent(removeFromWatchlist, movieType, "", nil), retry, ""},
		"remove an episode":       {favoriteEvent(removeFromWatchlist, episodeType, "tvdb:2", nil), rejected, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newAccount(t)
			wantStatuses(t, apply(t, server, test.event), test.want)
			if got := writes(fake); got != test.sent {
				t.Fatalf("sent %q, want %q", got, test.sent)
			}
		})
	}
}

// At a scheduled sync, the event says when the title joined Silo's list. The show
// may have been archived since.
func TestAShowPutBackByHandLeavesTheArchives(t *testing.T) {
	for age, want := range map[time.Duration]string{0: "DELETE /shows/archive 3", 10 * time.Minute: "DELETE /shows/archive 3", 11 * time.Minute: ""} {
		fake, server := newAccount(t)
		event := favoriteEvent(addToWatchlist, seriesType, "tvdb:1003", nil)
		event.OccurredAt = timestamppb.New(connectedAt.Add(-age))
		apply(t, server, event)
		if got := writes(fake); got != want {
			t.Errorf("%v later: sent %q, want %q", age, got, want)
		}
	}
	fake, server := newAccount(t)
	for _, media := range []*pluginv1.WatchSyncEvent{
		favoriteEvent(addToWatchlist, seriesType, "tvdb:1001", nil), favoriteEvent(addToWatchlist, movieType, "tmdb:5002", nil),
	} {
		media.OccurredAt = timestamppb.New(connectedAt)
		apply(t, server, media)
	}
	if got := writes(fake); got != "" {
		t.Errorf("sent %q for titles that are not archived", got)
	}
}

func TestManyRemovalsReadTheListOnce(t *testing.T) {
	fake, server := newAccount(t)
	wantStatuses(t, apply(t, server,
		favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3001", nil), favoriteEvent(removeFromWatchlist, movieType, "imdb:tt6001", nil),
		favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3002", nil), favoriteEvent(removeFavorite, seriesType, "imdb:tt3004", nil),
		favoriteEvent(removeFavorite, seriesType, "imdb:tt3003", nil), // in the account, but no favorite
	), applied, applied, applied, applied, noChange)
	if got := writes(fake); got != "DELETE /shows/show 1, DELETE /movies/movie 1, POST /shows/archive 2, DELETE /shows/favorite 4" {
		t.Errorf("sent %q", got)
	}
	if n := len(fake.received("GET /shows/member")); n != 1 {
		t.Errorf("read the account %d times, want once", n)
	}
}

func TestAShowStartedMeanwhileIsArchived(t *testing.T) {
	fake, server := newAccount(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/display" {
			fake.shows[0].episodes[0].seen = true
		}
		return nil
	}
	apply(t, server, favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3001", nil))
	if got := writes(fake); got != "POST /shows/archive 1" {
		t.Fatalf("sent %q", got)
	}
}

func TestMembersDoNotWaitForEachOther(t *testing.T) {
	_, server := newAccount(t)
	defer server.lockMember(connection{token: "one"})()
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.lockMember(connection{token: "two"})()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("another member is locked out")
	}
}

// BetaSeries would otherwise send the member an email about each movie.
func TestAMovieToWatchComesWithoutAlerts(t *testing.T) {
	fake, server := newAccount(t)
	apply(t, server, favoriteEvent(addToWatchlist, movieType, "tmdb:5005", nil))
	sent := fake.received("POST /movies/movie")[0].values
	if sent.Get("state") != "0" || sent.Get("mail") != "0" || sent.Get("twitter") != "0" {
		t.Fatalf("sent %v", sent)
	}
}

func TestAWatchlistRemovalWaitsForAReliableList(t *testing.T) {
	fake, server := newAccount(t)
	fake.hidden = map[string]int{"shows": 1}
	wantStatuses(t, apply(t, server, favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3009", nil)), retry)
}

// Silo takes a finished movie off the watchlist while it sends the play.
func TestAMovieWatchedMeanwhileIsNotRemoved(t *testing.T) {
	fake, server := newAccount(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /movies/movie" {
			fake.moveMovie("1", stateWatched)
		}
		return nil
	}
	wantStatuses(t, apply(t, server, favoriteEvent(removeFromWatchlist, movieType, "imdb:tt6001", nil)), noChange)
	if got := writes(fake); got != "" {
		t.Fatalf("sent %q", got)
	}
}

// The play may also arrive between the second look and the removal: it must come
// after it, or the removal would take the watched mark away.
func TestAPlayWaitsForTheRemoval(t *testing.T) {
	movie := movieEvent("2")
	movie.Media.ExternalIds = map[string]string{"tmdb": "5001"}
	for name, test := range map[string]struct {
		look          string
		removal, play *pluginv1.WatchSyncEvent
		want          string
	}{
		"movie": {"GET /movies/movie", favoriteEvent(removeFromWatchlist, movieType, "imdb:tt6001", nil), movie, "DELETE /movies/movie 1, POST /movies/movie 1"},
		"show":  {"GET /shows/display", favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3001", nil), watchedEvent("2", "10414192"), "DELETE /shows/show 1, POST /episodes/watched 501"},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newAccount(t)
			played := make(chan struct{})
			fake.intercept = func(route string, values url.Values, n int) *answer {
				if route != test.look || n != 1 {
					return nil
				}
				before := fake.answer(route, values)
				fake.mu.Unlock()
				defer fake.mu.Lock()
				go func() {
					defer close(played)
					_, _ = server.ApplyEvents(t.Context(), &pluginv1.WatchSyncApplyEventsRequest{Context: authContext(), Events: []*pluginv1.WatchSyncEvent{test.play}})
				}()
				select {
				case <-played:
				case <-time.After(200 * time.Millisecond): // it waits for the removal
				}
				return before
			}
			wantStatuses(t, apply(t, server, test.removal), applied)
			<-played
			if got := writes(fake); got != test.want {
				t.Fatalf("sent %q, want %q", got, test.want)
			}
		})
	}
}

// What Silo is told to add must not come back as something else, and what it is
// told to remove must carry the key Silo keeps.
func TestSentTitlesComeBackUnderSilosKeys(t *testing.T) {
	_, server := newAccount(t)
	_, last, _ := syncKind(t, server, watchlistKind, "", 50)
	apply(t, server,
		favoriteEvent(addToWatchlist, seriesType, "imdb:tt3005", nil), favoriteEvent(addToWatchlist, movieType, "imdb:tt6005", map[string]string{"tmdb": "5005"}),
		favoriteEvent(removeFromWatchlist, seriesType, "imdb:tt3002", nil))
	items, _, _ := syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
	if got := slices.Sorted(slices.Values(keys(items))); !slices.Equal(got, []string{"imdb:tt3002", "imdb:tt3005", "imdb:tt6005"}) {
		t.Fatalf("keys = %v", got)
	}
}

func TestSiloKeysFollowItsOrder(t *testing.T) {
	for want, ids := range map[string]map[string]string{
		"imdb:tt1": {"imdb": "tt1", "tmdb": "2", "tvdb": "3"}, "tmdb:2": {"tmdb": "2", "tvdb": "3"}, "tvdb:3": {"tvdb": "3"}, "bs:show:4": nil,
	} {
		if got := siloKey("bs:show:4", &pluginv1.WatchSyncMedia{ExternalIds: ids}); got != want {
			t.Errorf("key = %q, want %q", got, want)
		}
	}
}

func TestARemovedTitleThatBetaSeriesForgotKeepsOurKey(t *testing.T) {
	fake, server := newAccount(t)
	_, last, _ := syncKind(t, server, watchlistKind, "", 50)
	fake.shows = fake.shows[1:]
	items, _, _ := syncKind(t, server, watchlistKind, last.GetNextCursor(), 50)
	if got := strings.Join(keys(items), " "); got != "bs:show:1" {
		t.Fatalf("keys = %q", got)
	}
}

func TestAnOutageWhileNamingRemovedTitlesIsAFault(t *testing.T) {
	fake, server := newAccount(t)
	_, last, _ := syncKind(t, server, watchlistKind, "", 50)
	fake.shows[0].outside = true
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/display" {
			return &answer{429, ""}
		}
		return nil
	}
	if response := listKind(server, watchlistKind, last.GetNextCursor(), "", 50); response.GetFault() == nil {
		t.Fatalf("response = %v", response)
	}
}
