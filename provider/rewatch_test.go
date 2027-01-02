package provider

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// playedAt is a finished play at a time in Paris.
func playedAt(t *testing.T, id, tvdbID, parisTime string) *pluginv1.WatchSyncEvent {
	t.Helper()
	at, err := time.ParseInLocation(apiDateFormat, parisTime, betaSeriesZone)
	if err != nil {
		t.Fatal(err)
	}
	event := watchedEvent(id, tvdbID)
	event.OccurredAt = timestamppb.New(at)
	return event
}

func TestWhatToDoWithAPlay(t *testing.T) {
	const first = "2027-02-01 21:00:00"
	again := rewatches{total: 2, dates: []string{"2027-04-10 22:00:00", "2027-03-01 21:00:00"}} // not in order, like BetaSeries
	for _, tc := range []struct {
		name  string
		known title
		play  string
		want  watchStep
	}{
		{"never watched", title{}, "2027-05-01 20:00:00", markFirst},
		{"another day", title{watched: true, firstWatch: first}, "2027-02-02 20:00:00", addRewatch},
		{"after other rewatches", title{watched: true, firstWatch: first, rewatches: again}, "2027-05-01 20:00:00", addRewatch},
		{"between two rewatches", title{watched: true, firstWatch: first, rewatches: again}, "2027-03-15 20:00:00", addRewatch},

		{"the first watch itself", title{watched: true, firstWatch: first}, first, leaveAlone},
		{"the day of the first watch, later", title{watched: true, firstWatch: first}, "2027-02-01 23:59:00", leaveAlone},
		{"the day of the first watch, earlier", title{watched: true, firstWatch: first}, "2027-02-01 00:10:00", leaveAlone},
		{"the last rewatch itself", title{watched: true, firstWatch: first, rewatches: again}, "2027-04-10 22:00:00", leaveAlone},
		{"the day of an older rewatch", title{watched: true, firstWatch: first, rewatches: again}, "2027-03-01 08:00:00", leaveAlone},

		{"one play around midnight", title{watched: true, firstWatch: "2027-02-01 23:59:00"}, "2027-02-02 00:00:59", leaveAlone},
		{"two plays around midnight", title{watched: true, firstWatch: "2027-02-01 23:59:00"}, "2027-02-02 00:01:01", addRewatch},

		{"before the first watch", title{watched: true, firstWatch: first}, "2027-01-20 20:00:00", leaveAlone},
		{"first watch without a date", title{watched: true}, "2027-02-02 20:00:00", addRewatch},
		{"first watch with an unknown date", title{watched: true, firstWatch: "1970-01-01 01:00:00"}, "2027-02-02 20:00:00", addRewatch},
		{"old history", title{watched: true, firstWatch: "2020-02-01 21:00:00"}, "2026-12-31 20:00:00", leaveAlone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := &batch{conn: connection{connectedAt: connectedAt}, oldHistory: true, rewatches: true}
			event := playedAt(t, "1", "2", tc.play)
			if got := current.stepFor(tc.known, event); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			current.rewatches = false
			if got := current.stepFor(tc.known, event); got == addRewatch {
				t.Error("a rewatch is sent with the setting off")
			}
		})
	}
}

func TestAnUndatedPlayIsNotARewatch(t *testing.T) {
	current := &batch{conn: connection{connectedAt: connectedAt}, oldHistory: true, rewatches: true}
	event := watchedEvent("1", "2")
	event.OccurredAt = nil
	if got := current.stepFor(title{watched: true, firstWatch: "2027-02-01 21:00:00"}, event); got != leaveAlone {
		t.Errorf("got %v", got)
	}
	if got := current.stepFor(title{}, event); got != markFirst {
		t.Errorf("never watched: got %v", got)
	}
}

// The day is the one in Paris, and when the clocks go back, an hour happens
// twice there: BetaSeries gives both the same time.
func TestDaysAreThoseInParis(t *testing.T) {
	current := &batch{conn: connection{connectedAt: connectedAt}, rewatches: true}
	for _, tc := range []struct {
		first, play string // play is in UTC
		want        watchStep
	}{
		{"2027-07-02 00:10:00", "2027-07-01T22:30:00Z", leaveAlone}, // July 2 in Paris
		{"2027-07-01 12:00:00", "2027-07-01T22:30:00Z", addRewatch},
		{"2027-10-31 02:30:00", "2027-10-31T00:30:00Z", leaveAlone},
		{"2027-10-31 02:30:00", "2027-10-31T01:30:00Z", leaveAlone},
	} {
		at, err := time.Parse(time.RFC3339, tc.play)
		if err != nil {
			t.Fatal(err)
		}
		event := watchedEvent("1", "2")
		event.OccurredAt = timestamppb.New(at)
		if got := current.stepFor(title{watched: true, firstWatch: tc.first}, event); got != tc.want {
			t.Errorf("first %s, play %s: got %v, want %v", tc.first, tc.play, got, tc.want)
		}
	}
}

