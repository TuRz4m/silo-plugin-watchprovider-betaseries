package provider

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	applied  = pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_APPLIED
	noChange = pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_NO_CHANGE
	retry    = pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_RETRY
	rejected = pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_REJECTED

	temporary    = pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY
	rateLimited  = pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_RATE_LIMITED
	badToken     = pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL
	noFaultCode  = pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_UNSPECIFIED
	badRequest   = pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST
	scrobbleStop = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_STOP

	markEpisode = "POST /episodes/watched"
	markMovie   = "POST /movies/movie"
)

func applyAs(t *testing.T, server *Server, authenticated *pluginv1.WatchSyncAuthenticatedContext, events ...*pluginv1.WatchSyncEvent) *pluginv1.WatchSyncApplyEventsResponse {
	t.Helper()
	response, err := server.ApplyEvents(t.Context(), &pluginv1.WatchSyncApplyEventsRequest{Context: authenticated, Events: events})
	if err != nil {
		t.Fatalf("ApplyEvents: %v", err)
	}
	if text := response.String(); strings.Contains(text, testToken) || strings.Contains(text, testClientID) {
		t.Fatalf("response reveals the token or the key: %v", response)
	}
	return response
}

func apply(t *testing.T, server *Server, events ...*pluginv1.WatchSyncEvent) *pluginv1.WatchSyncApplyEventsResponse {
	t.Helper()
	return applyAs(t, server, authContext(), events...)
}

// withOldHistory is a connection that also sends plays from before it.
func withOldHistory() *pluginv1.WatchSyncAuthenticatedContext {
	authenticated := authContext()
	authenticated.ConnectionSettings = map[string]string{settingSendOldHistory: "true"}
	return authenticated
}

func wantStatuses(t *testing.T, response *pluginv1.WatchSyncApplyEventsResponse, want ...pluginv1.WatchSyncApplyStatus) {
	t.Helper()
	if response.GetFault() != nil || len(response.GetResults()) != len(want) {
		t.Fatalf("got %v, want %v", response, want)
	}
	for i, result := range response.GetResults() {
		if result.GetStatus() != want[i] {
			t.Errorf("result %d = %v, want %v", i, result, want[i])
		}
		code := result.GetFault().GetCode()
		explained := result.GetFault().GetSafeMessage() != ""
		if want[i] == retry && (!explained || code != temporary && code != rateLimited) ||
			want[i] == rejected && (!explained || code != badRequest) ||
			(want[i] == applied || want[i] == noChange) && result.GetFault() != nil {
			t.Errorf("result %d has the wrong fault: %v", i, result)
		}
	}
}

func TestApplyEventsDecidesWhatToSend(t *testing.T) {
	event := func(change func(*pluginv1.WatchSyncEvent)) *pluginv1.WatchSyncEvent {
		e := watchedEvent("1", "10414192")
		change(e)
		return e
	}
	operation := func(op pluginv1.WatchSyncOperation, completed bool) *pluginv1.WatchSyncEvent {
		return event(func(e *pluginv1.WatchSyncEvent) { e.Operation, e.Completed = op, completed })
	}
	cases := []struct {
		name   string
		event  *pluginv1.WatchSyncEvent
		status pluginv1.WatchSyncApplyStatus
		sent   bool
	}{
		{"finished playback", operation(scrobbleStop, true), applied, true},
		{"unfinished playback", operation(scrobbleStop, false), noChange, false},
		{"playback start", operation(pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_START, false), noChange, false},
		{"playback pause", operation(pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_PAUSE, false), noChange, false},
		{"marked watched", watchedEvent("1", "10414192"), applied, true},
		{"old history", event(func(e *pluginv1.WatchSyncEvent) { e.OccurredAt = timestamppb.New(connectedAt.AddDate(-3, 0, 0)) }), rejected, false},
		{"watched without a date", event(func(e *pluginv1.WatchSyncEvent) { e.OccurredAt = nil }), rejected, false},
		{"unmarked", operation(pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_UNWATCHED, false), rejected, false},
		{"a whole show", event(func(e *pluginv1.WatchSyncEvent) {
			e.Media.MediaType = pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES
		}), rejected, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			response := apply(t, newTestServer(fake.URL), tc.event)
			wantStatuses(t, response, tc.status)
			if sent := len(fake.received("")) > 0; sent != tc.sent || fake.episodes["10414192"].watched != tc.sent {
				t.Fatalf("sent %v", fake.received(""))
			}
		})
	}
}

