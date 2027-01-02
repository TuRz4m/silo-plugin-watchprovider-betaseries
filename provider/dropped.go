package provider

import (
	"context"
	"errors"
	"net/url"
	"strconv"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// markDropped archives a show that the profile abandoned in Silo. A show outside
// the account is added first, so that other Silo servers learn of it too.
//
// For a show that BetaSeries does not have, nothing changes: Silo would show a
// refusal at every sync, and the profile cannot do anything about it.
func (s *Server) markDropped(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	listed, err := s.findAccountShow(ctx, current, event)
	if err != nil {
		return false, ignoreUnknownShow(err)
	}
	defer s.lockMember(current.conn)()
	var show title
	if listed != nil {
		show, err = s.findShowBy(ctx, current.conn, []url.Values{{"id": {listed.id()}}})
	} else {
		show, _, err = s.findTitle(ctx, current.conn, event)
	}
	if err != nil {
		return false, ignoreUnknownShow(err)
	}
	delete(current.played, show.id) // abandoned after that play
	// Another server may still offer a show archived when it was finished. Only a
	// new date in the archives tells it that the show is now abandoned.
	if show.archived && isFinishedShow(show.status, show.remaining) {
		return false, nil
	}
	form := url.Values{"id": {strconv.Itoa(show.id)}}
	if !show.inAccount {
		if err := s.api.post(ctx, current.conn, "/shows/show", form); err != nil {
			return false, err
		}
	}
	return true, s.api.post(ctx, current.conn, "/shows/archive", form)
}

// unmarkDropped takes a show out of the archives. But one that is there because it
// is finished stays: Silo sends this too when the profile watches the last episode
// of a show abandoned before.
func (s *Server) unmarkDropped(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	listed, err := s.findAccountShow(ctx, current, event)
	if err != nil || listed == nil {
		return false, ignoreUnknownShow(err)
	}
	defer s.lockMember(current.conn)()
	id := url.Values{"id": {listed.id()}}
	show, err := s.findShowBy(ctx, current.conn, []url.Values{id})
	if err != nil || !show.archived || current.archiveFinished && isFinishedShow(show.status, show.remaining) {
		return false, ignoreUnknownShow(err)
	}
	return true, s.api.remove(ctx, current.conn, "/shows/archive", id)
}

// findAccountShow returns nil only if the show is certainly not in the account.
func (s *Server) findAccountShow(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (*knownTitle, error) {
	if event.GetMedia().GetMediaType() != pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES {
		return nil, errUnsupportedTitle
	}
	listed, _, err := s.findListed(ctx, current, event, s.accountShows, nil)
	return listed, err
}

// ignoreUnknownShow keeps only the errors that another try may solve.
func ignoreUnknownShow(err error) error {
	for _, unknown := range []error{errUnknownShow, errMissingShowID, errUnidentifiedTitle} {
		if errors.Is(err, unknown) {
			return nil
		}
	}
	if asFailure(err).kind == failureNotFound {
		return nil
	}
	return err
}
