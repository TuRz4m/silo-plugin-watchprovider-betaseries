package provider

import (
	"net/url"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestEpisodeIsMarkedAlone(t *testing.T) {
	fake := newFakeBetaSeries(t)
	wantStatuses(t, apply(t, newTestServer(fake.URL), watchedEvent("1", "10414192")), applied)
	sent := fake.received(markEpisode)
	if len(sent) != 1 || sent[0].values.Get("id") != "501" {
		t.Fatalf("sent %v", sent)
	}
	// The default also marks every earlier episode.
	if sent[0].values.Get("bulk") != "false" {
		t.Error("bulk must be false")
	}
}

func TestMovieIsMarkedWithoutAlerts(t *testing.T) {
	fake := newFakeBetaSeries(t)
	wantStatuses(t, apply(t, newTestServer(fake.URL), movieEvent("1")), applied)
	sent := fake.received(markMovie)[0].values
	if sent.Get("id") != "901" || sent.Get("state") != "1" || sent.Get("mail") != "0" || sent.Get("twitter") != "0" {
		t.Fatalf("sent %v", sent)
	}
}

func TestWatchDatesAreInParisTime(t *testing.T) {
	for when, want := range map[string]string{
		"2026-07-01T20:00:00Z": "2026-07-01 22:00:00",
		"2026-12-31T23:30:00Z": "2027-01-01 00:30:00",
	} {
		occurred, err := time.Parse(time.RFC3339, when)
		if err != nil {
			t.Fatal(err)
		}
		fake := newFakeBetaSeries(t)
		episode, movie := watchedEvent("1", "2"), movieEvent("2")
		episode.OccurredAt, movie.OccurredAt = timestamppb.New(occurred), timestamppb.New(occurred)
		applyAs(t, newTestServer(fake.URL), withOldHistory(), episode, movie)
		if got := []string{fake.episodes["2"].date, fake.movies["tmdb_id=1003596"].date}; got[0] != want || got[1] != want {
			t.Errorf("%s was sent as %v, want %q", when, got, want)
		}
	}
}

func TestUndatedWatchIsSentWithoutADate(t *testing.T) {
	fake := newFakeBetaSeries(t)
	event := watchedEvent("1", "2")
	event.OccurredAt = nil
	applyAs(t, newTestServer(fake.URL), withOldHistory(), event)
	if fake.received(markEpisode)[0].values.Has("date") {
		t.Error("a date was invented")
	}
}

// Marking a watched title again would replace its date.
func TestWatchedTitlesAreLeftAlone(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.episodes["2"].watched = true
	fake.movies["imdb_id=tt21357150"].watched = true
	response := apply(t, newTestServer(fake.URL), watchedEvent("1", "2"), movieEvent("2"), watchedEvent("3", "3"), watchedEvent("4", "3"))
	wantStatuses(t, response, noChange, noChange, applied, noChange)
	if len(fake.received(markMovie)) != 0 || len(fake.received(markEpisode)) != 1 {
		t.Errorf("sent %v", fake.received(""))
	}
}

func TestEpisodesAreLookedUpTogether(t *testing.T) {
	fake := newFakeBetaSeries(t)
	apply(t, newTestServer(fake.URL), watchedEvent("1", "2"), watchedEvent("2", "3"), watchedEvent("3", "2"), watchedEvent("4", "4"))
	lookups := fake.received("GET /episodes/display")
	if len(lookups) != 1 || lookups[0].values.Get("thetvdb_id") != "2,2,3,4" {
		t.Fatalf("looked up %v", lookups)
	}
}

func TestOneUnknownEpisodeDoesNotHideTheOthers(t *testing.T) {
	events := []*pluginv1.WatchSyncEvent{watchedEvent("1", "2"), watchedEvent("2", "999"), watchedEvent("3", "3")}
	t.Run("left out of the answer", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		wantStatuses(t, apply(t, newTestServer(fake.URL), events...), applied, rejected, applied)
		if got := len(fake.received("GET /episodes/display")); got != 1 {
			t.Errorf("made %d lookups, want 1", got)
		}
	})
	t.Run("fails the whole lookup", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		fake.intercept = func(route string, values url.Values, n int) *answer {
			if route == "GET /episodes/display" && n == 1 {
				return &answer{500, "<html>"}
			}
			return nil
		}
		wantStatuses(t, apply(t, newTestServer(fake.URL), events...), applied, rejected, applied)
	})
	t.Run("alone", func(t *testing.T) {
		wantStatuses(t, apply(t, newTestServer(newFakeBetaSeries(t).URL), watchedEvent("1", "999")), rejected)
	})
}

