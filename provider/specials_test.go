package provider

import (
	"slices"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

func withSetting(key string) *pluginv1.WatchSyncAuthenticatedContext {
	authenticated := authContext()
	authenticated.ConnectionSettings = map[string]string{key: "true"}
	return authenticated
}

func specialEvent(id, tvdbID string) *pluginv1.WatchSyncEvent {
	event := watchedEvent(id, tvdbID)
	event.Media.SeasonNumber, event.Media.EpisodeNumber = 0, 3
	return event
}

func TestSpecialsAreNotSentIfIgnored(t *testing.T) {
	playback := specialEvent("2", "3")
	playback.Operation, playback.Completed = scrobbleStop, true
	unfinished := specialEvent("3", "3")
	unfinished.Operation = scrobbleStop
	unnumbered := specialEvent("4", "2") // no number at all: nothing says that it is a special
	unnumbered.Media.EpisodeNumber = 0
	events := []*pluginv1.WatchSyncEvent{specialEvent("1", "10414192"), playback, unfinished, unnumbered, movieEvent("5")}

	fake := newFakeBetaSeries(t)
	response := applyAs(t, newTestServer(fake.URL), withSetting(settingSkipSpecials), events...)
	wantStatuses(t, response, noChange, noChange, noChange, applied, applied)
	if got := fake.count("POST /episodes/watched"); got != 1 {
		t.Errorf("%d episodes sent, want 1", got)
	}

	response = applyAs(t, newTestServer(newFakeBetaSeries(t).URL), authContext(), events...)
	wantStatuses(t, response, applied, applied, noChange, applied, applied)
}

// A special without a TVDB ID is not looked up either.
func TestIgnoredSpecialsAreNotLookedUp(t *testing.T) {
	fake := newFakeBetaSeries(t)
	wantStatuses(t, applyAs(t, newTestServer(fake.URL), withSetting(settingSkipSpecials), specialEvent("1", "")), noChange)
	if got := fake.count("GET /shows/episodes"); got != 0 {
		t.Errorf("%d lookups", got)
	}
}

// listWatched reads all that is watched, with the option on or off.
func listWatched(t *testing.T, server *Server, cursor string, skipSpecials bool) ([]string, *pluginv1.WatchSyncListRemoteStateResponse) {
	t.Helper()
	authenticated := authContext()
	if skipSpecials {
		authenticated = withSetting(settingSkipSpecials)
	}
	var found []string
	for token := ""; ; {
		response, err := server.ListRemoteState(t.Context(), &pluginv1.WatchSyncListRemoteStateRequest{
			Context: authenticated, Cursor: cursor, PageToken: token, PageSize: 1,
			StateKinds: []pluginv1.WatchSyncRemoteStateKind{watchedKind},
		})
		if err != nil || response.GetFault() != nil {
			t.Fatalf("got %v, %v", response.GetFault(), err)
		}
		found = append(found, keys(response.GetItems())...)
		if token = response.GetNextPageToken(); token == "" {
			return found, response
		}
	}
}

func TestSpecialsAreNotImportedIfIgnored(t *testing.T) {
	fake := newFakeBetaSeries(t)
	show := seenShow(7, 4, 4)
	show.episodes[0].season, show.episodes[2].season = 0, 0
	show.episodes[2].date = nil // an ignored special causes no warning
	fake.shows = []*fakeShow{show}
	server := newTestServer(fake.URL)

	without, last := listWatched(t, server, "", true)
	if !slices.Equal(without, []string{"bs:episode:7002", "bs:episode:7004"}) || len(last.GetWarnings()) != 0 {
		t.Fatalf("got %v, %v", without, last.GetWarnings())
	}
	if again, _ := listWatched(t, server, last.GetNextCursor(), true); len(again) != 0 {
		t.Errorf("read again: %v", again)
	}

	// Once the option is off, the specials that were skipped are imported.
	with, last := listWatched(t, server, last.GetNextCursor(), false)
	if !slices.Equal(with, []string{"bs:episode:7001", "bs:episode:7002", "bs:episode:7004"}) || len(last.GetWarnings()) != 1 {
		t.Errorf("got %v, %v", with, last.GetWarnings())
	}
	if again, _ := listWatched(t, server, last.GetNextCursor(), false); len(again) != 0 {
		t.Errorf("read again: %v", again)
	}
	// Turning it on needs nothing more.
	server.now = func() time.Time { return connectedAt.Add(time.Hour) }
	if again, _ := listWatched(t, server, last.GetNextCursor(), true); len(again) != 0 {
		t.Errorf("read again: %v", again)
	}
}
