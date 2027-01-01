package provider

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Silo's container may have no time zones

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	apiDateFormat = "2006-01-02 15:04:05"
	stateWatched  = 1
)

var (
	numericIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
	imdbIDPattern    = regexp.MustCompile(`^tt[0-9]{1,17}$`)

	// betaSeriesZone is the time zone of the dates BetaSeries takes and returns.
	betaSeriesZone = mustLoadZone("Europe/Paris")
)

// rejection says why an event will never be sent. Its text is shown to the user.
type rejection struct{ error }

func reject(message string) rejection { return rejection{errors.New(message)} }

var (
	errUnknownEpisode   = reject("BetaSeries ne connaît pas cet épisode / BetaSeries does not know this episode")
	errUnknownMovie     = reject("BetaSeries ne connaît pas ce film / BetaSeries does not know this movie")
	errMissingEpisodeID = reject("Cet épisode n'a pas d'identifiant TVDB, requis par BetaSeries / This episode has no TVDB ID, which BetaSeries needs")
	errMissingMovieID   = reject("Ce film n'a ni identifiant IMDb ni identifiant TMDB / This movie has neither an IMDb ID nor a TMDB ID")
	errUnsupportedMedia = reject("Seuls les films et les épisodes peuvent être marqués comme vus / Only movies and episodes can be marked as watched")
)

func mustLoadZone(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		panic(err) // cannot happen: the zones are built in
	}
	return zone
}

// title is an episode or a movie on BetaSeries.
type title struct {
	id      int
	showID  int // episodes only
	watched bool
}

type apiEpisode struct {
	ID      int `json:"id"`
	TVDBID  int `json:"thetvdb_id"`
	Season  int `json:"season"`
	Episode int `json:"episode"`
	Show    struct {
		ID int `json:"id"`
	} `json:"show"`
	User struct {
		Seen bool `json:"seen"`
	} `json:"user"`
}

func (e apiEpisode) title() title { return title{id: e.ID, showID: e.Show.ID, watched: e.User.Seen} }

// markWatched marks the event's title, unless it already is: marking it again
// would replace the date. It reports whether BetaSeries changed.
func (s *Server) markWatched(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	form := url.Values{}
	if event.GetOccurredAt() != nil {
		form.Set("date", event.GetOccurredAt().AsTime().In(betaSeriesZone).Format(apiDateFormat))
	}
	var found title
	var key string
	var mark func() error
	var err error
	switch media := event.GetMedia(); media.GetMediaType() {
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE:
		found, err = s.findEpisode(ctx, current, media)
		key = "episode " + strconv.Itoa(found.id)
		mark = func() error { return s.markEpisode(ctx, current.conn, found, form) }
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE:
		found, err = s.findMovie(ctx, current.conn, media)
		key = "movie " + strconv.Itoa(found.id)
		mark = func() error { return s.markMovie(ctx, current.conn, found, form) }
	default:
		err = errUnsupportedMedia
	}
	if err != nil || found.watched || current.marked[key] {
		return false, err
	}
	if err := mark(); asFailure(err).kind == failureAlreadyDone {
		return false, nil
	} else if err != nil {
		return false, err
	}
	current.marked[key] = true
	return true, nil
}

func (s *Server) markEpisode(ctx context.Context, conn connection, episode title, form url.Values) error {
	form.Set("id", strconv.Itoa(episode.id))
	form.Set("bulk", "false") // or every earlier episode is marked too
	err := s.api.post(ctx, conn, "/episodes/watched", form)
	if asFailure(err).kind != failureNotInAccount || episode.showID == 0 {
		return err
	}
	if err := s.api.post(ctx, conn, "/shows/show", url.Values{"id": {strconv.Itoa(episode.showID)}}); err != nil &&
		asFailure(err).kind != failureAlreadyDone {
		return err
	}
	return s.api.post(ctx, conn, "/episodes/watched", form)
}

// markMovie turns alerts off: BetaSeries signs the member up for them by default.
func (s *Server) markMovie(ctx context.Context, conn connection, movie title, form url.Values) error {
	form.Set("id", strconv.Itoa(movie.id))
	form.Set("state", strconv.Itoa(stateWatched))
	form.Set("mail", "0")
	form.Set("twitter", "0")
	return s.api.post(ctx, conn, "/movies/movie", form)
}

