package provider

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	markOne     = "POST /episodes/watched 7003"
	archiveShow = "POST /shows/archive 7"
	restoreShow = "DELETE /shows/archive 7"
)

// newLastEpisode has the show 7, which is over, with only its third and last
// episode left.
func newLastEpisode(t *testing.T) (*fakeBetaSeries, *Server, *fakeShow) {
	t.Helper()
	fake := newFakeBetaSeries(t)
	show := seenShow(7, 2, 3)
	show.status = "Ended"
	fake.shows = []*fakeShow{show}
	return fake, newTestServer(fake.URL), show
}

func lastEpisode() *pluginv1.WatchSyncEvent { return watchedEvent("1", "70003") }

func TestAFinishedShowIsArchived(t *testing.T) {
	special := fakeWatch{id: 7900, tvdbID: 79000, season: 0, number: 1}
	hidden := fakeWatch{id: 7901, tvdbID: 79010, season: 1, number: 4, hidden: true}
	for name, more := range map[string][]fakeWatch{"alone": nil, "a special is left": {special}, "a hidden one is left": {hidden}} {
		t.Run(name, func(t *testing.T) {
			fake, server, show := newLastEpisode(t)
			show.episodes = append(show.episodes, more...)
			wantStatuses(t, applyAs(t, server, withSettings(settingArchiveFinished), lastEpisode()), applied)
			if sent := writes(fake); sent != markOne+", "+archiveShow {
				t.Errorf("sent %q", sent)
			}
		})
	}
}

func TestAShowIsNotArchived(t *testing.T) {
	archiving := withSettings(settingArchiveFinished)
	old := lastEpisode()
	old.OccurredAt = timestamppb.New(connectedAt.Add(-time.Hour))
	for name, test := range map[string]struct {
		change   func(*fakeBetaSeries, *fakeShow)
		settings *pluginv1.WatchSyncAuthenticatedContext
		event    *pluginv1.WatchSyncEvent
		want     pluginv1.WatchSyncApplyStatus
		sent     string
	}{
		"setting off":    {settings: withSettings(settingFollowArchives), sent: markOne},
		"going on":       {change: func(_ *fakeBetaSeries, show *fakeShow) { show.status = "Continuing" }, sent: markOne},
		"unknown status": {change: func(_ *fakeBetaSeries, show *fakeShow) { show.status = "Paused" }, sent: markOne},
		"no status": {change: func(fake *fakeBetaSeries, _ *fakeShow) {
			fake.replace("GET /shows/display", `"status":"Ended"`, `"status":null`)
		}, sent: markOne},
		"no count": {change: func(fake *fakeBetaSeries, _ *fakeShow) {
			fake.replace("GET /shows/display", `"remaining":0`, `"remaining":null`)
		}, sent: markOne},
		"an episode is left": {change: func(_ *fakeBetaSeries, show *fakeShow) { show.episodes[0].seen = false }, sent: markOne},
		"one has not aired": {change: func(_ *fakeBetaSeries, show *fakeShow) {
			show.episodes = append(show.episodes, fakeWatch{id: 7902, season: 1, number: 4, unaired: true})
		}, sent: markOne},
		"already archived": {change: func(_ *fakeBetaSeries, show *fakeShow) { show.archived = true }, sent: markOne},
		"no episode listed": {change: func(fake *fakeBetaSeries, _ *fakeShow) {
			fake.reply("GET /shows/episodes", 200, `{"episodes":[],"errors":[]}`)
		}, sent: markOne},
		"episodes with an error": {change: func(fake *fakeBetaSeries, _ *fakeShow) {
			fake.reply("GET /shows/episodes", 200, `{"episodes":[{"id":7001,"season":1,"episode":1,"user":{"seen":true}}],"errors":[{"code":0}]}`)
		}, sent: markOne},
		"an odd season": {change: func(fake *fakeBetaSeries, _ *fakeShow) {
			fake.reply("GET /shows/episodes", 200, `{"episodes":[{"season":1,"user":{"seen":true}},{"season":null,"user":{"seen":false}}],"errors":[]}`)
		}, sent: markOne},
		"old history": {settings: withSettings(settingArchiveFinished, settingSendOldHistory), event: old, sent: markOne},
		"seen before": {change: func(_ *fakeBetaSeries, show *fakeShow) { show.episodes[2].seen = true }, want: noChange},
		"a special": {change: func(_ *fakeBetaSeries, show *fakeShow) {
			show.episodes[2].seen = true
			show.episodes = append(show.episodes, fakeWatch{id: 7900, tvdbID: 79000})
		}, event: specialEvent("1", "79000"), sent: "POST /episodes/watched 7900"},
		"show not given": {change: func(fake *fakeBetaSeries, _ *fakeShow) {
			fake.replace("GET /episodes/display", `"show":{`, `"other":{`)
		}, sent: markOne},
		"odd show": {change: func(fake *fakeBetaSeries, _ *fakeShow) {
			fake.replace("GET /episodes/display", `"show":{`, `"show":[],"other":{`)
		}, sent: markOne},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server, show := newLastEpisode(t)
			if test.change != nil {
				test.change(fake, show)
			}
			settings, event, want := test.settings, test.event, applied
			if settings == nil {
				settings = archiving
			}
			if event == nil {
				event = lastEpisode()
			}
			if test.want == noChange {
				want = noChange
			}
			wantStatuses(t, applyAs(t, server, settings, event), want)
			if sent := writes(fake); sent != test.sent {
				t.Errorf("sent %q, want %q", sent, test.sent)
			}
		})
	}
}