const (
	rewatchEpisode = "POST /episodes/rewatch"
	rewatchMovie   = "POST /movies/rewatch"
)

// newRewatcher has a club member's account where episode 2 and the movie were
// watched on February 1.
func newRewatcher(t *testing.T) (*fakeBetaSeries, *Server) {
	t.Helper()
	fake := newFakeBetaSeries(t)
	fake.clubMember = true
	for _, one := range []*fakeTitle{fake.episodes["2"], fake.movies["tmdb_id=1003596"]} {
		one.watched, one.date = true, "2027-02-01 21:00:00"
	}
	return fake, newTestServer(fake.URL)
}

func applyRewatches(t *testing.T, server *Server, events ...*pluginv1.WatchSyncEvent) *pluginv1.WatchSyncApplyEventsResponse {
	t.Helper()
	return applyAs(t, server, withSetting(settingSendRewatches), events...)
}

func movieAt(t *testing.T, id, parisTime string) *pluginv1.WatchSyncEvent {
	t.Helper()
	event := playedAt(t, id, "", parisTime)
	event.Media = movieMedia()
	return event
}

func TestRewatchesAreSent(t *testing.T) {
	fake, server := newRewatcher(t)
	playback := playedAt(t, "1", "2", "2027-07-01 22:00:05")
	playback.Operation, playback.Completed = scrobbleStop, true
	wantStatuses(t, applyRewatches(t, server, playback, movieAt(t, "2", "2027-03-01 20:30:40")), applied, applied)

	episode, movie := fake.episodes["2"], fake.movies["tmdb_id=1003596"]
	if !slices.Equal(episode.rewatches, []string{"2027-07-01 22:00:05"}) || !slices.Equal(movie.rewatches, []string{"2027-03-01 20:30:40"}) {
		t.Errorf("rewatches = %v, %v", episode.rewatches, movie.rewatches)
	}
	if episode.date != "2027-02-01 21:00:00" || movie.date != episode.date || len(fake.received(markEpisode))+len(fake.received(markMovie)) != 0 {
		t.Error("the first watch changed")
	}
	// The default also rewatches every earlier episode.
	if sent := fake.received(rewatchEpisode); len(sent) != 1 || sent[0].values.Get("bulk") != "false" {
		t.Errorf("sent %v", sent)
	}
}

func TestAnEpisodeFoundByNumberIsRewatched(t *testing.T) {
	fake, server := newRewatcher(t)
	fake.numbered["72108/21/8"] = "2"
	wantStatuses(t, applyRewatches(t, server, playedAt(t, "1", "", "2027-03-01 20:00:00"), playedAt(t, "2", "", "2027-02-01 23:00:00")), applied, noChange)
	if got := fake.episodes["2"].rewatches; len(got) != 1 {
		t.Errorf("rewatches = %v", got)
	}
}

// Silo sends an event again when it missed the answer, and may send a play both
// when it ends and from its history.
func TestAPlaySentTwiceIsOneRewatch(t *testing.T) {
	fake, server := newRewatcher(t)
	playback := playedAt(t, "scrobble", "2", "2027-03-01 20:00:00")
	playback.Operation, playback.Completed = scrobbleStop, true
	history := playedAt(t, "history", "2", "2027-03-01 20:00:01")
	movie := movieAt(t, "movie", "2027-03-01 20:00:00")
	wantStatuses(t, applyRewatches(t, server, playback, history, movie, movie), applied, noChange, applied, noChange)
	wantStatuses(t, applyRewatches(t, server, history, playback, movie), noChange, noChange, noChange)
	if got := len(fake.received(rewatchEpisode)) + len(fake.received(rewatchMovie)); got != 2 {
		t.Errorf("sent %d rewatches, want 2", got)
	}
}

