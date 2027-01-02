package provider

import (
	"context"
	"net/url"
	"slices"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

var (
	errUnknownShow       = reject("BetaSeries ne connaît pas cette série")
	errMissingShowID     = reject("Cette série n'a ni identifiant TVDB ni identifiant IMDb")
	errUnsupportedTitle  = reject("BetaSeries ne prend ce changement en charge que pour les films et les séries")
	errDoubtfulList      = postpone("BetaSeries n'a pas donné la liste complète de vos titres, le retrait sera envoyé plus tard")
	errUnidentifiedTitle = postpone("Ce titre n'a pas d'identifiant, le retrait sera envoyé à la prochaine synchronisation")
)

// titleList is a list of the member, and whether none is missing.
type titleList struct {
	titles     []knownTitle
	isComplete bool
}

// titleReader returns titles of the member, and whether none is missing.
type titleReader func(ctx context.Context, conn connection) ([]knownTitle, bool, error)

// findListed returns the event's title as one of two lists has it, and the path
// of its calls. It returns nil only if the title is certainly not listed. It
// looks in the lists because Silo may know the title only by an ID that
// BetaSeries cannot look up, or by a wrong one.
func (s *Server) findListed(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent, shows, movies titleReader) (*knownTitle, string, error) {
	media := withKeyID(event)
	path, prefix, read, namespaces := showsPath, showKey, shows, []string{"tvdb", "tmdb", "imdb"}
	switch media.GetMediaType() {
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES:
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE:
		path, prefix, read, namespaces = moviesPath, movieKey, movies, []string{"tmdb", "imdb"}
	default:
		return nil, "", errUnsupportedTitle
	}
	listName := event.GetOperation().String() + path
	list, isRead := current.lists[listName]
	if !isRead {
		var err error
		if list.titles, list.isComplete, err = read(ctx, current.conn); err != nil {
			return nil, "", err
		}
		current.lists[listName] = list
	}
	if found := match(list.titles, event.GetProviderItemKey(), media.GetExternalIds(), namespaces); found != nil {
		return found, path, nil
	}
	if !list.isComplete {
		return nil, "", errDoubtfulList
	}
	if !strings.HasPrefix(event.GetProviderItemKey(), prefix) && !hasAny(media.GetExternalIds(), namespaces) {
		return nil, "", errUnidentifiedTitle
	}
	_, err := s.fetchMember(ctx, current.conn) // a refused token makes the list look empty
	return nil, path, err
}

// match returns the title with this key, or else with one of these IDs, in the
// order in which Silo trusts them.
func match(titles []knownTitle, key string, ids map[string]string, namespaces []string) *knownTitle {
	for i := range titles {
		if titles[i].Key == key {
			return &titles[i]
		}
	}
	for _, namespace := range namespaces {
		for i := range titles {
			if id := titles[i].media().GetExternalIds()[namespace]; id != "" && id == ids[namespace] {
				return &titles[i]
			}
		}
	}
	return nil
}

func hasAny(ids map[string]string, namespaces []string) bool {
	return slices.ContainsFunc(namespaces, func(namespace string) bool { return ids[namespace] != "" })
}

// noEpisode is the last episode seen of a show that was never started.
const noEpisode = "S00E00"

const (
	showsPath  = "/shows"
	moviesPath = "/movies"
)

// findTitle returns the movie or show of an event, and the path of its calls.
func (s *Server) findTitle(ctx context.Context, conn connection, event *pluginv1.WatchSyncEvent) (title, string, error) {
	media := withKeyID(event)
	switch media.GetMediaType() {
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES:
		found, err := s.findShowBy(ctx, conn, append(keyQueries(event, showKey), showQueries(media)...))
		return found, showsPath, err
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE:
		found, err := s.findMovieBy(ctx, conn, append(keyQueries(event, movieKey), movieQueries(media)...))
		return found, moviesPath, err
	default:
		return title{}, "", errUnsupportedTitle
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
	notFound := error(errUnknownShow)
	for _, query := range queries {
		var answer struct {
			Show struct {
				ID        int       `json:"id"`
				InAccount bool      `json:"in_account"`
				Status    looseText `json:"status"`
				User      struct {
					Favorited bool         `json:"favorited"`
					Archived  bool         `json:"archived"`
					Last      string       `json:"last"`
					Remaining episodesLeft `json:"remaining"`
				} `json:"user"`
				Notes notes `json:"notes"`
			} `json:"show"`
		}
		err := s.api.get(ctx, conn, "/shows/display", query, &answer)
		if err != nil && asFailure(err).kind != failureNotFound {
			return title{}, err
		}
		if show := answer.Show; show.ID != 0 {
			return title{
				id: show.ID, inAccount: show.InAccount, watched: show.User.Last != noEpisode,
				favorited: show.User.Favorited, archived: show.User.Archived, note: int(show.Notes.User),
				status: show.Status, remaining: show.User.Remaining,
			}, nil
		}
		if err == nil {
			notFound = &apiFailure{kind: failureItem} // for an unknown show, BetaSeries answers with an error
		}
	}
	return title{}, notFound
}