func TestOldHistorySwitch(t *testing.T) {
	old := watchedEvent("1", "10414192")
	old.OccurredAt = timestamppb.New(connectedAt.Add(-time.Second))
	undated := watchedEvent("2", "2")
	undated.OccurredAt = nil
	atConnection := watchedEvent("3", "3")
	atConnection.OccurredAt = timestamppb.New(connectedAt)
	playback := watchedEvent("4", "4")
	playback.Operation, playback.Completed = scrobbleStop, true

	// Older versions of Silo send no setting at all.
	for _, settings := range []map[string]string{nil, {settingSendOldHistory: "false"}} {
		off := authContext()
		off.ConnectionSettings = settings
		response := applyAs(t, newTestServer(newFakeBetaSeries(t).URL), off, old, undated, atConnection, playback)
		wantStatuses(t, response, rejected, rejected, applied, applied)
	}

	wantStatuses(t, applyAs(t, newTestServer(newFakeBetaSeries(t).URL), withOldHistory(), old, undated), applied, applied)
}

func TestApplyEventsHandlesFailures(t *testing.T) {
	unavailable, broken := &answer{503, "<html>"}, &answer{500, "<html>"}
	type statuses = []pluginv1.WatchSyncApplyStatus
	// The answers are for successive calls that mark an episode; nil works.
	for _, tc := range []struct {
		name    string
		answers []*answer
		fault   pluginv1.WatchSyncFaultCode
		results statuses
		sent    int
	}{
		{"all fine", []*answer{nil}, noFaultCode, statuses{applied, applied, applied}, 3},
		{"one bad item does not block the others", []*answer{broken, nil}, noFaultCode, statuses{retry, applied, applied}, 3},
		{"one unknown error does not block the others", []*answer{apiError("9999"), nil}, noFaultCode, statuses{retry, applied, applied}, 3},
		{"one unknown item does not block the others", []*answer{apiError("4001"), nil}, noFaultCode, statuses{rejected, applied, applied}, 3},
		{"already marked meanwhile", []*answer{apiError("0"), nil}, noFaultCode, statuses{retry, applied, applied}, 3},
		// BetaSeries works, so the items are the problem. They must use up their
		// attempts, or they would block the queue for good.
		{"every item fails", []*answer{broken}, noFaultCode, statuses{retry, retry, retry}, 3},
		{"every item times out", []*answer{{504, ""}}, noFaultCode, statuses{retry, retry, retry}, 3},
		{"first item times out, others work", []*answer{{504, ""}, nil}, noFaultCode, statuses{retry, applied, applied}, 3},
		{"failures on both sides of a success", []*answer{unavailable, nil, unavailable}, noFaultCode, statuses{retry, applied, retry}, 3},
		{"rate limited from the start", []*answer{{429, ""}}, rateLimited, nil, 1},
		{"rate limited midway", []*answer{nil, {429, ""}}, noFaultCode, statuses{applied, retry, retry}, 2},
		{"token refused", []*answer{apiError("2001")}, badToken, nil, 1},
		{"key refused", []*answer{apiError("1001")}, badToken, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.header.Set("Retry-After", "120")
			fake.intercept = func(route string, _ url.Values, n int) *answer {
				if route != markEpisode {
					return nil
				}
				return tc.answers[min(n, len(tc.answers))-1]
			}
			response := apply(t, newTestServer(fake.URL), watchedEvent("1", "10414192"), watchedEvent("2", "2"), watchedEvent("3", "3"))
			if got := len(fake.received(markEpisode)); got != tc.sent {
				t.Errorf("sent %d marks, want %d", got, tc.sent)
			}
			if tc.fault == noFaultCode {
				wantStatuses(t, response, tc.results...)
				return
			}
			if response.GetFault().GetCode() != tc.fault || response.GetFault().GetSafeMessage() == "" || len(response.GetResults()) != 0 {
				t.Fatalf("got %v, want %v", response, tc.fault)
			}
			if tc.fault == rateLimited && response.GetFault().GetRetryAfter().AsDuration() != 2*time.Minute {
				t.Errorf("delay = %v", response.GetFault().GetRetryAfter())
			}
		})
	}
}

// Silo gives each event a few attempts. Failing the whole call keeps them.
func TestOutageWhileLookingUpKeepsTheAttempts(t *testing.T) {
	for name, c := range map[string]struct {
		reply *answer
		want  pluginv1.WatchSyncFaultCode
		calls int
	}{
		"outage": {&answer{503, ""}, temporary, 4}, "rate limit": {&answer{429, ""}, rateLimited, 1}, "token": {apiError("2001"), badToken, 1},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.intercept = func(string, url.Values, int) *answer { return c.reply }
			response := apply(t, newTestServer(fake.URL), watchedEvent("1", "10414192"), watchedEvent("2", "2"), watchedEvent("3", "3"))
			if response.GetFault().GetCode() != c.want {
				t.Fatalf("fault = %v", response)
			}
			if got := len(fake.received("")); got != c.calls {
				t.Errorf("made %d calls, want %d", got, c.calls)
			}
		})
	}
}

