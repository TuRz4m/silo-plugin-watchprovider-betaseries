package provider

import (
	"net/url"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	markDropped   = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_DROPPED
	unmarkDropped = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_UNMARK_DROPPED
)

func withSettings(keys ...string) *pluginv1.WatchSyncAuthenticatedContext {
	authenticated := authContext()
	authenticated.ConnectionSettings = map[string]string{}
	for _, key := range keys {
		authenticated.ConnectionSettings[key] = "true"
	}
	return authenticated
}

func dropEvent(operation pluginv1.WatchSyncOperation, tvdbID string) *pluginv1.WatchSyncEvent {
	return favoriteEvent(operation, seriesType, "", map[string]string{"tvdb": tvdbID})
}

func TestDropsAreSent(t *testing.T) {
	for name, test := range map[string]struct {
		event *pluginv1.WatchSyncEvent
		want  pluginv1.WatchSyncApplyStatus
		sent  string
	}{
		"drop a show":                {dropEvent(markDropped, "1002"), applied, "POST /shows/archive 2"},
		"drop a show never started":  {dropEvent(markDropped, "1001"), applied, "POST /shows/archive 1"},
		"drop by our key":            {favoriteEvent(markDropped, seriesType, "bs:show:2", nil), applied, "POST /shows/archive 2"},
		"drop by the TMDB ID":        {favoriteEvent(markDropped, seriesType, "", map[string]string{"tmdb": "2002"}), applied, "POST /shows/archive 2"},
		"drop an archived show":      {dropEvent(markDropped, "1003"), applied, "POST /shows/archive 3"},
		"drop a show outside":        {dropEvent(markDropped, "1005"), applied, "POST /shows/show 5, POST /shows/archive 5"},
		"drop an unknown show":       {dropEvent(markDropped, "1009"), noChange, ""},
		"drop with only a TMDB ID":   {favoriteEvent(markDropped, seriesType, "", map[string]string{"tmdb": "9"}), noChange, ""},
		"drop without an ID":         {favoriteEvent(markDropped, seriesType, "", nil), noChange, ""},
		"undo the drop of a show":    {dropEvent(unmarkDropped, "1003"), applied, "DELETE /shows/archive 3"},
		"undo a show not archived":   {dropEvent(unmarkDropped, "1002"), noChange, ""},
		"undo a show outside":        {dropEvent(unmarkDropped, "1005"), noChange, ""},
		"undo an unknown show":       {dropEvent(unmarkDropped, "1009"), noChange, ""},
		"undo without an ID":         {favoriteEvent(unmarkDropped, seriesType, "", nil), noChange, ""},
		"drop a movie, which is odd": {favoriteEvent(markDropped, movieType, "tmdb:5001", nil), rejected, ""},
		"undo an episode, also odd":  {favoriteEvent(unmarkDropped, episodeType, "tvdb:2", nil), rejected, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newAccount(t)
			wantStatuses(t, applyAs(t, server, withSettings(settingFollowArchives), test.event), test.want)
			if sent := writes(fake); sent != test.sent {
				t.Errorf("sent %q, want %q", sent, test.sent)
			}
		})
	}
}

// Silo syncs dropped shows unless told otherwise, so these events come to every
// profile. A refusal would show an error each hour.
func TestDropsAreNotSentByDefault(t *testing.T) {
	fake, server := newAccount(t)
	wantStatuses(t, apply(t, server, dropEvent(markDropped, "1002"), dropEvent(unmarkDropped, "1003")), noChange, noChange)
	if asked := fake.received(""); len(asked) != 0 {
		t.Errorf("asked BetaSeries %v, want nothing", asked)
	}
}

