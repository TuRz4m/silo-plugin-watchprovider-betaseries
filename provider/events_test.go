package provider

import (
	"context"
	"fmt"
	"net/http"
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
)

func apply(t *testing.T, server *Server, events ...*pluginv1.WatchSyncEvent) *pluginv1.WatchSyncApplyEventsResponse {
	t.Helper()
	response, err := server.ApplyEvents(context.Background(),
		&pluginv1.WatchSyncApplyEventsRequest{Context: authContext(), Events: events})
	if err != nil {
		t.Fatalf("ApplyEvents: %v", err)
	}
	if strings.Contains(response.String(), testToken) {
		t.Fatalf("response reveals the token: %v", response)
	}
	return response
}

func TestApplyEventsDecidesWhatToSend(t *testing.T) {
	event := func(change func(*pluginv1.WatchSyncEvent)) *pluginv1.WatchSyncEvent {
		e := watchedEvent("1")
		change(e)
		return e
	}
	operation := func(op pluginv1.WatchSyncOperation, completed bool) *pluginv1.WatchSyncEvent {
		return event(func(e *pluginv1.WatchSyncEvent) { e.Operation, e.Completed = op, completed })
	}
	cases := []struct {
		name    string
		event   *pluginv1.WatchSyncEvent
		status  pluginv1.WatchSyncApplyStatus
		sent    int
		message string
	}{
		{"finished playback", operation(scrobbleStop, true), applied, 1, ""},
		{"unfinished playback", operation(scrobbleStop, false), noChange, 0, ""},
		{"playback start", operation(pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_START, false), noChange, 0, ""},
		{"playback pause", operation(pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_PAUSE, false), noChange, 0, ""},
		{"marked watched after connecting", watchedEvent("1"), applied, 1, ""},
		{"marked watched at the moment of connecting", event(func(e *pluginv1.WatchSyncEvent) { e.OccurredAt = timestamppb.New(connectedAt) }), applied, 1, ""},
		{"watched before connecting", event(func(e *pluginv1.WatchSyncEvent) { e.OccurredAt = timestamppb.New(connectedAt.Add(-time.Second)) }), rejected, 0, "before BetaSeries was connected"},
		{"watched without a date", event(func(e *pluginv1.WatchSyncEvent) { e.OccurredAt = nil }), rejected, 0, "before"},
		{"movie", event(func(e *pluginv1.WatchSyncEvent) { e.Media = movieMedia() }), applied, 1, ""},
		{"episode without TVDB ID", event(func(e *pluginv1.WatchSyncEvent) { e.Media.ExternalIds = nil }), rejected, 0, "TVDB"},
		{"unsupported operation", operation(pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_UNWATCHED, false), rejected, 0, "ne prend pas en charge"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			response := apply(t, newTestServer(fake.URL), tc.event)
			if response.GetFault() != nil || len(response.GetResults()) != 1 {
				t.Fatalf("unexpected response: %v", response)
			}
			result := response.GetResults()[0]
			if result.GetEventId() != "1" || result.GetStatus() != tc.status {
				t.Fatalf("result = %v, want %v", result, tc.status)
			}
			if got := len(fake.received()); got != tc.sent {
				t.Fatalf("sent %d requests, want %d", got, tc.sent)
			}
			if tc.status == rejected {
				if result.GetFault().GetCode() != badRequest || !strings.Contains(result.GetFault().GetSafeMessage(), tc.message) {
					t.Fatalf("fault = %v, want a message about %q", result.GetFault(), tc.message)
				}
			} else if result.GetFault() != nil {
				t.Fatalf("successful result has a fault: %v", result.GetFault())
			}
		})
	}
}

func TestApplyEventsSendsTokenAndUsername(t *testing.T) {
	fake := newFakeBetaSeries(t)
	apply(t, newTestServer(fake.URL), watchedEvent("1"))
	request := fake.received()[0]
	if request.token != testToken || !strings.Contains(request.payload, `"title":"PlexUser"`) ||
		!strings.Contains(request.payload, "tvdb://10414192") {
		t.Fatalf("unexpected request: %+v", request)
	}
}

func TestApplyEventsHandlesFailures(t *testing.T) {
	cases := []struct {
		name     string
		statuses []int
		fault    pluginv1.WatchSyncFaultCode // for the whole batch
		results  []pluginv1.WatchSyncApplyStatus
		sent     int
	}{
		{"all fine", []int{200}, noFaultCode, []pluginv1.WatchSyncApplyStatus{applied, applied, applied}, 3},
		{"one bad item does not block the others", []int{500, 200}, noFaultCode, []pluginv1.WatchSyncApplyStatus{retry, applied, applied}, 3},
		{"one rejected item does not block the others", []int{400, 200}, noFaultCode, []pluginv1.WatchSyncApplyStatus{rejected, applied, applied}, 3},
		{"every item fails", []int{500}, temporary, nil, 3},
		{"unavailable from the start", []int{503}, temporary, nil, 2},
		{"error page from the start", []int{404}, temporary, nil, 2},
		{"blocked from the start", []int{403}, temporary, nil, 2},
		{"first item times out, others work", []int{504, 200}, noFaultCode, []pluginv1.WatchSyncApplyStatus{retry, applied, applied}, 3},
		{"failures on both sides of a success", []int{503, 200, 503}, noFaultCode, []pluginv1.WatchSyncApplyStatus{retry, applied, retry}, 3},
		{"error, then an outage", []int{500, 503}, temporary, nil, 3},
		{"rate limited from the start", []int{429}, rateLimited, nil, 1},
		{"rate limited midway", []int{200, 429}, noFaultCode, []pluginv1.WatchSyncApplyStatus{applied, retry, retry}, 2},
		{"token refused", []int{401}, badToken, nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeBetaSeries(t, tc.statuses...)
			fake.headers.Set("Retry-After", "120")
			response := apply(t, newTestServer(fake.URL), watchedEvent("1"), watchedEvent("2"), watchedEvent("3"))
			if response.GetFault().GetCode() != tc.fault {
				t.Fatalf("batch fault = %v, want %v", response.GetFault(), tc.fault)
			}
			if got := len(fake.received()); got != tc.sent {
				t.Fatalf("sent %d requests, want %d", got, tc.sent)
			}
			if len(response.GetResults()) != len(tc.results) {
				t.Fatalf("results = %v, want %d", response.GetResults(), len(tc.results))
			}
			for i, want := range tc.results {
				result := response.GetResults()[i]
				if result.GetEventId() != fmt.Sprint(i+1) || result.GetStatus() != want {
					t.Errorf("result %d = %v, want %v", i, result, want)
				}
				if (want == retry || want == rejected) && result.GetFault().GetSafeMessage() == "" {
					t.Errorf("result %d has no explanation", i)
				}
				if code := result.GetFault().GetCode(); want == retry && code != temporary && code != rateLimited {
					t.Errorf("result %d retries with fault code %v", i, code)
				}
			}
		})
	}
}

