package provider

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// samePlayWindow is how far apart two reports of one play may be. It only matters
// around midnight, as plays on the same day always count as one.
const samePlayWindow = 2 * time.Minute

// watchStep is what a finished play changes on BetaSeries.
type watchStep int

const (
	leaveAlone watchStep = iota
	markFirst            // the title was not watched yet
	addRewatch
)

// stepFor decides what to do with a play of a title. BetaSeries keeps the same
// rewatch as often as it gets it, and Silo may send a play several times. So a
// play counts as a rewatch only on a day without any other.
func (b *batch) stepFor(known title, event *pluginv1.WatchSyncEvent) watchStep {
	if !known.watched {
		return markFirst
	}
	// Another tool may have sent old plays already, with slightly other dates.
	isOld := event.GetOccurredAt() == nil || event.GetOccurredAt().AsTime().Before(b.conn.connectedAt)
	if !b.rewatches || isOld {
		return leaveAlone
	}
	play, _ := wallClock(apiDate(event.GetOccurredAt().AsTime()))
	if first, dated := wallClock(known.firstWatch); dated && (play.Before(first) || isSamePlay(play, first)) {
		return leaveAlone
	}
	if known.rewatches.total > len(known.rewatches.dates) { // one of them may be this play
		return leaveAlone
	}
	for _, text := range known.rewatches.dates {
		if rewatch, dated := wallClock(text); dated && isSamePlay(play, rewatch) {
			return leaveAlone
		}
	}
	return addRewatch
}

// sendRewatch adds a play to a title that is already watched. It first reads the
// title again, with the member locked: Silo may send the play at the same time
// from its history, and BetaSeries would keep both.
func (s *Server) sendRewatch(ctx context.Context, current *batch, id int, event *pluginv1.WatchSyncEvent) (bool, error) {
	defer s.lockMember(current.conn)()
	isMovie := event.GetMedia().GetMediaType() == pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE
	known, err := s.readPlays(ctx, current.conn, isMovie, id)
	isGone := errors.Is(err, errUnknownEpisode) || errors.Is(err, errUnknownMovie) || asFailure(err).kind == failureNotFound
	if err != nil && !isGone {
		return false, err
	}
	// It was found and watched a moment ago. An error or a token refused since then
	// can look like this too.
	if isGone || !known.watched {
		return false, postpone("BetaSeries n'indique plus ce titre comme vu, le revisionnage sera renvoyé plus tard")
	}
	if current.stepFor(known, event) != addRewatch {
		return false, nil
	}
	path, form := "/movies/rewatch", url.Values{"id": {strconv.Itoa(id)}, "date": {apiDate(event.GetOccurredAt().AsTime())}}
	if !isMovie {
		path = "/episodes/rewatch"
		form.Set("bulk", "false") // or every earlier episode is rewatched too
	}
	err = s.api.post(ctx, current.conn, path, form)
	if asFailure(err).code == codeClubOnly {
		// Silo shows no reason for a refused play, and would send it again.
		current.rewatches = false
		return false, nil
	}
	return err == nil, err
}

// readPlays returns an episode or a movie by its BetaSeries ID.
func (s *Server) readPlays(ctx context.Context, conn connection, isMovie bool, id int) (title, error) {
	if isMovie {
		return s.findMovieBy(ctx, conn, []url.Values{{"id": {strconv.Itoa(id)}}})
	}
	episodes, err := s.displayEpisodes(ctx, conn, "id", []string{strconv.Itoa(id)})
	if err != nil {
		return title{}, err
	}
	for _, episode := range episodes {
		if episode.ID == id {
			return episode.title(), nil
		}
	}
	return title{}, errUnknownEpisode
}

func isSamePlay(a, b time.Time) bool {
	return a.Format(time.DateOnly) == b.Format(time.DateOnly) || a.Sub(b).Abs() <= samePlayWindow
}

// apiDate writes a date as BetaSeries wants it.
func apiDate(at time.Time) string { return at.In(betaSeriesZone).Format(apiDateFormat) }

// wallClock reads a date of BetaSeries as what a clock in Paris showed, to compare
// it with others. Unlike parseWatchDate, it does not have to guess which hour is
// meant when the clocks go back.
func wallClock(text string) (time.Time, bool) {
	at, err := time.Parse(apiDateFormat, text)
	return at, err == nil && at.Year() > 1970 // 1970 stands for an unknown date
}