// A finished play and the hourly sync may run at the same time.
func TestARewatchRecordedMeanwhileIsNotSentAgain(t *testing.T) {
	for route, event := range map[string]*pluginv1.WatchSyncEvent{
		"GET /episodes/display": playedAt(t, "1", "2", "2027-03-01 20:00:00"), "GET /movies/movie": movieAt(t, "1", "2027-03-01 20:00:00"),
	} {
		fake, server := newRewatcher(t)
		fake.intercept = func(called string, values url.Values, n int) *answer {
			if called != route || n > 1 {
				return nil
			}
			before := fake.answer(called, values)
			for _, one := range []*fakeTitle{fake.episodes["2"], fake.movies["tmdb_id=1003596"]} {
				one.rewatches = append(one.rewatches, "2027-03-01 20:00:00")
			}
			return before
		}
		wantStatuses(t, applyRewatches(t, server, event), noChange)
		if got := len(fake.received(rewatchEpisode)) + len(fake.received(rewatchMovie)); got != 0 {
			t.Errorf("%s: the rewatch was sent again", route)
		}
	}
}

func TestPlaysSentAtOnceAreOneRewatch(t *testing.T) {
	fake, server := newRewatcher(t)
	// Slow readings overlap, unless each one waits for the rewatch before it.
	server.api.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		response, err := http.DefaultTransport.RoundTrip(r)
		if r.URL.Query().Has("id") {
			time.Sleep(20 * time.Millisecond)
		}
		return response, err
	})}
	event := playedAt(t, "1", "2", "2027-03-01 20:00:00")
	var calls sync.WaitGroup
	for range 8 {
		calls.Go(func() { applyRewatches(t, server, event) })
	}
	calls.Wait()
	if got := fake.episodes["2"].rewatches; len(got) != 1 {
		t.Errorf("rewatches = %v", got)
	}
}

func TestPlaysOfANewTitleInOneBatch(t *testing.T) {
	fake, server := newRewatcher(t)
	response := applyRewatches(t, server, playedAt(t, "1", "3", "2027-03-01 20:00:00"), playedAt(t, "2", "3", "2027-03-01 23:00:00"), playedAt(t, "3", "3", "2027-03-02 20:00:00"))
	wantStatuses(t, response, applied, noChange, applied)
	if got := fake.episodes["3"]; got.date != "2027-03-01 20:00:00" || !slices.Equal(got.rewatches, []string{"2027-03-02 20:00:00"}) {
		t.Errorf("got %+v", got)
	}
}

func TestRewatchesAreOnlySentOnRequest(t *testing.T) {
	fake, server := newRewatcher(t)
	wantStatuses(t, apply(t, server, playedAt(t, "1", "2", "2027-03-01 20:00:00"), movieAt(t, "2", "2027-03-01 20:00:00")), noChange, noChange)
	if got := len(fake.received("")); got != 2 {
		t.Errorf("made %d calls, want the 2 lookups", got)
	}
}

func TestOldHistoryIsNotRewatched(t *testing.T) {
	fake, server := newRewatcher(t)
	fake.episodes["2"].date = "2020-02-01 21:00:00"
	authenticated := withSetting(settingSendRewatches)
	authenticated.ConnectionSettings[settingSendOldHistory] = "true"
	wantStatuses(t, applyAs(t, server, authenticated, playedAt(t, "1", "2", "2026-06-01 20:00:00")), noChange)
	if got := fake.episodes["2"].rewatches; len(got) != 0 {
		t.Errorf("rewatches = %v", got)
	}
}

func TestIgnoredSpecialsAreNotRewatched(t *testing.T) {
	_, server := newRewatcher(t)
	special := playedAt(t, "1", "2", "2027-03-01 20:00:00")
	special.Media.SeasonNumber = 0
	wantStatuses(t, applyRewatches(t, server, special), applied)
	authenticated := withSetting(settingSendRewatches)
	authenticated.ConnectionSettings[settingSkipSpecials] = "true"
	special.OccurredAt = timestamppb.New(connectedAt.AddDate(1, 0, 0))
	wantStatuses(t, applyAs(t, server, authenticated, special), noChange)
}

