package provider

import (
	"net/url"
	"slices"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// newArchives has, in the archives, the started show 1, the show 2 that goes on
// but is all watched, and the finished show 3. The show 4 is not archived.
func newArchives(t *testing.T) (*fakeBetaSeries, *Server) {
	t.Helper()
	fake := newFakeBetaSeries(t)
	fake.shows = []*fakeShow{seenShow(1, 1, 2), seenShow(2, 2, 2), seenShow(3, 2, 2), seenShow(4, 1, 2)}
	for _, show := range fake.shows[:3] {
		show.archived = true
	}
	fake.shows[2].status = "Ended"
	return fake, newTestServer(fake.URL)
}

// syncDropped writes "-" before the key of a show that is no longer abandoned.
func syncDropped(t *testing.T, server *Server, cursor string) (found []string, last *pluginv1.WatchSyncListRemoteStateResponse) {
	t.Helper()
	items, last, _ := syncKindAs(t, server, withSettings(settingFollowArchives), droppedKind, cursor, 50)
	for _, item := range items {
		if item.GetDropped().GetRemoved() {
			found = append(found, "-"+item.GetProviderItemKey())
		} else {
			found = append(found, item.GetProviderItemKey())
		}
	}
	return found, last
}

func wantDropped(t *testing.T, when string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: abandoned shows = %v, want %v", when, got, want)
	}
}

func TestArchivedShowsAreAbandoned(t *testing.T) {
	_, server := newArchives(t)
	items, last, _ := syncKindAs(t, server, withSettings(settingFollowArchives), droppedKind, "", 50)
	wantDropped(t, "first sync", keys(items), "bs:show:1", "bs:show:2")
	if !last.GetCompleteSnapshot() {
		t.Error("the list is not called complete, so Silo would never end a drop")
	}
	media := items[0].GetMedia()
	if items[0].GetDropped() == nil || items[0].GetDropped().GetRemoved() || media.GetMediaType() != seriesType || media.GetExternalIds()["tvdb"] != "1001" {
		t.Errorf("item = %v", items[0])
	}
}

// Silo would hide the new season of a show that was archived only because it was
// finished.
func TestARevivedShowIsNotAbandoned(t *testing.T) {
	fake, server := newArchives(t)
	_, last := syncDropped(t, server, "")
	revived := fake.shows[2]
	revived.status = "Continuing"
	revived.episodes = append(revived.episodes, fakeWatch{id: 3900, tvdbID: 39000, season: 2, number: 1})
	got, last := syncDropped(t, server, last.GetNextCursor())
	wantDropped(t, "new season", got, "bs:show:1", "bs:show:2")
	got, last = syncDropped(t, server, last.GetNextCursor())
	wantDropped(t, "one sync later", got, "bs:show:1", "bs:show:2")

	revived.archived = false
	_, last = syncDropped(t, server, last.GetNextCursor())
	revived.archived = true
	got, _ = syncDropped(t, server, last.GetNextCursor())
	wantDropped(t, "archived again", got, "bs:show:1", "bs:show:2", "bs:show:3")
}

// Another server cannot tell why a show is archived, only when it was.
func TestARevivedShowArchivedAgainIsAbandoned(t *testing.T) {
	archivedAt := func(date string) map[string]any { return map[string]any{"type": "archive", "ref_id": 3, "date": date} }
	first, second := archivedAt("2026-06-01 21:00:00"), archivedAt("2026-07-01 21:00:00")
	for name, test := range map[string]struct {
		before, now []map[string]any
		want        bool
	}{
		"archived again":                {[]map[string]any{first}, []map[string]any{second, first}, true},
		"same date":                     {[]map[string]any{first}, []map[string]any{first}, false},
		"the date is now unknown":       {[]map[string]any{first}, nil, false},
		"the first date was unknown":    {nil, []map[string]any{first}, false},
		"archived again while finished": {[]map[string]any{second, first}, []map[string]any{second, first}, false},
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newArchives(t)
			fake.events = test.before
			_, last := syncDropped(t, server, "")
			fake.shows[2].episodes = append(fake.shows[2].episodes, fakeWatch{id: 3900, season: 2, number: 1})
			fake.events = test.now
			for range 2 { // the memory of it lasts
				var got []string
				got, last = syncDropped(t, server, last.GetNextCursor())
				if slices.Contains(got, "bs:show:3") != test.want {
					t.Errorf("abandoned shows = %v, want the show 3: %v", got, test.want)
				}
			}
		})
	}
}

