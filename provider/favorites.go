package provider

import (
	"context"
	"net/url"
	"strconv"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

var errFavoriteNeedsWatch = postpone("BetaSeries n'accepte en favori que les films de votre compte : ce film sera envoyé une fois vu ou ajouté à vos films à voir")

// addFavorite adds the show to the account first if needed: BetaSeries says yes
// but does nothing for a title outside the account. It does not do so for a
// movie, which would have to be marked as watched or to watch.
func (s *Server) addFavorite(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	found, path, err := s.findTitle(ctx, current.conn, event)
	if err != nil || found.favorited {
		return false, err
	}
	form := url.Values{"id": {strconv.Itoa(found.id)}}
	if !found.inAccount {
		if path == moviesPath {
			return false, errFavoriteNeedsWatch
		}
		if err := s.api.post(ctx, current.conn, "/shows/show", form); err != nil {
			return false, err
		}
	}
	return true, s.api.post(ctx, current.conn, path+"/favorite", form)
}

// removeFavorite says that nothing changed only if that is certain: Silo then
// takes the favorite for gone, and would add it back at the next sync.
func (s *Server) removeFavorite(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	found, path, err := s.findListed(ctx, current, event, s.favoriteShows, s.favoriteMovies)
	if err != nil || found == nil {
		return false, err
	}
	return true, s.api.remove(ctx, current.conn, path+"/favorite", url.Values{"id": {found.id()}})
}
