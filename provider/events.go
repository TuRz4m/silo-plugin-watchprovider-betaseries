package provider

import (
	"context"
	"errors"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	// batchBudget is how long a batch may keep starting events, and batchLimit
	// when its last calls are cut off. Silo waits for two minutes.
	batchBudget = 90 * time.Second
	batchLimit  = 110 * time.Second

	// settingSendOldHistory is a switch of the connection, declared in
	// manifest.json.
	settingSendOldHistory = "send_old_history"
)

var (
	errBeforeConnection     = reject("Vu avant la connexion à BetaSeries, et l'envoi de l'ancien historique est désactivé / Watched before BetaSeries was connected, and sending old history is off")
	errUnsupportedOperation = reject("BetaSeries ne prend pas en charge ce changement / BetaSeries does not support this change")
)

// maxOutages is how many calls in a row may fail to reach BetaSeries before the
// batch stops. More than one, so a single item that always times out cannot hold
// back the others.
const maxOutages = 2

// batch is the progress of one ApplyEvents call.
type batch struct {
	conn       connection
	oldHistory bool // send plays from before the connection
	deadline   time.Time
	episodes   map[string]title         // already looked up, by TVDB ID
	marked     map[string]bool          // titles marked by this batch
	outages    int                      // calls in a row that could not reach BetaSeries
	paused     *pluginv1.WatchSyncFault // why the remaining events are not sent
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
	ctx, cancel := context.WithTimeout(ctx, batchLimit)
	defer cancel()
	current := &batch{
		conn:       conn,
		oldHistory: request.GetContext().GetConnectionSettings()[settingSendOldHistory] != "false",
		deadline:   s.now().Add(batchBudget),
		marked:     map[string]bool{},
	}
	if fault := s.prepare(ctx, current, request.GetEvents()); fault != nil {
		return &pluginv1.WatchSyncApplyEventsResponse{Fault: fault}, nil
	}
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

// prepare looks up all the batch's episodes in one call. Those it does not find
// are looked up again one by one, in case one of them made the call fail.
func (s *Server) prepare(ctx context.Context, current *batch, events []*pluginv1.WatchSyncEvent) *pluginv1.WatchSyncFault {
	var plays []*pluginv1.WatchSyncEvent
	for _, event := range events {
		if isPlay, err := current.isFinishedPlay(event); isPlay && err == nil {
			plays = append(plays, event)
		}
	}
	tvdbIDs := episodeTVDBIDs(plays)
	if len(tvdbIDs) < 2 {
		return nil
	}
	episodes, err := s.lookUpEpisodes(ctx, current.conn, tvdbIDs)
	current.episodes = episodes
	return current.noteFailure(err)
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

// applyEvent handles one event. It returns a fault only when BetaSeries refuses
// the connection, which concerns every event.
func (s *Server) applyEvent(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (*pluginv1.WatchSyncApplyResult, *pluginv1.WatchSyncFault) {
	isPlay, err := current.isFinishedPlay(event)
	if err != nil {
		return rejectedResult(event, err), nil
	}
	if !isPlay {
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_NO_CHANGE, nil), nil
	}
	if current.paused == nil && !s.now().Before(current.deadline) {
		current.paused = temporaryFault("BetaSeries répond lentement, la suite sera envoyée plus tard / BetaSeries is slow, the rest will be sent later")
	}
	if current.paused != nil {
		return retryResult(event, current.paused), nil
	}
	changed, err := s.markWatched(ctx, current, event)
	return current.record(event, changed, err)
}

// record turns the outcome of one event into its result.
func (b *batch) record(event *pluginv1.WatchSyncEvent, changed bool, err error) (*pluginv1.WatchSyncApplyResult, *pluginv1.WatchSyncFault) {
	if fault := b.noteFailure(err); fault != nil {
		return nil, fault
	}
	var refused rejection
	switch {
	case err == nil && changed:
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_APPLIED, nil), nil
	case err == nil:
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_NO_CHANGE, nil), nil
	case errors.As(err, &refused):
		return rejectedResult(event, refused), nil
	case asFailure(err).kind == failureNotFound:
		return rejectedResult(event, reject("BetaSeries ne connaît pas ce titre / BetaSeries does not know this title")), nil
	default:
		return retryResult(event, faultOf(err)), nil
	}
}

// noteFailure pauses the batch when calling BetaSeries again is pointless. It
// returns a fault if the whole batch must fail.
func (b *batch) noteFailure(err error) *pluginv1.WatchSyncFault {
	kind := asFailure(err).kind
	if err == nil || kind != failureUnavailable {
		b.outages = 0
	}
	switch kind {
	case failureUnauthorized:
		return faultOf(err)
	case failureRateLimited:
		b.paused = faultOf(err)
	case failureUnavailable:
		if b.outages++; b.outages >= maxOutages {
			b.paused = faultOf(err)
		}
	}
	return nil
}

// isFinishedPlay reports whether an event is a play to send. An error means
// the event will never be sent.
func (b *batch) isFinishedPlay(event *pluginv1.WatchSyncEvent) (bool, error) {
	switch event.GetOperation() {
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_STOP:
		return event.GetCompleted(), nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_START,
		pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_PAUSE:
		return false, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_WATCHED:
		// On connecting, Silo offers the whole watch history.
		isOld := event.GetOccurredAt() == nil || event.GetOccurredAt().AsTime().Before(b.conn.connectedAt)
		if isOld && !b.oldHistory {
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