// Others get nothing but their first watches: Silo would not show them why.
func TestRewatchesAreForClubMembers(t *testing.T) {
	fake, server := newRewatcher(t)
	fake.clubMember = false
	response := applyRewatches(t, server, playedAt(t, "1", "2", "2027-03-01 20:00:00"), movieAt(t, "2", "2027-03-01 20:00:00"), playedAt(t, "3", "3", "2027-03-01 20:00:00"))
	wantStatuses(t, response, noChange, noChange, applied)
	if got := len(fake.received(rewatchEpisode)) + len(fake.received(rewatchMovie)); got != 1 {
		t.Errorf("asked %d times, want 1", got)
	}
}

func TestFailedRewatchesAreSentLater(t *testing.T) {
	for name, tc := range map[string]struct {
		route string
		reply *answer
		want  []pluginv1.WatchSyncApplyStatus
		fault pluginv1.WatchSyncFaultCode
	}{
		"error":          {rewatchEpisode, &answer{500, ""}, []pluginv1.WatchSyncApplyStatus{retry, applied}, noFaultCode},
		"time out":       {rewatchEpisode, &answer{504, ""}, []pluginv1.WatchSyncApplyStatus{retry, applied}, noFaultCode},
		"unknown error":  {rewatchEpisode, apiError("9999"), []pluginv1.WatchSyncApplyStatus{retry, applied}, noFaultCode},
		"slow down":      {rewatchEpisode, &answer{429, ""}, nil, rateLimited},
		"refused token":  {rewatchEpisode, apiError("2001"), nil, badToken},
		"second reading": {"GET /episodes/display", &answer{504, ""}, []pluginv1.WatchSyncApplyStatus{retry, applied}, noFaultCode},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newRewatcher(t)
			fake.intercept = func(route string, values url.Values, n int) *answer {
				if route == tc.route && (route == rewatchEpisode || values.Has("id")) {
					return tc.reply
				}
				return nil
			}
			events := []*pluginv1.WatchSyncEvent{playedAt(t, "1", "2", "2027-03-01 20:00:00"), playedAt(t, "2", "3", "2027-03-01 20:00:00")}
			response := applyRewatches(t, server, events...)
			if tc.fault != noFaultCode {
				if response.GetFault().GetCode() != tc.fault {
					t.Fatalf("got %v", response)
				}
				return
			}
			wantStatuses(t, response, tc.want...)
			fake.intercept = nil
			wantStatuses(t, applyRewatches(t, server, events...), applied, noChange)
		})
	}
}

// An odd value must not stop the title's first watch from being sent.
func TestOddPlayDatesAreIgnored(t *testing.T) {
	for _, user := range []string{
		`"seen_date":null,"rewatch":null`, `"seen_date":false,"rewatch":[]`, `"seen_date":5,"rewatch":{"total":"1","dates":{}}`, `"rewatch":"x"`,
	} {
		fake, server := newRewatcher(t)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			switch route {
			case "GET /episodes/display":
				return &answer{200, `{"episodes":[{"id":503,"thetvdb_id":3,"user":{"seen":false,` + user + `}}],"errors":[]}`}
			case "GET /movies/movie":
				return &answer{200, `{"movie":{"id":901,"user":{"status":0,` + strings.Replace(user, "seen_date", "date", 1) + `}},"errors":[]}`}
			}
			return nil
		}
		wantStatuses(t, applyRewatches(t, server, playedAt(t, "1", "3", "2027-03-01 20:00:00"), movieAt(t, "2", "2027-03-01 20:00:00")), applied, applied)
	}
}

// The next import gives the rewatch the time it was sent with: Silo then knows its
// own play, and another server adds it once.
func TestARewatchComesBackWithItsDate(t *testing.T) {
	fake, _ := newRewatcher(t)
	fake.shows = []*fakeShow{seenShow(7, 2, 3)}
	fake.watchedMovies = []fakeWatch{seenMovie(9)}
	server := newTestServer(fake.URL)
	_, last, _ := syncWatched(t, server, "", 50)

	episode, movie := playedAt(t, "1", "70001", "2027-07-01 22:00:05"), movieAt(t, "2", "2027-03-01 20:30:40")
	movie.Media.ExternalIds = map[string]string{"tmdb": "5009"}
	wantStatuses(t, applyRewatches(t, server, episode, movie), applied, applied)

	items, last, _ := syncWatched(t, server, last.GetNextCursor(), 50)
	found := map[string]*pluginv1.WatchSyncRemoteWatchedState{}
	for _, item := range items {
		found[item.GetProviderItemKey()] = item.GetWatched()
	}
	for key, event := range map[string]*pluginv1.WatchSyncEvent{"bs:episode:7001": episode, "bs:movie:9": movie} {
		if got := found[key]; got.GetPlayCount() != 2 || !got.GetLastWatchedAt().AsTime().Equal(event.GetOccurredAt().AsTime()) {
			t.Errorf("%s came back as %v", key, got)
		}
	}
	if again, _, _ := syncWatched(t, server, last.GetNextCursor(), 50); len(again) != 0 {
		t.Errorf("read again: %v", keys(again))
	}
}