// findEpisode uses the episode's TVDB ID. Without one, it uses the show's TVDB
// ID and the episode's number.
func (s *Server) findEpisode(ctx context.Context, current *batch, media *pluginv1.WatchSyncMedia) (title, error) {
	if tvdbID := episodeTVDBID(media); tvdbID != "" {
		if episode, known := current.episodes[tvdbID]; known {
			return episode, nil
		}
		found, err := s.lookUpEpisodes(ctx, current.conn, []string{tvdbID})
		if episode, known := found[tvdbID]; known {
			return episode, nil
		}
		return title{}, notFoundAs(errUnknownEpisode, err)
	}
	showID := media.GetSeriesExternalIds()["tvdb"]
	if !numericIDPattern.MatchString(showID) || media.GetEpisodeNumber() <= 0 {
		return title{}, errMissingEpisodeID
	}
	season, number := int(media.GetSeasonNumber()), int(media.GetEpisodeNumber())
	var answer struct {
		Episodes []apiEpisode `json:"episodes"`
	}
	err := s.api.get(ctx, current.conn, "/shows/episodes", url.Values{
		"thetvdb_id": {showID}, "season": {strconv.Itoa(season)}, "episode": {strconv.Itoa(number)},
	}, &answer)
	for _, episode := range answer.Episodes {
		if episode.ID != 0 && episode.Season == season && episode.Episode == number {
			return episode.title(), nil
		}
	}
	return title{}, notFoundAs(errUnknownEpisode, err)
}

// lookUpEpisodes returns the episodes BetaSeries knows, by TVDB ID.
func (s *Server) lookUpEpisodes(ctx context.Context, conn connection, tvdbIDs []string) (map[string]title, error) {
	var answer struct {
		Episodes []apiEpisode `json:"episodes"`
	}
	if err := s.api.get(ctx, conn, "/episodes/display", url.Values{"thetvdb_id": {strings.Join(tvdbIDs, ",")}}, &answer); err != nil {
		return nil, err
	}
	found := make(map[string]title, len(answer.Episodes))
	for _, episode := range answer.Episodes {
		if episode.ID != 0 {
			found[strconv.Itoa(episode.TVDBID)] = episode.title()
		}
	}
	return found, nil
}

func (s *Server) findMovie(ctx context.Context, conn connection, media *pluginv1.WatchSyncMedia) (title, error) {
	queries := make([]url.Values, 0, 2)
	if imdbID := media.GetExternalIds()["imdb"]; imdbIDPattern.MatchString(imdbID) {
		queries = append(queries, url.Values{"imdb_id": {imdbID}})
	}
	if tmdbID := media.GetExternalIds()["tmdb"]; numericIDPattern.MatchString(tmdbID) {
		queries = append(queries, url.Values{"tmdb_id": {tmdbID}})
	}
	if len(queries) == 0 {
		return title{}, errMissingMovieID
	}
	for _, query := range queries {
		var answer struct {
			Movie struct {
				ID   int `json:"id"`
				User struct {
					Status *int `json:"status"`
				} `json:"user"`
			} `json:"movie"`
		}
		err := s.api.get(ctx, conn, "/movies/movie", query, &answer)
		if err != nil && asFailure(err).kind != failureNotFound {
			return title{}, err
		}
		if movie := answer.Movie; movie.ID != 0 {
			return title{id: movie.ID, watched: movie.User.Status != nil && *movie.User.Status == stateWatched}, nil
		}
	}
	return title{}, errUnknownMovie
}

func episodeTVDBID(media *pluginv1.WatchSyncMedia) string {
	tvdbID := media.GetExternalIds()["tvdb"]
	if media.GetMediaType() != pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE || !numericIDPattern.MatchString(tvdbID) {
		return ""
	}
	return tvdbID
}

// episodeTVDBIDs returns the IDs of the plays to send, each once.
func episodeTVDBIDs(events []*pluginv1.WatchSyncEvent) []string {
	var ids []string
	for _, event := range events {
		if id := episodeTVDBID(event.GetMedia()); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// notFoundAs returns notFound if a lookup found nothing, and err if it failed.
func notFoundAs(notFound rejection, err error) error {
	if err == nil || asFailure(err).kind == failureNotFound {
		return notFound
	}
	return err
}
