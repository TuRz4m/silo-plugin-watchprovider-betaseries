package provider

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	setRating    = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SET_RATING
	removeRating = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_REMOVE_RATING
	ratingKind   = pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_RATING
)

// newRatings returns the account of newAccount with a note of 4 for the shows 1,
// 3 and 5 and for the movies 1, 2, 3 and 5.
func newRatings(t *testing.T) (*fakeBetaSeries, *Server) {
	t.Helper()
	fake, server := newAccount(t)
	for _, i := range []int{0, 2, 4} {
		fake.shows[i].note = 4
	}
	fake.toWatch[0].note, fake.watchedMovies[0].note, fake.ignoredMovies[0].note, fake.otherMovies[0].note = 4, 4, 4, 4
	return fake, server
}

func ratingEvent(media pluginv1.WatchSyncMediaType, key string, rating int32) *pluginv1.WatchSyncEvent {
	event := favoriteEvent(setRating, media, key, nil)
	event.Rating = rating
	return event
}

// ratings describes items as "key=rating", or "-key" for a rating that is gone.
func ratings(items []*pluginv1.WatchSyncRemoteState) []string {
	found := []string{}
	for _, item := range items {
		text := item.GetProviderItemKey() + "=" + strconv.Itoa(int(item.GetRating().GetRating()))
		if item.GetRating().GetRemoved() {
			text = "-" + item.GetProviderItemKey()
		}
		found = append(found, text)
	}
	slices.Sort(found)
	return found
}

func wantRatings(t *testing.T, items []*pluginv1.WatchSyncRemoteState, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := ratings(items); !slices.Equal(got, want) {
		t.Fatalf("ratings = %v, want %v", got, want)
	}
}

func TestRatingsAreSent(t *testing.T) {
	for name, test := range map[string]struct {
		event *pluginv1.WatchSyncEvent
		want  pluginv1.WatchSyncApplyStatus
		sent  string
	}{
		"show":                       {ratingEvent(seriesType, "bs:show:2", 9), applied, "POST /shows/note 2"},
		"archived show":              {ratingEvent(seriesType, "imdb:tt3003", 2), applied, "POST /shows/note 3"},
		"same note":                  {ratingEvent(seriesType, "bs:show:1", 8), noChange, ""},
		"same note once rounded":     {ratingEvent(seriesType, "bs:show:1", 7), noChange, ""},
		"show outside the account":   {ratingEvent(seriesType, "imdb:tt3005", 2), retry, ""},
		"unknown show":               {ratingEvent(seriesType, "tvdb:1009", 2), rejected, ""},
		"movie":                      {ratingEvent(movieType, "tmdb:5002", 2), applied, "POST /movies/note 2"},
		"movie outside the account":  {ratingEvent(movieType, "tmdb:5005", 2), retry, ""},
		"episode":                    {ratingEvent(episodeType, "tvdb:2", 2), rejected, ""},
		"no rating":                  {ratingEvent(seriesType, "bs:show:2", 0), rejected, ""},
		"too high":                   {ratingEvent(seriesType, "bs:show:2", 11), rejected, ""},
		"remove from a show":         {favoriteEvent(removeRating, seriesType, "bs:show:1", nil), applied, "DELETE /shows/note 1"},
		"remove outside the account": {favoriteEvent(removeRating, seriesType, "bs:show:5", nil), applied, "DELETE /shows/note 5"},
		"remove what has none":       {favoriteEvent(removeRating, seriesType, "bs:show:2", nil), noChange, ""},
		"remove from an unknown one": {favoriteEvent(removeRating, seriesType, "tvdb:1009", nil), noChange, ""},
		"remove from no known movie": {favoriteEvent(removeRating, movieType, "tmdb:5009", nil), noChange, ""},
		"remove without an ID":       {favoriteEvent(removeRating, movieType, "", nil), rejected, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newRatings(t)
			wantStatuses(t, apply(t, server, test.event), test.want)
			if got := writes(fake); got != test.sent {
				t.Fatalf("sent %q, want %q", got, test.sent)
			}
		})
	}
}