// With a token refused just now, BetaSeries says that nothing is watched.
func TestATitleNoLongerWatchedKeepsItsRewatch(t *testing.T) {
	for reading, want := range map[string]pluginv1.WatchSyncApplyStatus{
		`{"episodes":[{"id":502,"user":{"seen":false}}],"errors":[]}`: retry,
		`{"episodes":[],"errors":[{"code":4001,"text":""}]}`:          retry,
		"": retry, // HTTP 400
	} {
		fake, server := newRewatcher(t)
		fake.intercept = func(route string, values url.Values, _ int) *answer {
			if route == "GET /episodes/display" && values.Has("id") {
				if reading == "" {
					return apiError("4001")
				}
				return &answer{200, reading}
			}
			return nil
		}
		wantStatuses(t, applyRewatches(t, server, playedAt(t, "1", "2", "2027-03-01 20:00:00"), playedAt(t, "2", "3", "2027-03-01 20:00:00")), want, applied)
		if got := len(fake.received(rewatchEpisode)); got != 0 {
			t.Errorf("%s: sent %d rewatches", reading, got)
		}
	}
}

// Without all the dates, a play sent again would not be recognized.
func TestRewatchesWithoutReadableDatesAreLeftAlone(t *testing.T) {
	for rewatch, want := range map[string]pluginv1.WatchSyncApplyStatus{
		`{"total":1,"dates":{"1":"2027-02-10 20:00:00"}}`: noChange,
		`{"total":2,"dates":["2027-02-10 20:00:00"]}`:     noChange,
		`{"total":"1","dates":["2027-02-10 20:00:00"]}`:   applied,
		`{"total":null,"dates":["2027-02-10 20:00:00"]}`:  applied,
	} {
		fake, server := newRewatcher(t)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			if route != "GET /episodes/display" {
				return nil
			}
			return &answer{200, `{"episodes":[{"id":502,"thetvdb_id":2,"user":{"seen":true,"seen_date":"2027-02-01 21:00:00","rewatch":` + rewatch + `}}],"errors":[]}`}
		}
		wantStatuses(t, applyRewatches(t, server, playedAt(t, "1", "2", "2027-03-01 20:00:00")), want)
	}
}

// For a single ID, BetaSeries answers with an episode instead of a list.
func TestEpisodeIsReadAgainInEitherFormat(t *testing.T) {
	fake, server := newRewatcher(t)
	fake.intercept = func(route string, values url.Values, _ int) *answer {
		if route != "GET /episodes/display" || !values.Has("id") {
			return nil
		}
		return &answer{200, `{"episode":{"id":502,"thetvdb_id":2,"user":{"seen":true,"seen_date":"2027-02-01 21:00:00","rewatch":{"total":0,"dates":[]}}},"errors":[]}`}
	}
	wantStatuses(t, applyRewatches(t, server, playedAt(t, "1", "2", "2027-03-01 20:00:00")), applied)
}

// The title was found a moment ago, so an answer without it is a passing error.
func TestRewatchWaitsIfTheTitleCannotBeReadAgain(t *testing.T) {
	for name, c := range map[string]struct {
		route, body string
		event       *pluginv1.WatchSyncEvent
	}{
		"episode": {"GET /episodes/display", `{"episodes":[],"errors":[{"code":0}]}`, playedAt(t, "1", "2", "2027-03-01 20:00:00")},
		"movie":   {"GET /movies/movie", `{"movie":{},"errors":[]}`, movieAt(t, "1", "2027-03-01 20:00:00")},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newRewatcher(t)
			fake.intercept = func(route string, values url.Values, _ int) *answer {
				if route == c.route && values.Has("id") {
					return &answer{200, c.body}
				}
				return nil
			}
			wantStatuses(t, applyRewatches(t, server, c.event), retry)
			fake.intercept = nil
			wantStatuses(t, applyRewatches(t, server, c.event), applied)
		})
	}
}
