package provider

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// episodeShow is what BetaSeries says about the show of an episode.
type episodeShow struct {
	id     int
	status looseText
}

// UnmarshalJSON accepts anything: the play counts more than its show.
func (e *episodeShow) UnmarshalJSON(data []byte) error {
	var found struct {
		ID     looseInt  `json:"id"`
		Status looseText `json:"status"`
	}
	_ = json.Unmarshal(data, &found)
	*e = episodeShow{id: int(found.ID), status: found.Status}
	return nil
}

// newPlay is the latest episode of a show that a batch marked as watched.
type newPlay struct {
	at     time.Time
	status looseText // the show's
}

// notePlay remembers the show of an episode that was just marked. Old plays do not
// count, or sending the old history would archive every show finished long ago.
func (b *batch) notePlay(episode title, event *pluginv1.WatchSyncEvent) {
	if episode.show.id == 0 || b.isOld(event) || isSpecial(event.GetMedia()) {
		return
	}
	at := event.GetOccurredAt().AsTime()
	if before := b.played[episode.show.id]; before.at.After(at) {
		at = before.at
	}
	b.played[episode.show.id] = newPlay{at: at, status: episode.show.status}
}

// settleShows archives the shows that the batch finished, and takes out of the
// archives those that are being watched again. The plays are sent already, so a
// failure changes nothing for them: the show just stays where it is.
func (s *Server) settleShows(ctx context.Context, current *batch) {
	if !current.followArchives && !current.archiveFinished {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(current.played)) {
		if current.paused != nil || !s.now().Before(current.deadline) {
			return
		}
		play := current.played[id]
		isRecent := s.now().Sub(play.at) <= justAdded
		mayBeOver := play.status == "" || isOver(play.status)
		if !isRecent && !(current.archiveFinished && mayBeOver) {
			continue
		}
		err := s.settleShow(ctx, current, id, isRecent)
		if kind := asFailure(err).kind; err != nil && kind != failureItem && kind != failureNotFound {
			return
		}
	}
}

func (s *Server) settleShow(ctx context.Context, current *batch, id int, isRecent bool) error {
	defer s.lockMember(current.conn)()
	form := url.Values{"id": {strconv.Itoa(id)}}
	show, err := s.findShowBy(ctx, current.conn, []url.Values{form})
	if err != nil {
		return err
	}
	isFinished := current.archiveFinished && isFinishedShow(show.status, show.remaining)
	switch {
	case show.archived && isRecent && !isFinished:
		return s.api.remove(ctx, current.conn, "/shows/archive", form)
	case show.archived || !isFinished:
		return nil
	}
	if isAllSeen, err := s.isAllSeen(ctx, current.conn, form); err != nil || !isAllSeen {
		return err
	}
	return s.api.post(ctx, current.conn, "/shows/archive", form)
}

// isAllSeen looks at each episode of a show, because the count of those left may
// ignore one that is announced but has not aired. Specials do not matter.
func (s *Server) isAllSeen(ctx context.Context, conn connection, show url.Values) (bool, error) {
	var answer struct {
		Episodes []struct {
			Season maybeInt `json:"season"`
			User   struct {
				Seen   bool `json:"seen"`
				Hidden bool `json:"hidden"`
			} `json:"user"`
		} `json:"episodes"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err := s.api.get(ctx, conn, "/shows/episodes", show, &lenient{&answer}); err != nil || len(answer.Errors) > 0 {
		return false, err
	}
	seen := 0
	for _, episode := range answer.Episodes {
		switch {
		case episode.Season == maybeInt{isKnown: true} || episode.User.Hidden:
		case !episode.User.Seen:
			return false, nil
		default:
			seen++
		}
	}
	return seen > 0, nil
}