func TestRateLimitPassesOnTheDelay(t *testing.T) {
	for name, statuses := range map[string][]int{"whole batch": {429}, "midway": {200, 429}} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t, statuses...)
			fake.headers.Set("Retry-After", "120")
			response := apply(t, newTestServer(fake.URL), watchedEvent("1"), watchedEvent("2"))
			fault := response.GetFault()
			if fault == nil {
				fault = response.GetResults()[1].GetFault()
			}
			if fault.GetCode() != rateLimited || fault.GetRetryAfter().AsDuration() != 2*time.Minute {
				t.Fatalf("fault = %v, want RATE_LIMITED with a 2 minute delay", fault)
			}
		})
	}
}

// An outage must not stop Silo from discarding old history, and one item that
// always fails must not hold back the history queued behind it.
func TestOldHistoryIsSettledEvenWhenNothingCanBeSent(t *testing.T) {
	old := watchedEvent("1")
	old.OccurredAt = timestamppb.New(connectedAt.Add(-time.Hour))
	fake := newFakeBetaSeries(t, http.StatusInternalServerError)
	response := apply(t, newTestServer(fake.URL), old, watchedEvent("2"))
	if response.GetFault() != nil || len(response.GetResults()) != 2 {
		t.Fatalf("unexpected response: %v", response)
	}
	if response.GetResults()[0].GetStatus() != rejected || response.GetResults()[1].GetStatus() != retry {
		t.Fatalf("results = %v, want REJECTED then RETRY", response.GetResults())
	}
}

func TestPausedBatchStopsSending(t *testing.T) {
	fake := newFakeBetaSeries(t, 200, 503)
	response := apply(t, newTestServer(fake.URL),
		watchedEvent("1"), watchedEvent("2"), watchedEvent("3"), watchedEvent("4"), watchedEvent("5"))
	if got := len(fake.received()); got != 3 {
		t.Fatalf("sent %d requests, want 3: one success, then two failures in a row", got)
	}
	if last := response.GetResults()[4]; last.GetStatus() != retry || last.GetFault().GetCode() != temporary {
		t.Fatalf("last result = %v, want a temporary retry", last)
	}
}

func TestSkippedEventsStillGetResultsAfterAnOutage(t *testing.T) {
	old := watchedEvent("3")
	old.OccurredAt = timestamppb.New(connectedAt.Add(-time.Hour))
	fake := newFakeBetaSeries(t, http.StatusOK, http.StatusServiceUnavailable)
	response := apply(t, newTestServer(fake.URL), watchedEvent("1"), watchedEvent("2"), old)
	if got := response.GetResults()[2].GetStatus(); got != rejected {
		t.Fatalf("old watch status = %v, want REJECTED", got)
	}
}

func TestBatchStopsStartingRequestsAfterNinetySeconds(t *testing.T) {
	fake := newFakeBetaSeries(t)
	server := newTestServer(fake.URL)
	clock := connectedAt
	server.now = func() time.Time { return clock }
	fake.onHit = func() { clock = clock.Add(50 * time.Second) }

	response := apply(t, server, watchedEvent("1"), watchedEvent("2"), watchedEvent("3"))

	if got := len(fake.received()); got != 2 {
		t.Fatalf("sent %d requests, want 2", got)
	}
	last := response.GetResults()[2]
	if last.GetStatus() != retry || last.GetFault().GetCode() != temporary {
		t.Fatalf("third result = %v, want a temporary retry", last)
	}
}

func TestNetworkErrorsNeverRevealTheToken(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.Close()
	response := apply(t, newTestServer(fake.URL), watchedEvent("1")) // apply checks for the token
	if response.GetFault().GetCode() != temporary {
		t.Fatalf("fault = %v, want TEMPORARY", response.GetFault())
	}
}

func TestApplyEventsRefusesOtherCapabilities(t *testing.T) {
	authenticated := authContext()
	authenticated.CapabilityId = "trakt"
	response, err := newTestServer("http://unused.invalid").ApplyEvents(context.Background(),
		&pluginv1.WatchSyncApplyEventsRequest{Context: authenticated, Events: []*pluginv1.WatchSyncEvent{watchedEvent("1")}})
	if err != nil || response.GetFault().GetCode() != badRequest {
		t.Fatalf("fault = %v, err = %v, want INVALID_REQUEST", response.GetFault(), err)
	}
}