func TestRatingsAreHalvedAndRounded(t *testing.T) {
	up := []string{"1", "1", "2", "2", "3", "3", "4", "4", "5", "5"}
	down := []string{"1", "1", "1", "2", "2", "3", "3", "4", "4", "5"}
	for name, c := range map[string]struct {
		context *pluginv1.WatchSyncAuthenticatedContext
		want    []string
	}{"up": {authContext(), up}, "down": {withSetting(settingRoundDown), down}} {
		for i, want := range c.want {
			fake, server := newAccount(t)
			applyAs(t, server, c.context, ratingEvent(seriesType, "bs:show:1", int32(i+1)))
			if got := fake.received("POST /shows/note")[0].values.Get("note"); got != want {
				t.Errorf("rounded %s, %d is sent as %s, want %s", name, i+1, got, want)
			}
		}
	}
}

// A rating that comes back from BetaSeries is even. Whatever the rounding is, it
// must be sent as the same note, or two Silo servers would answer each other
// forever.
func TestRatingsThatComeBackChangeNothing(t *testing.T) {
	for note := 1; note <= 5; note++ {
		for _, context := range []*pluginv1.WatchSyncAuthenticatedContext{authContext(), withSetting(settingRoundDown)} {
			fake, server := newAccount(t)
			fake.shows[0].note = note
			items, _, _ := syncKind(t, server, ratingKind, "", 50)
			wantStatuses(t, applyAs(t, server, context, ratingEvent(seriesType, "bs:show:1", items[0].GetRating().GetRating())), noChange)
		}
	}
}

// BetaSeries says yes but keeps the note of a movie.
func TestAMovieRatingThatStaysIsReported(t *testing.T) {
	event := favoriteEvent(removeRating, movieType, "bs:movie:2", nil)
	_, server := newRatings(t)
	response := apply(t, server, event)
	wantStatuses(t, response, retry)
	if message := response.GetResults()[0].GetFault().GetSafeMessage(); !strings.Contains(message, "pas effacé") {
		t.Errorf("message = %q", message)
	}
	fake, server := newRatings(t)
	fake.erasesMovieNotes = true
	wantStatuses(t, apply(t, server, event), applied)
}

// With a refused token, BetaSeries says that nothing has a note.
func TestARefusedTokenDoesNotPassForARemovedRating(t *testing.T) {
	fake, server := newRatings(t)
	fake.refused = true
	response, err := server.ApplyEvents(t.Context(), &pluginv1.WatchSyncApplyEventsRequest{
		Context: authContext(), Events: []*pluginv1.WatchSyncEvent{favoriteEvent(removeRating, seriesType, "bs:show:1", nil)},
	})
	if err != nil || response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL {
		t.Fatalf("response = %v, err = %v", response, err)
	}
}

func TestRatingsAreImported(t *testing.T) {
	_, server := newRatings(t)
	cursor := ""
	for range 2 { // all of them each time
		items, last, _ := syncKind(t, server, ratingKind, cursor, 50)
		wantRatings(t, items, "bs:show:1=8", "bs:show:3=8", "bs:movie:1=8", "bs:movie:2=8", "bs:movie:3=8")
		if last.GetCompleteSnapshot() {
			t.Fatal("a title that left the account would lose its rating in Silo")
		}
		if media := items[0].GetMedia(); media.GetMediaType() != seriesType || media.GetExternalIds()["tvdb"] != "1001" || media.GetTitle() != "Show 1" {
			t.Errorf("show = %v", media)
		}
		if media := items[4].GetMedia(); media.GetMediaType() != movieType || media.GetExternalIds()["tmdb"] != "5003" {
			t.Errorf("movie = %v", media)
		}
		cursor = last.GetNextCursor()
	}
}

func TestOnlyATitleStillListedLosesItsRating(t *testing.T) {
	fake, server := newRatings(t)
	_, last, _ := syncKind(t, server, ratingKind, "", 50)
	next := func(want ...string) {
		t.Helper()
		var items []*pluginv1.WatchSyncRemoteState
		items, last, _ = syncKind(t, server, ratingKind, last.GetNextCursor(), 50)
		wantRatings(t, items, want...)
	}
	fake.shows[0].note = nil
	fake.shows[2].outside = true
	fake.moveMovie("1", -1)
	next("-bs:show:1", "bs:movie:2=8", "bs:movie:3=8")
	next("bs:movie:2=8", "bs:movie:3=8")

	fake.shows[2].outside, fake.shows[2].note = false, nil
	next("-bs:show:3", "bs:movie:2=8", "bs:movie:3=8")
}

