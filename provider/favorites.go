package provider

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

var (
	errUnknownShow          = reject("BetaSeries ne connaît pas cette série")
	errMissingShowID        = reject("Cette série n'a ni identifiant TVDB ni identifiant IMDb")
	errFavoriteNeedsWatch   = postpone("BetaSeries n'accepte en favori que les films de votre compte : ce film sera envoyé une fois vu ou ajouté à vos films à voir")
	errDoubtfulFavorites    = postpone("BetaSeries n'a pas donné la liste complète des favoris, le retrait sera envoyé plus tard")
	errUnidentifiedFavorite = postpone("Ce titre n'a pas d'identifiant, le retrait sera envoyé à la prochaine synchronisation")
	errUnsupportedFavorite  = reject("Seuls les films et les séries peuvent être des favoris")
)

// addFavorite adds the show to the account first if needed: BetaSeries says yes
// but does nothing for a title outside the account. It does not do so for a
// movie, which would have to be marked as watched or to watch.
func (s *Server) addFavorite(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	found, path, err := s.findFavorite(ctx, current.conn, event)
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
	id, path, err := s.findInFavorites(ctx, current.conn, event)
	if err != nil || id == "" {
		return false, err
	}
	return true, s.api.remove(ctx, current.conn, path+"/favorite", url.Values{"id": {id}})
}

// findInFavorites returns the BetaSeries ID of the event's title, or nothing if
// it is not a favorite. It looks in the list of favorites because Silo may know
// the title only by an ID that BetaSeries cannot look up, or by a wrong one.
func (s *Server) findInFavorites(ctx context.Context, conn connection, event *pluginv1.WatchSyncEvent) (string, string, error) {
	media := withKeyID(event)
	path, prefix, read, namespaces := showsPath, showKey, s.favoriteShows, []string{"tvdb", "tmdb", "imdb"}
	switch media.GetMediaType() {
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES:
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE:
		path, prefix, read, namespaces = moviesPath, movieKey, s.favoriteMovies, []string{"tmdb", "imdb"}
	default:
		return "", "", errUnsupportedFavorite
	}
	favorites, isComplete, err := read(ctx, conn)
	if err != nil {
		return "", "", err
	}
	if found := match(favorites, event.GetProviderItemKey(), media.GetExternalIds(), namespaces); found != "" {
		return strings.TrimPrefix(found, prefix), path, nil
	}
	if !isComplete {
		return "", "", errDoubtfulFavorites
	}
	if !strings.HasPrefix(event.GetProviderItemKey(), prefix) && !hasAny(media.GetExternalIds(), namespaces) {
		return "", "", errUnidentifiedFavorite
	}
	_, err = s.fetchMember(ctx, conn) // a refused token makes the list look empty
	return "", path, err
}

// match returns the key of the favorite with this key, or else with one of these
// IDs, in the order in which Silo trusts them.
func match(favorites []favorite, key string, ids map[string]string, namespaces []string) string {
	for _, title := range favorites {
		if title.Key == key {
			return key
		}
	}
	for _, namespace := range namespaces {
		for _, title := range favorites {
			if id := title.media().GetExternalIds()[namespace]; id != "" && id == ids[namespace] {
				return title.Key
			}
		}
	}
	return ""
}

func hasAny(ids map[string]string, namespaces []string) bool {
	return slices.ContainsFunc(namespaces, func(namespace string) bool { return ids[namespace] != "" })
}

const (
	showsPath  = "/shows"
	moviesPath = "/movies"
)

// findFavorite returns the event's title and the path of its calls.
func (s *Server) findFavorite(ctx context.Context, conn connection, event *pluginv1.WatchSyncEvent) (title, string, error) {
	media := withKeyID(event)
	switch media.GetMediaType() {
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES:
		found, err := s.findShowBy(ctx, conn, append(keyQueries(event, showKey), showQueries(media)...))
		return found, showsPath, err
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE:
		found, err := s.findMovieBy(ctx, conn, append(keyQueries(event, movieKey), movieQueries(media)...))
		return found, moviesPath, err
	default:
		return title{}, "", errUnsupportedFavorite
	}
}

// keyQueries looks for the title by its BetaSeries ID, if the event has one.
func keyQueries(event *pluginv1.WatchSyncEvent, prefix string) []url.Values {
	if id, ok := strings.CutPrefix(event.GetProviderItemKey(), prefix); ok && numericIDPattern.MatchString(id) {
		return []url.Values{{"id": {id}}}
	}
	return nil
}

// withKeyID adds the ID of a key made by Silo, such as "tvdb:81189", to those of
// the title: a removal may come with nothing else.
func withKeyID(event *pluginv1.WatchSyncEvent) *pluginv1.WatchSyncMedia {
	ids := map[string]string{}
	if namespace, id, ok := strings.Cut(event.GetProviderItemKey(), ":"); ok {
		ids[namespace] = id
	}
	for namespace, id := range event.GetMedia().GetExternalIds() {
		ids[namespace] = id
	}
	return &pluginv1.WatchSyncMedia{MediaType: event.GetMedia().GetMediaType(), ExternalIds: ids}
}

func showQueries(media *pluginv1.WatchSyncMedia) []url.Values {
	var queries []url.Values
	if tvdbID := media.GetExternalIds()["tvdb"]; numericIDPattern.MatchString(tvdbID) {
		queries = append(queries, url.Values{"thetvdb_id": {tvdbID}})
	}
	if imdbID := media.GetExternalIds()["imdb"]; imdbIDPattern.MatchString(imdbID) {
		queries = append(queries, url.Values{"imdb_id": {imdbID}})
	}
	return queries
}

// findShowBy returns the show that the first successful query finds.
func (s *Server) findShowBy(ctx context.Context, conn connection, queries []url.Values) (title, error) {
	if len(queries) == 0 {
		return title{}, errMissingShowID
	}
	for _, query := range queries {
		var answer struct {
			Show struct {
				ID        int  `json:"id"`
				InAccount bool `json:"in_account"`
				User      struct {
					Favorited bool `json:"favorited"`
				} `json:"user"`
			} `json:"show"`
		}
		err := s.api.get(ctx, conn, "/shows/display", query, &answer)
		if err != nil && asFailure(err).kind != failureNotFound {
			return title{}, err
		}
		if show := answer.Show; show.ID != 0 {
			return title{id: show.ID, inAccount: show.InAccount, favorited: show.User.Favorited}, nil
		}
	}
	return title{}, errUnknownShow
}