// Silo does not believe an empty list when it holds several drops: it would hide
// these shows for good, with a warning at every sync.
func TestShowsThatLeftTheArchivesAreNamed(t *testing.T) {
	fake, server := newArchives(t)
	_, last := syncDropped(t, server, "")
	fake.shows[0].archived = false
	got, last := syncDropped(t, server, last.GetNextCursor())
	wantDropped(t, "one left", got, "bs:show:2", "-bs:show:1")
	if !last.GetCompleteSnapshot() {
		t.Error("the list is not called complete")
	}
	fake.shows[0].archived = true
	_, last = syncDropped(t, server, last.GetNextCursor())

	fake.shows[0].archived = false
	fake.shows = slices.Delete(fake.shows, 1, 2)
	items, last, pages := syncKindAs(t, server, withSettings(settingFollowArchives), droppedKind, last.GetNextCursor(), 1)
	if pages != 2 || !items[0].GetDropped().GetRemoved() || !items[1].GetDropped().GetRemoved() {
		t.Errorf("none left: %v on %d pages", items, pages)
	}
	if last.GetCompleteSnapshot() {
		t.Error("Silo would warn about an empty complete list")
	}
	got, last = syncDropped(t, server, last.GetNextCursor())
	wantDropped(t, "one sync later", got)
	if !last.GetCompleteSnapshot() {
		t.Error("the empty list is not called complete")
	}
}

func TestAnotherMemberStartsWithoutMemory(t *testing.T) {
	_, server := newArchives(t)
	got, _ := syncDropped(t, server, `{"member":1,"finished":{"bs:show:1":""},"abandoned":["bs:show:4"]}`)
	wantDropped(t, "another member", got, "bs:show:1", "bs:show:2")
	got, _ = syncDropped(t, server, `{"member":4242,"finished":{"bs:show:1":""}}`)
	wantDropped(t, "same member", got, "bs:show:2")
	got, _ = syncDropped(t, server, "not ours")
	wantDropped(t, "unreadable cursor", got, "bs:show:1", "bs:show:2")
}

func TestNoArchiveIsReadByDefault(t *testing.T) {
	fake, server := newArchives(t)
	response := listKind(server, droppedKind, "kept", "", 50)
	if len(response.GetItems()) != 0 || response.GetCompleteSnapshot() || response.GetNextCursor() != "kept" || response.GetFault() != nil {
		t.Errorf("response = %v", response)
	}
	if asked := fake.received(""); len(asked) != 0 {
		t.Errorf("asked BetaSeries %v, want nothing", asked)
	}
}