// Watching the last episode again says nothing about wanting the show archived, or
// not.
func TestARewatchDoesNotArchive(t *testing.T) {
	for _, isArchived := range []bool{false, true} {
		fake, server, show := newLastEpisode(t)
		fake.clubMember = true
		show.episodes[2].seen, show.archived = true, isArchived
		settings := withSettings(settingArchiveFinished, settingFollowArchives, settingSendRewatches)
		wantStatuses(t, applyAs(t, server, settings, lastEpisode()), applied)
		if sent := writes(fake); sent != "POST /episodes/rewatch 7003" {
			t.Errorf("archived before: %v, sent %q", isArchived, sent)
		}
	}
}

func TestAStatusMissingFromTheEpisodeIsReadFromTheShow(t *testing.T) {
	fake, server, _ := newLastEpisode(t)
	fake.replace("GET /episodes/display", `"status":"Ended"`, `"status":null`)
	old := lastEpisode() // not recent, so only its status makes it worth a look
	old.OccurredAt = timestamppb.New(connectedAt.Add(time.Minute))
	server.now = func() time.Time { return connectedAt.Add(time.Hour) }
	wantStatuses(t, applyAs(t, server, withSettings(settingArchiveFinished), old), applied)
	if sent := writes(fake); sent != markOne+", "+archiveShow {
		t.Errorf("sent %q", sent)
	}
}

// Silo would send a play again that was sent already.
func TestAFailedArchiveKeepsThePlay(t *testing.T) {
	for _, route := range []string{"GET /shows/display", "GET /shows/episodes", "POST /shows/archive"} {
		for _, status := range []int{400, 401, 429, 500, 503} {
			fake, server, _ := newLastEpisode(t)
			fake.reply(route, status, "")
			wantStatuses(t, applyAs(t, server, withSettings(settingArchiveFinished), lastEpisode()), applied)
		}
	}
}

func TestABatchChecksEachShowOnce(t *testing.T) {
	fake, server, show := newLastEpisode(t)
	show.episodes[0].seen, show.episodes[1].seen = false, false
	events := []*pluginv1.WatchSyncEvent{watchedEvent("1", "70001"), watchedEvent("2", "70002"), watchedEvent("3", "70003")}
	wantStatuses(t, applyAs(t, server, withSettings(settingArchiveFinished), events...), applied, applied, applied)
	if checks := len(fake.received("GET /shows/display")); checks != 1 || !show.archived {
		t.Errorf("%d checks, archived: %v, want one check and the show archived", checks, show.archived)
	}
}

// One show that fails must not keep the others from being archived, unless
// BetaSeries itself is the problem.
func TestOneShowDoesNotStopTheOthers(t *testing.T) {
	for status, wantOther := range map[int]bool{500: true, 429: false, 503: false} {
		fake, server, _ := newLastEpisode(t)
		other := seenShow(8, 0, 1)
		other.status = "Ended"
		fake.shows = append(fake.shows, other)
		fake.intercept = func(route string, values url.Values, _ int) *answer {
			if route == "GET /shows/display" && values.Get("id") == "7" {
				return &answer{status, ""}
			}
			return nil
		}
		wantStatuses(t, applyAs(t, server, withSettings(settingArchiveFinished), lastEpisode(), watchedEvent("2", "80001")), applied, applied)
		if other.archived != wantOther {
			t.Errorf("after %d, the other show is archived: %v, want %v", status, other.archived, wantOther)
		}
	}
}