// The first episodes of the queue come back at every sync.
func TestBadEpisodesAtTheHeadDoNotBlockTheOthers(t *testing.T) {
	for name, reply := range map[string]*answer{
		"time out": {504, ""}, "error": {500, ""}, "unexpected fields": {200, `{"episodes":[{"id":"x"}],"errors":[]}`},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.intercept = func(route string, values url.Values, _ int) *answer {
				ids := strings.Split(values.Get("thetvdb_id"), ",")
				if route == "GET /episodes/display" && (slices.Contains(ids, "2") || slices.Contains(ids, "3")) {
					return reply
				}
				return nil
			}
			response := apply(t, newTestServer(fake.URL), watchedEvent("1", "2"), watchedEvent("2", "3"), watchedEvent("3", "4"), watchedEvent("4", "5"))
			wantStatuses(t, response, retry, retry, applied, applied)
		})
	}
}

// Only failures in a row count as an outage.
func TestScatteredFailuresAreNotAnOutage(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.intercept = func(route string, _ url.Values, n int) *answer {
		if route == "GET /members/infos" || route == markEpisode && n%2 == 1 {
			return &answer{503, ""}
		}
		return nil
	}
	response := apply(t, newTestServer(fake.URL), watchedEvent("1", "10414192"), watchedEvent("2", "2"), watchedEvent("3", "3"), watchedEvent("4", "4"))
	wantStatuses(t, response, retry, applied, retry, applied)
}

func TestErrorPagesAreAnOutage(t *testing.T) {
	for _, reply := range []*answer{{404, "<html>"}, {403, ""}, {302, ""}, {200, "<html>"}} {
		fake := newFakeBetaSeries(t)
		fake.intercept = func(string, url.Values, int) *answer { return reply }
		if got := apply(t, newTestServer(fake.URL), watchedEvent("1", "2"), watchedEvent("2", "3")).GetFault(); got.GetCode() != temporary {
			t.Errorf("%v: fault = %v", reply, got)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Silo gives up on a call after two minutes, and the results are then lost.
func TestABatchEndsBeforeSiloGivesUp(t *testing.T) {
	if timeout := newHTTPClient().Timeout; timeout <= 0 || batchBudget+timeout > batchLimit {
		t.Errorf("a single call may take %v", timeout)
	}
	server := newTestServer("http://unused.invalid")
	// No timeout of its own, so that the batch's limit shows.
	server.api.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 115*time.Second {
			t.Error("a call could outlast Silo's deadline")
		}
		return nil, http.ErrHandlerTimeout
	})}
	apply(t, server, watchedEvent("1", "2"))
}

func TestSettledEventsStillGetResultsDuringAnOutage(t *testing.T) {
	unwatched := watchedEvent("2", "2")
	unwatched.Operation = pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_UNWATCHED
	fake := newFakeBetaSeries(t)
	fake.intercept = func(string, url.Values, int) *answer { return &answer{503, ""} }
	wantStatuses(t, apply(t, newTestServer(fake.URL), watchedEvent("1", "10414192"), unwatched, watchedEvent("3", "3")), retry, rejected, retry)
}

func TestBatchStopsStartingRequestsAfterNinetySeconds(t *testing.T) {
	fake := newFakeBetaSeries(t)
	server := newTestServer(fake.URL)
	clock := connectedAt
	server.now = func() time.Time { return clock }
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		if route == markEpisode {
			clock = clock.Add(50 * time.Second)
		}
		return nil
	}
	response := apply(t, server, watchedEvent("1", "10414192"), watchedEvent("2", "2"), watchedEvent("3", "3"))
	wantStatuses(t, response, applied, applied, retry)
}

func TestNetworkErrorsNeverRevealTheToken(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.Close()
	response := apply(t, newTestServer(fake.URL), watchedEvent("1", "10414192")) // apply checks for the token
	if response.GetFault().GetCode() != temporary {
		t.Fatalf("fault = %v, want TEMPORARY", response.GetFault())
	}
}

func TestApplyEventsRefusesOtherCapabilities(t *testing.T) {
	authenticated := authContext()
	authenticated.CapabilityId = "trakt"
	response := applyAs(t, newTestServer("http://unused.invalid"), authenticated, watchedEvent("1", "2"))
	if response.GetFault().GetCode() != badRequest {
		t.Fatalf("fault = %v, want INVALID_REQUEST", response.GetFault())
	}
}

func TestResultsKeepTheirEventIDs(t *testing.T) {
	response := apply(t, newTestServer(newFakeBetaSeries(t).URL), watchedEvent("1", "2"), movieEvent("2"), watchedEvent("3", "3"))
	for i, result := range response.GetResults() {
		if result.GetEventId() != fmt.Sprint(i+1) {
			t.Errorf("result %d is for event %q", i, result.GetEventId())
		}
	}
}