func TestAnUndoKeepsAFinishedShowArchived(t *testing.T) {
	for name, test := range map[string]struct {
		settings []string
		status   string
		want     pluginv1.WatchSyncApplyStatus
	}{
		"finished shows are archived":     {[]string{settingFollowArchives, settingArchiveFinished}, "Ended", noChange},
		"finished shows are not archived": {[]string{settingFollowArchives}, "Ended", applied},
		"not over":                        {[]string{settingFollowArchives, settingArchiveFinished}, "Continuing", applied},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newAccount(t)
			fake.shows[2] = seenShow(3, 2, 2)
			fake.shows[2].archived, fake.shows[2].status = true, test.status
			wantStatuses(t, applyAs(t, server, withSettings(test.settings...), dropEvent(unmarkDropped, "1003")), test.want)
			if isArchived := test.want == noChange; fake.shows[2].archived != isArchived {
				t.Errorf("archived: %v, want %v", fake.shows[2].archived, isArchived)
			}
		})
	}
}

// Another server may still offer a show that was archived when it was finished. A
// new date in the archives tells it that the show is now abandoned.
func TestADropOfAnArchivedShowIsDatedAgain(t *testing.T) {
	for left, want := range map[int]string{0: "", 1: "POST /shows/archive 3"} {
		fake, server := newAccount(t)
		fake.shows[2] = seenShow(3, 2, 2+left)
		fake.shows[2].archived, fake.shows[2].status = true, "Ended"
		applyAs(t, server, withSettings(settingFollowArchives), dropEvent(markDropped, "1003"))
		if sent := writes(fake); sent != want {
			t.Errorf("%d left: sent %q, want %q", left, sent, want)
		}
	}
}

func TestAShowThatCannotBeAddedIsNotArchived(t *testing.T) {
	fake, server := newAccount(t)
	fake.reply("POST /shows/show", 500, "")
	wantStatuses(t, applyAs(t, server, withSettings(settingFollowArchives), dropEvent(markDropped, "1005")), retry)
	if sent := fake.received("POST /shows/archive"); len(sent) != 0 {
		t.Errorf("sent %v", sent)
	}
}

// Silo takes "no change" for settled and never sends the drop again.
func TestADropWaitsForAReliableAnswer(t *testing.T) {
	following := withSettings(settingFollowArchives)
	for name, intercept := range map[string]func(string) *answer{
		"list with an error": func(route string) *answer {
			if route == "GET /shows/member" {
				return &answer{200, `{"shows":[],"total":0,"errors":[{"code":0}]}`}
			}
			return nil
		},
		"show without data": func(route string) *answer {
			if route == "GET /shows/display" {
				return &answer{200, `{"show":{},"errors":[]}`}
			}
			return nil
		},
		"archive refused": func(route string) *answer {
			if strings.HasSuffix(route, " /shows/archive") {
				return &answer{500, ""}
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newAccount(t)
			fake.intercept = func(route string, _ url.Values, _ int) *answer { return intercept(route) }
			wantStatuses(t, applyAs(t, server, following, dropEvent(markDropped, "1005")), retry)
			fake.intercept = nil
			wantStatuses(t, applyAs(t, server, following, dropEvent(markDropped, "1005")), applied)
			if !fake.shows[4].archived {
				t.Error("the show is not archived in the end")
			}
		})
	}
}

func TestADropWithARefusedTokenIsAFault(t *testing.T) {
	for _, operation := range []pluginv1.WatchSyncOperation{markDropped, unmarkDropped} {
		fake, server := newAccount(t)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			if route == "GET /shows/member" { // refused just after the list
				fake.refused = true
				return &answer{200, `{"shows":[],"total":0,"errors":[]}`}
			}
			return nil
		}
		response := applyAs(t, server, withSettings(settingFollowArchives), dropEvent(operation, "1005"))
		if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL || writes(fake) != "" {
			t.Errorf("%v: got %v, sent %q", operation, response, writes(fake))
		}
	}
}

func TestManyDropsReadTheListOnce(t *testing.T) {
	fake, server := newAccount(t)
	events := []*pluginv1.WatchSyncEvent{dropEvent(markDropped, "1001"), dropEvent(markDropped, "1002"), dropEvent(markDropped, "1004")}
	wantStatuses(t, applyAs(t, server, withSettings(settingFollowArchives), events...), applied, applied, applied)
	if reads := len(fake.received("GET /shows/member")); reads != 1 {
		t.Errorf("read the list %d times, want once", reads)
	}
}
