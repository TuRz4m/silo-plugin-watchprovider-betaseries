package provider

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	addFavorite    = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_ADD_FAVORITE
	removeFavorite = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_REMOVE_FAVORITE
	seriesType     = pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES
	movieType      = pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE
)

// newFavorites returns an account with the favorite show 1, the show 2, the show
// 3 outside the account, the favorite movie 1, the watched movie 2 and the movie
// 3 outside the account.
func newFavorites(t *testing.T) (*fakeBetaSeries, *Server) {
	t.Helper()
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 0, 1), seenShow(2, 0, 1), seenShow(3, 0, 1)}
	fake.shows[0].favorite, fake.shows[2].outside = true, true
	fake.toWatch = []fakeWatch{seenMovie(1)}
	fake.toWatch[0].favorite = true
	fake.watchedMovies = []fakeWatch{seenMovie(2)}
	fake.otherMovies = []fakeWatch{seenMovie(3)}
	return fake, newTestServer(fake.URL)
}

func favoriteEvent(operation pluginv1.WatchSyncOperation, media pluginv1.WatchSyncMediaType, key string, ids map[string]string) *pluginv1.WatchSyncEvent {
	return &pluginv1.WatchSyncEvent{EventId: "1", Operation: operation, ProviderItemKey: key, Media: &pluginv1.WatchSyncMedia{MediaType: media, ExternalIds: ids}}
}

// writes lists the changes made to the account, each with the title's ID.
func writes(fake *fakeBetaSeries) string {
	var sent []string
	for _, request := range fake.received("") {
		if !strings.HasPrefix(request.route, "GET ") {
			sent = append(sent, request.route+" "+request.values.Get("id"))
		}
	}
	return strings.Join(sent, ", ")
}

func TestFavoritesAreImportedAsACompleteList(t *testing.T) {
	_, server := newFavorites(t)
	for range 2 { // all of them each time
		items, last, _ := syncKind(t, server, favoriteKind, "", 50)
		if got := keys(items); !slices.Equal(got, []string{"bs:show:1", "bs:movie:1"}) || !last.GetCompleteSnapshot() {
			t.Fatalf("items = %v, complete = %v", got, last.GetCompleteSnapshot())
		}
		show, movie := items[0], items[1]
		if show.GetFavorite() == nil || show.GetMedia().GetMediaType() != seriesType || show.GetMedia().GetExternalIds()["tmdb"] != "2001" || show.GetMedia().GetTitle() != "Show 1" {
			t.Errorf("show = %v", show)
		}
		if movie.GetFavorite() == nil || movie.GetMedia().GetMediaType() != movieType || movie.GetMedia().GetExternalIds()["tmdb"] != "5001" {
			t.Errorf("movie = %v", movie)
		}
	}
}

func TestManyFavoritesComeFromOneReading(t *testing.T) {
	fake, server := newFavorites(t)
	fake.shows = nil
	for id := 1; id <= 230; id++ {
		show := seenShow(id, 0, 1)
		show.favorite = true
		fake.shows = append(fake.shows, show)
	}
	fake.toWatch = nil
	for id := 1; id <= 1001; id++ {
		movie := seenMovie(id)
		movie.favorite = true
		fake.toWatch = append(fake.toWatch, movie)
	}
	items, last, pages := syncKind(t, server, favoriteKind, "", 50)
	if got := slices.Compact(slices.Sorted(slices.Values(keys(items)))); len(got) != 1231 || pages != 25 || !last.GetCompleteSnapshot() {
		t.Fatalf("%d favorites in %d pages", len(got), pages)
	}
	if n := len(fake.received("GET /shows/favorites")); n != 2 {
		t.Errorf("read the shows %d times, want 2: a change between pages could hide one", n)
	}
}

func TestAFavoriteRemovedDuringTheReadingMakesItDoubtful(t *testing.T) {
	fake, server := newFavorites(t)
	fake.shows = nil
	for id := 1; id <= 200; id++ {
		show := seenShow(id, 0, 1)
		show.favorite = true
		fake.shows = append(fake.shows, show)
	}
	fake.intercept = func(route string, _ url.Values, n int) *answer {
		if route == "GET /shows/favorites" && n == 2 { // show 200 moves to the first page
			fake.shows[0].favorite = false
		}
		return nil
	}
	items, last, _ := syncKind(t, server, favoriteKind, "", 50)
	if slices.Contains(keys(items), "bs:show:200") || last.GetCompleteSnapshot() {
		t.Fatalf("complete = %v without the show 200", last.GetCompleteSnapshot())
	}
}