func TestManyRatingsAreSplitIntoPages(t *testing.T) {
	fake, server := newRatings(t)
	fake.shows = nil
	for id := 1; id <= 120; id++ {
		show := seenShow(id, 0, 1)
		show.note = 5
		fake.shows = append(fake.shows, show)
	}
	items, last, pages := syncKind(t, server, ratingKind, "", 50)
	if got := slices.Compact(ratings(items)); len(got) != 123 || pages != 3 {
		t.Fatalf("%d ratings in %d pages, want 123 in 3", len(got), pages)
	}
	for _, show := range fake.shows {
		show.note = nil
	}
	items, _, pages = syncKind(t, server, ratingKind, last.GetNextCursor(), 50)
	if got := slices.Compact(ratings(items)); len(got) != 123 || pages != 3 || !strings.HasPrefix(got[0], "-") {
		t.Fatalf("%d changes in %d pages, want 123 in 3", len(got), pages)
	}
	fake.toWatch, fake.watchedMovies, fake.ignoredMovies = nil, nil, nil
	items, _, pages = syncKind(t, server, ratingKind, last.GetNextCursor(), 50)
	if got := slices.Compact(ratings(items)); len(got) != 120 || pages != 3 {
		t.Fatalf("%d removals in %d pages, want 120 in 3", len(got), pages)
	}
}

func TestRatingsOfAnotherMemberRemoveNothing(t *testing.T) {
	fake, server := newRatings(t)
	_, last, _ := syncKind(t, server, ratingKind, "", 50)
	fake.shows[0].note = nil
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /members/infos" {
			return success("member", map[string]any{"id": 5, "login": "Other"})
		}
		return nil
	}
	items, _, _ := syncKind(t, server, ratingKind, last.GetNextCursor(), 50)
	wantRatings(t, items, "bs:show:3=8", "bs:movie:1=8", "bs:movie:2=8", "bs:movie:3=8")
}

func TestAMovieInTwoListsHasOneRating(t *testing.T) {
	fake, server := newRatings(t)
	fake.watchedMovies = append(fake.watchedMovies, fake.toWatch[0]) // watched between the two calls
	items, _, _ := syncKind(t, server, ratingKind, "", 50)
	wantRatings(t, items, "bs:show:1=8", "bs:show:3=8", "bs:movie:1=8", "bs:movie:2=8", "bs:movie:3=8")
}

func TestOddNotesAreRead(t *testing.T) {
	for given, want := range map[string]string{"4.5": "10", "3.5": "8", `"4"`: "8", "0.5": "2", "9": "10"} {
		fake, server := newAccount(t)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			if route == "GET /shows/member" {
				return &answer{200, `{"shows": [{"id": 1, "notes": {"user": ` + given + `}}, {"id": 2, "notes": {"user": null}}, {"id": 3, "notes": {"user": -1}}], "total": 3}`}
			}
			return nil
		}
		items, _, _ := syncKind(t, server, ratingKind, "", 50)
		wantRatings(t, items, "bs:show:1="+want)
	}
}

func TestRatingFaults(t *testing.T) {
	for _, route := range []string{"GET /members/infos", "GET /shows/member", "GET /movies/member"} {
		fake, server := newRatings(t)
		fake.intercept = func(called string, _ url.Values, _ int) *answer {
			if called == route {
				return &answer{503, ""}
			}
			return nil
		}
		if response := listKind(server, ratingKind, "", "", 50); response.GetFault() == nil {
			t.Errorf("%s: %v", route, response)
		}
	}
	_, server := newRatings(t)
	if response := listKind(server, ratingKind, "", "not ours", 50); response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST {
		t.Errorf("bad page token: %v", response)
	}
}