func TestEpisodeWithoutTVDBIDIsFoundByNumber(t *testing.T) {
	event := watchedEvent("1", "")
	fake := newFakeBetaSeries(t)
	wantStatuses(t, apply(t, newTestServer(fake.URL), event), applied)
	if !fake.episodes["10414192"].watched {
		t.Error("the wrong episode was marked")
	}

	t.Run("wrong number in the answer", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		fake.numbered["72108/21/9"] = "10414192" // answers with episode 8
		fake.numbered["72108/20/8"] = "10414192" // answers with season 21
		otherNumber, otherSeason := watchedEvent("1", ""), watchedEvent("2", "")
		otherNumber.Media.EpisodeNumber, otherSeason.Media.SeasonNumber = 9, 20
		wantStatuses(t, apply(t, newTestServer(fake.URL), otherNumber, otherSeason), rejected, rejected)
		if len(fake.received(markEpisode)) != 0 {
			t.Error("an episode was marked by mistake")
		}
	})
	t.Run("no ID at all", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		bare := watchedEvent("1", "not-a-number")
		bare.Media.SeriesExternalIds = nil
		response := apply(t, newTestServer(fake.URL), bare)
		wantStatuses(t, response, rejected)
		if len(fake.received("")) != 0 || !strings.Contains(response.String(), "TVDB") {
			t.Errorf("got %v", response)
		}
	})
}

// BetaSeries may not have the TVDB ID of a new episode yet. If it has another
// ID at that number, the two sites count differently, and it is another episode.
func TestUnknownTVDBIDIsFoundByNumberOnlyWhenSafe(t *testing.T) {
	fake := newFakeBetaSeries(t)
	wantStatuses(t, apply(t, newTestServer(fake.URL), watchedEvent("1", "999")), rejected)
	if fake.episodes["10414192"].watched {
		t.Error("an episode with another TVDB ID was marked")
	}
	fake.episodes["10414192"].noTVDB = true
	wantStatuses(t, apply(t, newTestServer(fake.URL), watchedEvent("1", "999")), applied)
}

func TestMovieToWatchBecomesWatched(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.movies["imdb_id=tt21357150"].toWatch = true
	wantStatuses(t, apply(t, newTestServer(fake.URL), movieEvent("1")), applied)
}

func TestFailedMovieLookupIsNotAnUnknownMovie(t *testing.T) {
	for want, reply := range map[pluginv1.WatchSyncFaultCode]*answer{temporary: {503, ""}, badToken: apiError("2001")} {
		fake := newFakeBetaSeries(t)
		fake.intercept = func(string, url.Values, int) *answer { return reply }
		if got := apply(t, newTestServer(fake.URL), movieEvent("1")).GetFault().GetCode(); got != want {
			t.Errorf("fault = %v, want %v", got, want)
		}
	}
}

func TestMovieIsFoundByIMDbThenTMDB(t *testing.T) {
	t.Run("unknown IMDb ID", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		delete(fake.movies, "imdb_id=tt21357150")
		wantStatuses(t, apply(t, newTestServer(fake.URL), movieEvent("1")), applied)
	})
	t.Run("only a TMDB ID", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		event := movieEvent("1")
		delete(event.Media.ExternalIds, "imdb")
		wantStatuses(t, apply(t, newTestServer(fake.URL), event), applied)
	})
	t.Run("unknown", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		fake.movies = nil
		wantStatuses(t, apply(t, newTestServer(fake.URL), movieEvent("1")), rejected)
	})
	t.Run("no usable ID", func(t *testing.T) {
		fake := newFakeBetaSeries(t)
		event := movieEvent("1")
		event.Media.ExternalIds = map[string]string{"imdb": "21357150", "tmdb": "1&state=0"}
		wantStatuses(t, apply(t, newTestServer(fake.URL), event), rejected)
		if len(fake.received("")) != 0 {
			t.Error("BetaSeries was called")
		}
	})
}