// If BetaSeries ignored the position, the same page would come back forever.
func TestARepeatedPageEndsTheReading(t *testing.T) {
	fake, server := newFavorites(t)
	same := make([]any, 199)
	for i := range same {
		same[i] = map[string]any{"id": i + 1, "title": "Show"}
	}
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/favorites" {
			return &answer{200, jsonText(map[string]any{"shows": same, "total": 300})}
		}
		return nil
	}
	if items, last, _ := syncKind(t, server, favoriteKind, "", 50); len(items) != 200 || last.GetCompleteSnapshot() {
		t.Fatalf("%d items, complete = %v", len(items), last.GetCompleteSnapshot())
	}
}

// Silo may remove what is missing from a complete list.
func TestDoubtfulListsAreNotComplete(t *testing.T) {
	for _, name := range []string{"shows", "movies"} {
		fake, server := newFavorites(t)
		fake.hidden = map[string]int{name: 1}
		if _, last, _ := syncKind(t, server, favoriteKind, "", 50); last.GetCompleteSnapshot() {
			t.Errorf("%s: a list that lacks a title is called complete", name)
		}
		fake.hidden = nil
		for _, body := range []string{
			`{}`,
			`{"` + name + `": [], "total": 0, "errors": [{"code": 0}]}`,
			`{"` + name + `": [{"id": null, "title": "Unreadable"}], "total": 1, "errors": []}`,
		} {
			fake.intercept = func(route string, _ url.Values, _ int) *answer {
				if route == "GET /"+name+"/favorites" {
					return &answer{200, body}
				}
				return nil
			}
			items, last, _ := syncKind(t, server, favoriteKind, "", 50)
			if last.GetCompleteSnapshot() || len(items) != 1 {
				t.Errorf("%s: %s gives %v, called complete: %v", name, body, keys(items), last.GetCompleteSnapshot())
			}
		}
	}
}

func TestFavoriteFaults(t *testing.T) {
	fake, server := newFavorites(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		fake.refused = fake.refused || route == "GET /movies/favorites"
		return nil
	}
	response := listKind(server, favoriteKind, "", "", 50)
	if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL || len(response.GetItems()) != 0 {
		t.Errorf("token refused meanwhile: %v", response)
	}
	// The list of shows then answers with an error that does not say why.
	fake, server = newFavorites(t)
	fake.refused = true
	if response := listKind(server, favoriteKind, "", "", 50); response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL {
		t.Errorf("token refused from the start: %v", response)
	}
	for _, route := range []string{"GET /members/infos", "GET /shows/favorites", "GET /movies/favorites"} {
		fake, server := newFavorites(t)
		fake.intercept = func(called string, _ url.Values, _ int) *answer {
			if called == route {
				return &answer{503, ""}
			}
			return nil
		}
		if response := listKind(server, favoriteKind, "", "", 50); response.GetFault() == nil {
			t.Errorf("%s: %v", route, response)
		}
	}
	if response := listKind(server, favoriteKind, "", "not ours", 50); response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST {
		t.Errorf("bad page token: %v", response)
	}
}