// Silo ends the drops that are missing from a complete list.
func TestDoubtfulArchivesAreNotComplete(t *testing.T) {
	const memory = `{"member":4242,"finished":{"bs:show:3":"2026-01-01 21:00:00","bs:show:9":""},"abandoned":["bs:show:1","bs:show:2","bs:show:8"]}`
	for name, body := range map[string]string{
		"a show is missing": "",
		"no list":           `{}`,
		"an error":          `{"shows":[],"total":0,"errors":[{"code":0}]}`,
		"an unreadable ID":  `{"shows":[{"id":null,"user":{"archived":true}}],"total":1,"errors":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			fake, server := newArchives(t)
			fake.hidden = map[string]int{"shows": 1}
			fake.intercept = func(route string, _ url.Values, _ int) *answer {
				if route == "GET /shows/member" && body != "" {
					return &answer{200, body}
				}
				return nil
			}
			_, last := syncDropped(t, server, memory)
			if last.GetCompleteSnapshot() {
				t.Error("the list is called complete")
			}
			if last.GetNextCursor() != memory {
				t.Errorf("cursor = %s, want %s", last.GetNextCursor(), memory)
			}
		})
	}
}

func TestAShowWithoutAnyIDIsLeftOut(t *testing.T) {
	fake, server := newArchives(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/member" {
			return &answer{200, `{"shows":[{"id":1,"user":{"archived":true}},{"id":2,"thetvdb_id":1002,"user":{"archived":true}}],"total":2,"errors":[]}`}
		}
		return nil
	}
	got, last := syncDropped(t, server, "")
	wantDropped(t, "one without an ID", got, "bs:show:2")
	if !last.GetCompleteSnapshot() {
		t.Error("the list is not called complete")
	}
}

func TestARefusedTokenAbandonsNothing(t *testing.T) {
	for _, when := range []string{"GET /members/infos", "GET /shows/member"} {
		fake, server := newArchives(t)
		fake.intercept = func(route string, _ url.Values, _ int) *answer {
			if route == when {
				fake.refused = true
			}
			if route == "GET /shows/member" { // as the other lists answer
				return &answer{200, `{"shows":[],"total":0,"errors":[]}`}
			}
			return nil
		}
		response := listKindAs(server, withSettings(settingFollowArchives), droppedKind, "", "", 50)
		if response.GetFault().GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL || response.GetCompleteSnapshot() {
			t.Errorf("refused at %s: %v", when, response)
		}
	}
	fake, server := newArchives(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == "GET /shows/member" {
			return &answer{503, ""}
		}
		return nil
	}
	if response := listKindAs(server, withSettings(settingFollowArchives), droppedKind, "", "", 50); response.GetFault() == nil {
		t.Errorf("list out of reach: %v", response)
	}
}

func TestManyArchivesAreSplitIntoPages(t *testing.T) {
	fake, server := newArchives(t)
	fake.shows = nil
	for id := 1; id <= 5; id++ {
		show := seenShow(id, 1, 2)
		show.archived = true
		fake.shows = append(fake.shows, show)
	}
	following := withSettings(settingFollowArchives)
	token := ""
	var got []string
	for range 3 {
		response := listKindAs(server, following, droppedKind, "", token, 2)
		if !response.GetCompleteSnapshot() {
			t.Error("Silo wants every page to say the same")
		}
		got, token = append(got, keys(response.GetItems())...), response.GetNextPageToken()
	}
	if len(got) != 5 || token != "" {
		t.Errorf("got %v, then token %q", got, token)
	}
	if reads := len(fake.received("GET /shows/member")); reads != 1 {
		t.Errorf("read the list %d times, want once", reads)
	}
	if code := listKindAs(server, following, droppedKind, "", "not ours", 50).GetFault().GetCode(); code != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST {
		t.Errorf("bad page token = %v", code)
	}
}

// Silo keeps the later of a drop and a watch. Without a date, a show archived long
// ago and watched in Silo since would be hidden.
func TestArchivesCarryTheirDate(t *testing.T) {
	fake, server := newArchives(t)
	fake.events = []map[string]any{
		{"type": "archive", "ref_id": 1, "date": "2026-07-01 21:00:00"}, // the latest first
		{"type": "unarchive", "ref_id": 1, "date": "2026-06-01 21:00:00"},
		{"type": "archive", "ref_id": "1", "date": "2026-05-01 21:00:00"},
		{"type": "markas", "ref_id": 2, "date": "2026-04-01 21:00:00"},
		{"type": "archive", "ref_id": nil, "date": 7},
	}
	items, _, pages := syncKindAs(t, server, withSettings(settingFollowArchives), droppedKind, "", 1)
	if pages != 2 || len(items) != 2 {
		t.Fatalf("%d items on %d pages", len(items), pages)
	}
	if at := items[0].GetDropped().GetListedAt().AsTime().Format("2006-01-02T15:04:05Z07:00"); at != "2026-07-01T19:00:00Z" {
		t.Errorf("archived at %s, want 21:00 in Paris", at)
	}
	if items[1].GetDropped().GetListedAt() != nil {
		t.Errorf("an unknown date is given: %v", items[1])
	}
	asked := fake.received("GET /timeline/member")
	if len(asked) != 1 || asked[0].values.Get("id") != "4242" || asked[0].values.Get("types") != "archive" {
		t.Errorf("asked %v", asked)
	}
}

func TestAFailedTimelineOnlyLosesDates(t *testing.T) {
	for _, reply := range []answer{{500, ""}, {503, ""}, {400, `{"errors":[{"code":3001}]}`}, {200, `{"events":{}}`}, {200, `{}`}} {
		fake, server := newArchives(t)
		fake.reply("GET /timeline/member", reply.status, reply.body)
		got, last := syncDropped(t, server, "")
		wantDropped(t, reply.body, got, "bs:show:1", "bs:show:2")
		if !last.GetCompleteSnapshot() {
			t.Errorf("%v: the list is no longer complete", reply)
		}
	}
	for status, want := range map[int]pluginv1.WatchSyncFaultCode{429: rateLimited, 401: pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL} {
		fake, server := newArchives(t)
		fake.reply("GET /timeline/member", status, "")
		response := listKindAs(server, withSettings(settingFollowArchives), droppedKind, "", "", 50)
		if response.GetFault().GetCode() != want {
			t.Errorf("%d: %v", status, response)
		}
	}
}

func TestNoDateIsReadForEmptyArchives(t *testing.T) {
	fake, server := newArchives(t)
	fake.shows = fake.shows[3:]
	if got, last := syncDropped(t, server, ""); len(got) != 0 || !last.GetCompleteSnapshot() {
		t.Errorf("got %v, complete: %v", got, last.GetCompleteSnapshot())
	}
	if asked := fake.received("GET /timeline/member"); len(asked) != 0 {
		t.Errorf("asked %v", asked)
	}
}
