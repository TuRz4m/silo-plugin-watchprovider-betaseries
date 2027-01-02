package provider

import (
	"net/url"
	"slices"
	"testing"
)

// BetaSeries can answer with an error and no data for titles that it knows. Silo
// never sends a refused play again, so that must not count as an unknown title.

func TestEpisodeMissingFromTheLookupIsFoundByItsNumber(t *testing.T) {
	fake, server := newRewatcher(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		switch route {
		case "GET /episodes/display":
			return &answer{200, `{"episodes":[],"errors":[{"code":0}]}`}
		case "GET /shows/episodes":
			return &answer{200, `{"episodes":[{"id":503,"thetvdb_id":3,"season":1,"episode":1,"user":{"seen":false}}],"errors":[]}`}
		}
		return nil
	}
	event := playedAt(t, "1", "3", "2027-03-01 20:00:00")
	event.Media.SeriesExternalIds = map[string]string{"tvdb": "1001"}
	event.Media.SeasonNumber, event.Media.EpisodeNumber = 1, 1
	wantStatuses(t, apply(t, server, event), applied)
	if sent := fake.received(markEpisode); len(sent) != 1 || sent[0].values.Get("id") != "503" {
		t.Errorf("sent %v, want episode 503", sent)
	}
}

func TestMovieMissingFromTheAnswerIsSentLater(t *testing.T) {
	for _, body := range []string{`{"movie":{},"errors":[]}`, `{"errors":[{"code":0}]}`} {
		fake, server := newRewatcher(t)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			if route == "GET /movies/movie" {
				return &answer{200, body}
			}
			return nil
		}
		wantStatuses(t, applyRewatches(t, server, movieAt(t, "1", "2027-03-01 20:00:00")), retry)
		fake.intercept = nil
		wantStatuses(t, applyRewatches(t, server, movieAt(t, "1", "2027-03-01 20:00:00")), applied)
	}
}

func TestMoviesWithAnErrorAreReadAgain(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.shows, fake.watchedMovies = nil, []fakeWatch{seenMovie(1), seenMovie(2)}
	server := newTestServer(fake.URL)
	calls := 0
	fake.intercept = func(route string, values url.Values, _ int) *answer {
		if route == "GET /movies/member" && values.Get("state") == "1" {
			if calls++; calls == 2 { // after the summary
				return &answer{200, `{"movies":[],"errors":[{"code":0}]}`}
			}
		}
		return nil
	}
	_, last, _ := syncWatched(t, server, "", 50)
	if calls < 2 || len(last.GetWarnings()) != 1 {
		t.Errorf("%d calls, warnings = %q", calls, last.GetWarnings())
	}
	items, _, _ := syncWatched(t, server, last.GetNextCursor(), 50)
	if got := keys(items); !slices.Equal(got, []string{"bs:movie:1", "bs:movie:2"}) {
		t.Errorf("next sync = %v, want both movies", got)
	}
}

func TestShowMissingFromTheAnswerIsSentLater(t *testing.T) {
	for _, body := range []string{`{"show":{},"errors":[]}`, `{"errors":[{"code":0}]}`} {
		fake, server := newAccount(t)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			if route == "GET /shows/display" {
				return &answer{200, body}
			}
			return nil
		}
		event := favoriteEvent(addFavorite, seriesType, "tvdb:1001", nil)
		wantStatuses(t, apply(t, server, event), retry)
		fake.intercept = nil
		wantStatuses(t, apply(t, server, event), applied)
	}
}
