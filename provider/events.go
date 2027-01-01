package provider

import (
	"context"
	"errors"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// batchBudget is how long a batch may keep starting requests. With the
// 15-second request limit it stays under Silo's 2-minute call deadline.
const batchBudget = 90 * time.Second

var (
	errBeforeConnection     = errors.New("Vu avant la connexion à BetaSeries, donc non envoyé / Watched before BetaSeries was connected, so not sent")
	errUnsupportedOperation = errors.New("BetaSeries ne prend pas en charge ce changement / BetaSeries does not support this change")
)

// maxOutages is how many requests in a row may fail to reach BetaSeries before
// the batch stops. More than one, so a single item that always times out
// cannot hold back the others.
const maxOutages = 2

// batch is the progress of one ApplyEvents call.
type batch struct {
	conn     connection
	deadline time.Time
	outages  int                      // requests in a row that could not reach BetaSeries
	paused   *pluginv1.WatchSyncFault // why the remaining events are not sent
}

// ApplyEvents sends finished plays to BetaSeries, in order.
//
// Each RETRY result uses up one of the few attempts Silo gives an event. So
// when every event has to wait, the whole batch fails instead: Silo then keeps
// the events and their attempts, however long BetaSeries is down.
func (s *Server) ApplyEvents(ctx context.Context, request *pluginv1.WatchSyncApplyEventsRequest) (*pluginv1.WatchSyncApplyEventsResponse, error) {
	conn, fault := readConnection(request.GetContext())
	if fault != nil {
		return &pluginv1.WatchSyncApplyEventsResponse{Fault: fault}, nil
	}
	current := &batch{conn: conn, deadline: s.now().Add(batchBudget)}
	results := make([]*pluginv1.WatchSyncApplyResult, 0, len(request.GetEvents()))
	for _, event := range request.GetEvents() {
		result, batchFault := s.applyEvent(ctx, current, event)
		if batchFault != nil {
			return &pluginv1.WatchSyncApplyEventsResponse{Fault: batchFault}, nil
		}
		results = append(results, result)
	}
	if fault := commonRetryFault(results); fault != nil {
		return &pluginv1.WatchSyncApplyEventsResponse{Fault: fault}, nil
	}
	return &pluginv1.WatchSyncApplyEventsResponse{Results: results}, nil
}

// commonRetryFault returns the latest fault if every event must be retried,
// and nil if any event was settled.
func commonRetryFault(results []*pluginv1.WatchSyncApplyResult) *pluginv1.WatchSyncFault {
	var latest *pluginv1.WatchSyncFault
	for _, result := range results {
		if result.GetStatus() != pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_RETRY {
			return nil
		}
		latest = result.GetFault()
	}
	return latest
}

// applyEvent handles one event. It returns a fault only when BetaSeries
// refuses the token, which concerns every event.
func (s *Server) applyEvent(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (*pluginv1.WatchSyncApplyResult, *pluginv1.WatchSyncFault) {
	isPlay, err := isFinishedPlay(event, current.conn.connectedAt)
	if err != nil {
		return rejectedResult(event, err), nil
	}
	if !isPlay {
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_NO_CHANGE, nil), nil
	}
	payload, err := buildPayload(event.GetMedia(), current.conn.username)
	if err != nil {
		return rejectedResult(event, err), nil
	}
	if current.paused == nil && !s.now().Before(current.deadline) {
		current.paused = temporaryFault("BetaSeries répond lentement, la suite sera envoyée plus tard / BetaSeries is slow, the rest will be sent later")
	}
	if current.paused != nil {
		return retryResult(event, current.paused), nil
	}
	return current.record(event, s.client.send(ctx, current.conn.token, payload))
}

// record turns the answer to one request into the event's result, and pauses
// the batch when sending more is pointless.
func (b *batch) record(event *pluginv1.WatchSyncEvent, sent delivery) (*pluginv1.WatchSyncApplyResult, *pluginv1.WatchSyncFault) {
	if sent.outcome != outcomeUnavailable {
		b.outages = 0
	}
	switch sent.outcome {
	case outcomeSent:
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_APPLIED, nil), nil
	case outcomeRejected:
		return rejectedResult(event, errors.New("BetaSeries a refusé cet élément / BetaSeries refused this item")), nil
	case outcomeUnauthorized:
		return nil, newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL,
			"BetaSeries refuse l'URL du webhook : reconnectez avec l'URL actuelle / BetaSeries refused the webhook URL: connect again with the current one")
	case outcomeRateLimited:
		b.paused = rateLimitedFault(sent.retryAfter)
		return retryResult(event, b.paused), nil
	case outcomeUnavailable:
		fault := temporaryFault("BetaSeries est injoignable / BetaSeries cannot be reached")
		if b.outages++; b.outages >= maxOutages {
			b.paused = fault
		}
		return retryResult(event, fault), nil
	default:
		return retryResult(event, temporaryFault("BetaSeries n'a pas pu traiter cet élément / BetaSeries could not process this item")), nil
	}
}

// isFinishedPlay reports whether an event is a play to send. An error means
// the event will never be sent.
func isFinishedPlay(event *pluginv1.WatchSyncEvent, connectedAt time.Time) (bool, error) {
	switch event.GetOperation() {
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_STOP:
		return event.GetCompleted(), nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_START,
		pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_PAUSE:
		return false, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_WATCHED:
		// On connecting, Silo offers the whole watch history. Only what was
		// watched since then is wanted.
		if event.GetOccurredAt() == nil || event.GetOccurredAt().AsTime().Before(connectedAt) {
			return false, errBeforeConnection
		}
		return true, nil
	default:
		return false, errUnsupportedOperation
	}
}

func newResult(event *pluginv1.WatchSyncEvent, status pluginv1.WatchSyncApplyStatus, fault *pluginv1.WatchSyncFault) *pluginv1.WatchSyncApplyResult {
	return &pluginv1.WatchSyncApplyResult{EventId: event.GetEventId(), Status: status, Fault: fault}
}

func rejectedResult(event *pluginv1.WatchSyncEvent, reason error) *pluginv1.WatchSyncApplyResult {
	return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_REJECTED, invalidRequest(reason))
}

func retryResult(event *pluginv1.WatchSyncEvent, fault *pluginv1.WatchSyncFault) *pluginv1.WatchSyncApplyResult {
	return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_RETRY, fault)
}
