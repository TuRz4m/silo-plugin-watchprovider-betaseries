package provider

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

func episodeMedia() *pluginv1.WatchSyncMedia {
	return &pluginv1.WatchSyncMedia{
		MediaType:     pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE,
		Title:         "Heartless",
		ExternalIds:   map[string]string{"tvdb": "10414192"},
		SeriesTitle:   "NCIS",
		SeasonNumber:  21,
		EpisodeNumber: 8,
	}
}

func movieMedia() *pluginv1.WatchSyncMedia {
	return &pluginv1.WatchSyncMedia{
		MediaType:   pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE,
		Title:       "Avengers: Doomsday",
		Year:        2026,
		ExternalIds: map[string]string{"imdb": "tt21357150", "tmdb": "1003596"},
	}
}

func assertJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("payload is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("bad expectation: %v", err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("payload mismatch\n got: %s\nwant: %s", got, want)
	}
}

// The two expectations below are requests BetaSeries was seen to accept.
func TestBuildPayloadEpisodeMatchesAcceptedRequest(t *testing.T) {
	got, err := buildPayload(episodeMedia(), "PlexUser")
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, `{"event":"media.scrobble","user":true,"owner":true,
	 "Account":{"id":1,"thumb":"","title":"PlexUser"},
	 "Server":{"title":"Silo","uuid":"silo"},
	 "Player":{"local":true,"publicAddress":"127.0.0.1","title":"Silo","uuid":"silo"},
	 "Metadata":{"librarySectionType":"show","librarySectionID":1,"ratingKey":"1","key":"/library/metadata/1",
	 "parentRatingKey":"2","grandparentRatingKey":"3","type":"episode","title":"Heartless","grandparentTitle":"NCIS",
	 "parentTitle":"Season 21","parentIndex":21,"index":8,"Guid":[{"id":"tvdb://10414192"}]}}`)
}

func TestBuildPayloadMovieMatchesAcceptedRequest(t *testing.T) {
	got, err := buildPayload(movieMedia(), "PlexUser")
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, `{"event":"media.scrobble","user":true,"owner":true,
	 "Account":{"id":1,"thumb":"","title":"PlexUser"},
	 "Server":{"title":"Silo","uuid":"silo"},
	 "Player":{"local":true,"publicAddress":"127.0.0.1","title":"Silo","uuid":"silo"},
	 "Metadata":{"librarySectionType":"movie","librarySectionID":2,"ratingKey":"1","key":"/library/metadata/1",
	 "type":"movie","title":"Avengers: Doomsday","year":2026,"guid":"com.plexapp.agents.imdb://tt21357150?lang=en",
	 "Guid":[{"id":"imdb://tt21357150"},{"id":"tmdb://1003596"}]}}`)
}

func TestBuildPayloadKeepsSeasonZeroForSpecials(t *testing.T) {
	media := episodeMedia()
	media.SeasonNumber = 0
	got, err := buildPayload(media, "PlexUser")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"parentIndex":0`) {
		t.Fatalf("season 0 was dropped: %s", got)
	}
}

func TestBuildPayloadKeepsAccentsAndSymbolsReadable(t *testing.T) {
	media := episodeMedia()
	media.Title = "En plein cœur & <fin>"
	got, err := buildPayload(media, "Zoé")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"En plein cœur & <fin>", "Zoé"} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("payload lost %q: %s", want, got)
		}
	}
}

// Without a username set on BetaSeries, any name is accepted.
func TestBuildPayloadUsesSiloWithoutUsername(t *testing.T) {
	got, err := buildPayload(episodeMedia(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"Account":{"id":1,"thumb":"","title":"Silo"}`) {
		t.Fatalf("unexpected account: %s", got)
	}
}

func TestBuildPayloadMovieWithoutTMDBSendsOnlyIMDb(t *testing.T) {
	media := movieMedia()
	delete(media.ExternalIds, "tmdb")
	got, err := buildPayload(media, "PlexUser")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "tmdb://") {
		t.Fatalf("payload has an empty TMDB ID: %s", got)
	}
}

func TestBuildPayloadNamesTheMissingID(t *testing.T) {
	cases := []struct {
		name  string
		media *pluginv1.WatchSyncMedia
		ids   map[string]string
		want  string
	}{
		{"episode without TVDB", episodeMedia(), map[string]string{"tmdb": "1"}, "TVDB"},
		{"episode with malformed TVDB", episodeMedia(), map[string]string{"tvdb": "12?x"}, "TVDB"},
		{"episode with zero TVDB", episodeMedia(), map[string]string{"tvdb": "0"}, "TVDB"},
		{"movie without IMDb", movieMedia(), map[string]string{"tmdb": "1003596"}, "IMDb"},
		{"movie with malformed IMDb", movieMedia(), map[string]string{"imdb": "21357150"}, "IMDb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.media.ExternalIds = tc.ids
			_, err := buildPayload(tc.media, "PlexUser")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to name %s", err, tc.want)
			}
		})
	}
}

func TestBuildPayloadRejectsOtherMedia(t *testing.T) {
	series := &pluginv1.WatchSyncMedia{MediaType: pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES}
	for name, media := range map[string]*pluginv1.WatchSyncMedia{"series": series, "missing": nil} {
		t.Run(name, func(t *testing.T) {
			if _, err := buildPayload(media, "PlexUser"); err == nil {
				t.Fatal("unsupported media was accepted")
			}
		})
	}
}