func TestFavoritesAreSent(t *testing.T) {
	tvdb := func(id string) map[string]string { return map[string]string{"tvdb": id} }
	tmdb := func(id string) map[string]string { return map[string]string{"tmdb": id} }
	for name, test := range map[string]struct {
		event *pluginv1.WatchSyncEvent
		want  pluginv1.WatchSyncApplyStatus
		sent  string // the only write
	}{
		"show":                       {favoriteEvent(addFavorite, seriesType, "tvdb:1002", tvdb("1002")), applied, "POST /shows/favorite 2"},
		"show by our key":            {favoriteEvent(addFavorite, seriesType, "bs:show:2", nil), applied, "POST /shows/favorite 2"},
		"show already favorite":      {favoriteEvent(addFavorite, seriesType, "", tvdb("1001")), noChange, ""},
		"show outside the account":   {favoriteEvent(addFavorite, seriesType, "", tvdb("1003")), applied, "POST /shows/show 3, POST /shows/favorite 3"},
		"show by its IMDb ID":        {favoriteEvent(addFavorite, seriesType, "", map[string]string{"tvdb": "1009", "imdb": "tt3002"}), applied, "POST /shows/favorite 2"},
		"unknown show":               {favoriteEvent(addFavorite, seriesType, "", tvdb("1009")), rejected, ""},
		"show without an ID":         {favoriteEvent(addFavorite, seriesType, "", nil), rejected, ""},
		"movie":                      {favoriteEvent(addFavorite, movieType, "", tmdb("5002")), applied, "POST /movies/favorite 2"},
		"movie already favorite":     {favoriteEvent(addFavorite, movieType, "", tmdb("5001")), noChange, ""},
		"movie outside the account":  {favoriteEvent(addFavorite, movieType, "", tmdb("5003")), retry, ""},
		"episode":                    {favoriteEvent(addFavorite, pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE, "", tvdb("2")), rejected, ""},
		"remove a show":              {favoriteEvent(removeFavorite, seriesType, "bs:show:1", nil), applied, "DELETE /shows/favorite 1"},
		"remove a show by Silo's":    {favoriteEvent(removeFavorite, seriesType, "tvdb:1001", nil), applied, "DELETE /shows/favorite 1"},
		"remove by the TMDB key":     {favoriteEvent(removeFavorite, seriesType, "tmdb:2001", nil), applied, "DELETE /shows/favorite 1"},
		"remove by the TMDB ID":      {favoriteEvent(removeFavorite, seriesType, "", tmdb("2001")), applied, "DELETE /shows/favorite 1"},
		"remove despite a wrong ID":  {favoriteEvent(removeFavorite, seriesType, "", map[string]string{"tvdb": "1002", "imdb": "tt3001"}), applied, "DELETE /shows/favorite 1"},
		"remove a movie by IMDb":     {favoriteEvent(removeFavorite, movieType, "imdb:tt6001", nil), applied, "DELETE /movies/favorite 1"},
		"remove no favorite by ID":   {favoriteEvent(removeFavorite, seriesType, "", tvdb("1002")), noChange, ""},
		"remove without an ID":       {favoriteEvent(removeFavorite, seriesType, "", nil), retry, ""},
		"remove an episode":          {favoriteEvent(removeFavorite, pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE, "", tvdb("2")), rejected, ""},
		"remove a movie":             {favoriteEvent(removeFavorite, movieType, "bs:movie:1", nil), applied, "DELETE /movies/favorite 1"},
		"remove what is no favorite": {favoriteEvent(removeFavorite, seriesType, "bs:show:2", nil), noChange, ""},
		"remove outside the account": {favoriteEvent(removeFavorite, movieType, "bs:movie:3", nil), noChange, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newFavorites(t)
			wantStatuses(t, apply(t, server, test.event), test.want)
			if got := writes(fake); got != test.sent {
				t.Fatalf("sent %q, want %q", got, test.sent)
			}
		})
	}
}

// Silo takes "no change" for a favorite that is gone, and would add it back at
// the next sync.
func TestARemovalWaitsForAReliableList(t *testing.T) {
	event := favoriteEvent(removeFavorite, movieType, "", map[string]string{"tmdb": "5002"})
	fake, server := newFavorites(t)
	fake.hidden = map[string]int{"movies": 1}
	wantStatuses(t, apply(t, server, event), retry)

	fake, server = newFavorites(t)
	fake.refused = true // the list of movies is then empty
	response, err := server.ApplyEvents(t.Context(), &pluginv1.WatchSyncApplyEventsRequest{Context: authContext(), Events: []*pluginv1.WatchSyncEvent{event}})
	if err != nil || response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL {
		t.Fatalf("response = %v, err = %v", response, err)
	}
}

func TestTwoTitlesWithoutAnIDAreNotTheSame(t *testing.T) {
	fake, server := newFavorites(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/favorites" {
			return &answer{200, `{"shows": [{"id": 1, "title": "No TVDB ID"}], "total": 1}`}
		}
		return nil
	}
	wantStatuses(t, apply(t, server, favoriteEvent(removeFavorite, seriesType, "", map[string]string{"tmdb": "2009"})), noChange)
	if !fake.show("1").favorite {
		t.Fatal("removed another favorite")
	}
}

func TestARefusedMovieSaysWhatToDo(t *testing.T) {
	_, server := newFavorites(t)
	response := apply(t, server, favoriteEvent(addFavorite, movieType, "", map[string]string{"tmdb": "5003"}))
	if message := response.GetResults()[0].GetFault().GetSafeMessage(); !strings.Contains(message, "films à voir") {
		t.Fatalf("message = %q", message)
	}
}

func TestAShowWithoutAnIDSaysSo(t *testing.T) {
	_, server := newFavorites(t)
	response := apply(t, server, favoriteEvent(addFavorite, seriesType, "", nil))
	if message := response.GetResults()[0].GetFault().GetSafeMessage(); !strings.Contains(message, "identifiant TVDB") {
		t.Fatalf("message = %q", message)
	}
}

// Old history is a matter of plays: a favorite is sent whatever its date.
func TestFavoritesIgnoreTheOldHistorySwitch(t *testing.T) {
	_, server := newFavorites(t)
	off := authContext()
	off.ConnectionSettings = map[string]string{settingSendOldHistory: "false"}
	wantStatuses(t, applyAs(t, server, off, favoriteEvent(addFavorite, seriesType, "", map[string]string{"tvdb": "1002"})), applied)
}
