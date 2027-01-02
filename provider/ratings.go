package provider

import (
	"context"
	"errors"
	"net/url"
	"strconv"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// Silo rates from 1 to 10 and BetaSeries from 1 to 5, in whole numbers. An odd
// rating is rounded up, or down if the profile prefers, and so comes back to Silo
// one point higher or lower.
const (
	pointsPerNote = 2
	highestRating = 10
)

var (
	errBadRating          = reject("Cette note n'est pas comprise entre 1 et 10")
	errRatingNeedsAccount = postpone("BetaSeries n'accepte de note que pour les titres de votre compte : elle sera envoyée une fois ce titre vu ou ajouté à votre liste à voir")
	errKeptRating         = postpone("BetaSeries n'a pas effacé votre note de ce film : son service ne le permet pas pour l'instant")
)

func (s *Server) setRating(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	rating := int(event.GetRating())
	if rating < 1 || rating > highestRating {
		return false, errBadRating
	}
	wanted := noteFor(rating, current.roundDown)
	found, path, err := s.findTitle(ctx, current.conn, event)
	if err != nil || found.note == wanted {
		return false, err
	}
	if !found.inAccount {
		return false, errRatingNeedsAccount
	}
	return true, s.api.post(ctx, current.conn, path+"/note", url.Values{"id": {strconv.Itoa(found.id)}, "note": {strconv.Itoa(wanted)}})
}

func noteFor(rating int, roundDown bool) int {
	if roundDown {
		return max(1, rating/pointsPerNote) // BetaSeries has no note of 0
	}
	return (rating + 1) / pointsPerNote
}

// removeRating checks that a movie's note is gone: BetaSeries says yes but keeps
// it. This will work without a change here once BetaSeries does.
func (s *Server) removeRating(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	found, path, err := s.findTitle(ctx, current.conn, event)
	if errors.Is(err, errUnknownShow) || errors.Is(err, errUnknownMovie) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if found.note == 0 {
		_, err := s.fetchMember(ctx, current.conn) // a refused token hides the note
		return false, err
	}
	id := url.Values{"id": {strconv.Itoa(found.id)}}
	if err := s.api.remove(ctx, current.conn, path+"/note", id); err != nil || path == showsPath {
		return true, err
	}
	after, err := s.findMovieBy(ctx, current.conn, []url.Values{id})
	if err == nil && after.note != 0 {
		err = errKeptRating
	}
	return true, err
}
