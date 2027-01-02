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

	// Switches of the connection, declared in manifest.json.
	settingSendOldHistory = "send_old_history"
	settingSkipSpecials   = "skip_specials"
	settingRoundDown      = "round_ratings_down"
	settingSendRewatches  = "send_rewatches"
	// settingFollowArchives links the shows abandoned in Silo to the archives.
	settingFollowArchives  = "follow_archives"
	settingArchiveFinished = "archive_finished_shows"
)

var (
	errBeforeConnection     = reject("Vu avant la connexion à BetaSeries, et l'envoi de l'ancien historique est désactivé")
	errUnsupportedOperation = reject("BetaSeries ne prend pas en charge ce changement")
)

// maxOutages is how many calls in a row may fail to reach BetaSeries before the
// batch checks whether BetaSeries itself is down.
const maxOutages = 2

// batch is the progress of one ApplyEvents call.
type batch struct {
	conn       connection
	oldHistory bool // send plays from before the connection
	noSpecials bool // do not send season 0
	roundDown  bool // round ratings down
	rewatches  bool // send plays of titles already watched
	deadline   time.Time
	episodes   map[string]title         // the batch's episodes by TVDB ID, nil if the lookup failed
	marked     map[string]bool          // titles marked by this batch
	outages    int                      // calls in a row that could not reach BetaSeries
	paused     *pluginv1.WatchSyncFault // why the remaining events are not sent
	blocked    bool                     // paused by BetaSeries: it is down or asks to slow down
	// lists are those read to find titles to remove. Many removals may come at
	// once, when the profile turns them on.
	lists map[string]titleList

	followArchives  bool            // link the shows abandoned in Silo to the archives
	archiveFinished bool            // archive a show that is over once all of it is watched
	played          map[int]newPlay // the shows of the episodes marked by this batch
}

func (s *Server) newBatch(conn connection, settings map[string]string) *batch {
	return &batch{
		conn:            conn,
		oldHistory:      isOn(settings, settingSendOldHistory),
		noSpecials:      isOn(settings, settingSkipSpecials),
		roundDown:       isOn(settings, settingRoundDown),
		rewatches:       isOn(settings, settingSendRewatches),
		followArchives:  isOn(settings, settingFollowArchives),
		archiveFinished: isOn(settings, settingArchiveFinished),
		deadline:        s.now().Add(batchBudget),
		marked:          map[string]bool{},
		lists:           map[string]titleList{},
		played:          map[int]newPlay{},
	}
}

// ApplyEvents sends finished plays and changes to favorites, the watchlist and
// ratings to BetaSeries, in order.
//
// Each RETRY result uses up one of the few attempts Silo gives an event. So
// when BetaSeries is down, the whole batch fails instead: Silo then keeps the
// events and their attempts, however long that lasts. But when BetaSeries works
// and only these events fail, they must use up their attempts: Silo offers the
// same batch again until it is settled, and the rest would wait forever.
func (s *Server) ApplyEvents(ctx context.Context, request *pluginv1.WatchSyncApplyEventsRequest) (*pluginv1.WatchSyncApplyEventsResponse, error) {
	conn, fault := readConnection(request.GetContext())
	if fault != nil {
		return &pluginv1.WatchSyncApplyEventsResponse{Fault: fault}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, batchLimit)
	defer cancel()
	current := s.newBatch(conn, request.GetContext().GetConnectionSettings())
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
	if fault := s.outageFault(ctx, current, results); fault != nil {
		return &pluginv1.WatchSyncApplyEventsResponse{Fault: fault}, nil
	}
	s.settleShows(ctx, current)
	return &pluginv1.WatchSyncApplyEventsResponse{Results: results}, nil
}

// isOn reads a switch that is off by default. Older versions of Silo send no
// setting at all.
func isOn(settings map[string]string, key string) bool { return settings[key] == "true" }

// prepare looks up all the batch's episodes in one call. If that fails, they are
// looked up one by one, in case one of them is the cause.
func (s *Server) prepare(ctx context.Context, current *batch, events []*pluginv1.WatchSyncEvent) *pluginv1.WatchSyncFault {
	var plays []*pluginv1.WatchSyncEvent
	for _, event := range events {
		if isPlay, err := current.isFinishedPlay(event); isPlay && err == nil {
			plays = append(plays, event)
		}
	}
	tvdbIDs := episodeTVDBIDs(plays)
	if len(tvdbIDs) == 0 {
		return nil
	}
	episodes, err := s.lookUpEpisodes(ctx, current.conn, tvdbIDs)
	current.episodes = episodes
	fault := s.noteFailure(ctx, current, err)
	current.outages = 0 // one bad episode can fail this call, so it proves nothing
	return fault
}

// outageFault returns a fault if no event was settled because of BetaSeries
// itself.
func (s *Server) outageFault(ctx context.Context, current *batch, results []*pluginv1.WatchSyncApplyResult) *pluginv1.WatchSyncFault {
	for _, result := range results {
		if result.GetStatus() != pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_RETRY {
			return nil
		}
	}
	if current.blocked || len(results) == 0 {
		return current.paused
	}
	if _, err := s.fetchMember(ctx, current.conn); err != nil {
		return faultOf(err)
	}
	return nil
}