func TestALateBatchChecksNoShow(t *testing.T) {
	fake, server, _ := newLastEpisode(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "POST /episodes/watched" {
			server.now = func() time.Time { return connectedAt.Add(batchBudget) }
		}
		return nil
	}
	wantStatuses(t, applyAs(t, server, withSettings(settingArchiveFinished), lastEpisode()), applied)
	if sent := writes(fake); sent != markOne {
		t.Errorf("sent %q", sent)
	}
}

// A show that is being watched again has nothing to do in the archives, where it
// would count as abandoned.
func TestWatchingAnArchivedShowTakesItOut(t *testing.T) {
	following := withSettings(settingFollowArchives)
	for name, test := range map[string]struct {
		settings *pluginv1.WatchSyncAuthenticatedContext
		age      time.Duration
		itself   bool
		want     string
	}{
		"just now":                 {following, 0, false, ", " + restoreShow},
		"only finished ones":       {withSettings(settingArchiveFinished), 0, false, ", " + restoreShow},
		"some time ago":            {following, 12 * time.Minute, false, ""},
		"both settings off":        {authContext(), 0, false, ""},
		"BetaSeries did it itself": {following, 0, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server, show := newLastEpisode(t)
			show.archived, show.episodes[0].seen, show.status, fake.unarchivesOnWatch = true, false, "Continuing", test.itself
			server.now = func() time.Time { return connectedAt.Add(test.age) }
			wantStatuses(t, applyAs(t, server, test.settings, lastEpisode()), applied)
			if sent := writes(fake); sent != markOne+test.want {
				t.Errorf("sent %q, want %q", sent, markOne+test.want)
			}
		})
	}
}

// With both settings off, the plugin asks BetaSeries nothing more than before.
func TestNoShowIsCheckedByDefault(t *testing.T) {
	fake, server, _ := newLastEpisode(t)
	wantStatuses(t, apply(t, server, lastEpisode()), applied)
	var asked []string
	for _, request := range fake.received("") {
		asked = append(asked, request.route)
	}
	if got := strings.Join(asked, ", "); got != "GET /episodes/display, POST /episodes/watched" {
		t.Errorf("asked %s", got)
	}
}

// reply answers a route in place of the API.
func (f *fakeBetaSeries) reply(route string, status int, body string) {
	f.intercept = func(asked string, _ url.Values, _ int) *answer {
		if asked == route {
			return &answer{status, body}
		}
		return nil
	}
}

// replace changes a text in the answers of a route.
func (f *fakeBetaSeries) replace(route, old, now string) {
	f.intercept = func(asked string, values url.Values, _ int) *answer {
		if asked != route {
			return nil
		}
		usual := f.answer(route, values)
		if !strings.Contains(usual.body, old) {
			panic(strconv.Quote(old) + " is not in " + usual.body)
		}
		return &answer{usual.status, strings.ReplaceAll(usual.body, old, now)}
	}
}

// The step after the plays must not undo what Silo asked for after them.
func TestTheLastChangeOfABatchWins(t *testing.T) {
	following := withSettings(settingFollowArchives, settingArchiveFinished)
	drop := dropEvent(markDropped, "1007")
	remove := favoriteEvent(removeFromWatchlist, seriesType, "", map[string]string{"tvdb": "1007"})
	for name, test := range map[string]struct {
		events []*pluginv1.WatchSyncEvent
		want   bool // archived
	}{
		"watched, then abandoned":          {[]*pluginv1.WatchSyncEvent{lastEpisode(), drop}, true},
		"abandoned, then watched":          {[]*pluginv1.WatchSyncEvent{drop, lastEpisode()}, false},
		"watched, then taken off the list": {[]*pluginv1.WatchSyncEvent{lastEpisode(), remove}, true},
	} {
		for _, wasArchived := range []bool{false, true} {
			fake, server, show := newLastEpisode(t)
			show.status, show.episodes[0].seen, show.archived = "Continuing", false, wasArchived
			applyAs(t, server, following, test.events...)
			if show.archived != test.want {
				t.Errorf("%s, archived before: %v: archived is now %v, sent %q", name, wasArchived, show.archived, writes(fake))
			}
		}
	}
}
