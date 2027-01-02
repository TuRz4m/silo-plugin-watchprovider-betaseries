package provider

import (
	"context"
	"net/url"
	"strconv"
	"sync"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// justAdded is how old an addition may be to count as made by hand just now. At
// a scheduled sync, Silo gives the day the title joined its list instead.
const justAdded = 10 * time.Minute

// lockMember keeps a title that is being marked as watched from being removed
// or marked as to watch: Silo takes a finished movie off the watchlist while it
// sends the play. It also keeps two reports of one play from both being added as
// a rewatch. It returns what unlocks.
func (s *Server) lockMember(conn connection) func() {
	lock, _ := s.writes.LoadOrStore(conn.token, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	return lock.(*sync.Mutex).Unlock
}

// addToWatchlist follows a show, or marks a movie as to watch. It leaves alone
// what the account already has: a watched movie would no longer be watched, and
// the member archived a show or ruled out a movie on purpose. But a show put back
// by hand leaves the archives, where taking it off the list had sent it.
func (s *Server) addToWatchlist(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	defer s.lockMember(current.conn)()
	found, path, err := s.findTitle(ctx, current.conn, event)
	if err != nil {
		return false, err
	}
	id := url.Values{"id": {strconv.Itoa(found.id)}}
	if found.inAccount {
		if at := event.GetOccurredAt(); !found.archived || at == nil || s.now().Sub(at.AsTime()) > justAdded {
			return false, nil
		}
		return true, s.api.remove(ctx, current.conn, "/shows/archive", id)
	}
	if path == showsPath {
		return true, s.api.post(ctx, current.conn, "/shows/show", id)
	}
	id.Set("state", strconv.Itoa(stateToWatch))
	id.Set("mail", "0") // BetaSeries signs the member up for alerts by default
	id.Set("twitter", "0")
	return true, s.api.post(ctx, current.conn, "/movies/movie", id)
}

// removeFromWatchlist takes a title off without losing anything else: a show that
// was started or is a favorite is archived, and a favorite movie stays. A watched
// movie is not on the list. It looks at the title again just before, as it may
// have been watched since the list was read.
func (s *Server) removeFromWatchlist(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	listed, path, err := s.findListed(ctx, current, event, s.accountShows, s.moviesToWatch)
	if err != nil || listed == nil {
		return false, err
	}
	defer s.lockMember(current.conn)()
	id := url.Values{"id": {listed.id()}}
	if path == moviesPath {
		movie, err := s.findMovieBy(ctx, current.conn, []url.Values{id})
		if err != nil || movie.watched || movie.favorited {
			return false, err
		}
		return true, s.api.remove(ctx, current.conn, "/movies/movie", id)
	}
	show, err := s.findShowBy(ctx, current.conn, []url.Values{id})
	delete(current.played, show.id) // taken off after that play
	switch {
	case err != nil || show.archived:
		return false, err
	case show.watched || show.favorited:
		return true, s.api.post(ctx, current.conn, "/shows/archive", id)
	default:
		return true, s.api.remove(ctx, current.conn, "/shows/show", id)
	}
}