// applyEvent handles one event. It returns a fault only when BetaSeries refuses
// the connection, which concerns every event.
func (s *Server) applyEvent(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (*pluginv1.WatchSyncApplyResult, *pluginv1.WatchSyncFault) {
	send, err := s.senderOf(current, event)
	if err != nil {
		return rejectedResult(event, err), nil
	}
	if send == nil {
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_NO_CHANGE, nil), nil
	}
	if current.paused == nil && !s.now().Before(current.deadline) {
		current.paused = temporaryFault("BetaSeries répond lentement, la suite sera envoyée plus tard")
	}
	if current.paused != nil {
		return retryResult(event, current.paused), nil
	}
	changed, err := send(ctx, current, event)
	if fault := s.noteFailure(ctx, current, err); fault != nil {
		return nil, fault
	}
	return outcome(event, changed, err), nil
}

// sender sends one event, and reports whether BetaSeries changed.
type sender func(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error)

// senderOf returns nil if there is nothing to send. An error means that the
// event will never be sent.
func (s *Server) senderOf(current *batch, event *pluginv1.WatchSyncEvent) (sender, error) {
	switch event.GetOperation() {
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_ADD_FAVORITE:
		return s.addFavorite, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_REMOVE_FAVORITE:
		return s.removeFavorite, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_ADD_TO_WATCHLIST:
		return s.addToWatchlist, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_REMOVE_FROM_WATCHLIST:
		return s.removeFromWatchlist, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SET_RATING:
		return s.setRating, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_REMOVE_RATING:
		return s.removeRating, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_DROPPED:
		return onlyIf(current.followArchives, s.markDropped), nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_UNMARK_DROPPED:
		return onlyIf(current.followArchives, s.unmarkDropped), nil
	}
	if isPlay, err := current.isFinishedPlay(event); err != nil || !isPlay {
		return nil, err
	}
	return s.markWatched, nil
}

// onlyIf returns nil, for nothing to send, if a setting is off.
func onlyIf(isOn bool, send sender) sender {
	if !isOn {
		return nil
	}
	return send
}

// outcome turns what happened to one event into its result.
func outcome(event *pluginv1.WatchSyncEvent, changed bool, err error) *pluginv1.WatchSyncApplyResult {
	var refused rejection
	var postponed postponement
	switch {
	case err == nil && changed:
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_APPLIED, nil)
	case err == nil:
		return newResult(event, pluginv1.WatchSyncApplyStatus_WATCH_SYNC_APPLY_STATUS_NO_CHANGE, nil)
	case errors.As(err, &refused):
		return rejectedResult(event, refused)
	case errors.As(err, &postponed):
		return retryResult(event, temporaryFault(postponed.Error()))
	case asFailure(err).kind == failureNotFound:
		return rejectedResult(event, reject("BetaSeries ne connaît pas ce titre"))
	default:
		return retryResult(event, faultOf(err))
	}
}

// noteFailure stops the batch when calling BetaSeries again is pointless. It
// returns a fault if the whole batch must fail.
func (s *Server) noteFailure(ctx context.Context, current *batch, err error) *pluginv1.WatchSyncFault {
	switch asFailure(err).kind {
	case failureUnauthorized:
		return faultOf(err)
	case failureRateLimited:
		current.paused, current.blocked = faultOf(err), true
	case failureUnavailable:
		if current.outages++; current.outages < maxOutages {
			return nil
		}
		current.outages = 0
		if _, err := s.fetchMember(ctx, current.conn); err != nil {
			current.paused, current.blocked = faultOf(err), true
		}
	default:
		current.outages = 0
	}
	return nil
}

// isFinishedPlay reports whether an event is a play to send. An error means
// the event will never be sent.
func (b *batch) isFinishedPlay(event *pluginv1.WatchSyncEvent) (bool, error) {
	isPlay, err := b.isPlayToSend(event)
	// Refusing an ignored special would show an error each time one is played.
	return isPlay && !(b.noSpecials && isSpecial(event.GetMedia())), err
}

// isSpecial needs the episode's number: without one, season 0 may only mean that
// Silo does not know the season.
func isSpecial(media *pluginv1.WatchSyncMedia) bool {
	return media.GetMediaType() == pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE &&
		media.GetSeasonNumber() == 0 && media.GetEpisodeNumber() > 0
}

func (b *batch) isPlayToSend(event *pluginv1.WatchSyncEvent) (bool, error) {
	switch event.GetOperation() {
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_STOP:
		return event.GetCompleted(), nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_START,
		pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_SCROBBLE_PAUSE:
		return false, nil
	case pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_WATCHED:
		// On connecting, Silo offers the whole watch history.
		if b.isOld(event) && !b.oldHistory {
			return false, errBeforeConnection
		}
		return true, nil
	default:
		return false, errUnsupportedOperation
	}
}

// isOld reports whether an event is from before the connection, or may be.
func (b *batch) isOld(event *pluginv1.WatchSyncEvent) bool {
	return event.GetOccurredAt() == nil || event.GetOccurredAt().AsTime().Before(b.conn.connectedAt)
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
