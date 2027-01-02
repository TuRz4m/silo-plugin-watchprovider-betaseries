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
	stateToWatch  = 0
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

// postponement says why an event cannot be sent yet. Its text is shown to the
// user.
type postponement struct{ error }

func postpone(message string) postponement { return postponement{errors.New(message)} }

var (
	errUnknownEpisode   = reject("BetaSeries ne connaît pas cet épisode")
	errUnknownMovie     = reject("BetaSeries ne connaît pas ce film")
	errMissingEpisodeID = reject("Cet épisode n'a pas d'identifiant TVDB, requis par BetaSeries")
	errMissingMovieID   = reject("Ce film n'a ni identifiant IMDb ni identifiant TMDB")
	errUnsupportedMedia = reject("Seuls les films et les épisodes peuvent être marqués comme vus")
)

func mustLoadZone(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		panic(err) // cannot happen: the zones are built in
	}
	return zone
}

// title is an episode, a movie or a show on BetaSeries, as the member has it.
type title struct {
	id        int
	watched   bool // for a show, at least one episode
	inAccount bool // movies and shows only, like favorited
	favorited bool
	archived  bool      // shows only
	note      int       // the member's, 0 without one
	status    looseText // shows only, like remaining
	remaining episodesLeft
	// The plays, with their dates as BetaSeries writes them. Episodes and movies only.
	firstWatch string
	rewatches  rewatches
	show       episodeShow // episodes only
}

type apiEpisode struct {
	ID      int `json:"id"`
	TVDBID  int `json:"thetvdb_id"`
	Season  int `json:"season"`
	Episode int `json:"episode"`
	User    struct {
		Seen    bool      `json:"seen"`
		Date    looseText `json:"seen_date"`
		Rewatch rewatches `json:"rewatch"`
	} `json:"user"`
	Show episodeShow `json:"show"`
}

func (e apiEpisode) title() title {
	return title{id: e.ID, watched: e.User.Seen, firstWatch: string(e.User.Date), rewatches: e.User.Rewatch, show: e.Show}
}

// markWatched marks the event's title, or adds a rewatch to one that already is:
// marking it again would replace the date. It reports whether BetaSeries changed.
func (s *Server) markWatched(ctx context.Context, current *batch, event *pluginv1.WatchSyncEvent) (bool, error) {
	form := url.Values{}
	if event.GetOccurredAt() != nil {
		form.Set("date", apiDate(event.GetOccurredAt().AsTime()))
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
	if err != nil {
		return false, err
	}
	found.watched = found.watched || current.marked[key]
	switch current.stepFor(found, event) {
	case markFirst:
		if err := mark(); err != nil {
			return false, err
		}
		current.marked[key] = true
		current.notePlay(found, event)
		return true, nil
	case addRewatch:
		return s.sendRewatch(ctx, current, found.id, event)
	default:
		return false, nil
	}
}

func (s *Server) markEpisode(ctx context.Context, conn connection, episode title, form url.Values) error {
	form.Set("id", strconv.Itoa(episode.id))
	form.Set("bulk", "false") // or every earlier episode is marked too
	defer s.lockMember(conn)()
	return s.api.post(ctx, conn, "/episodes/watched", form)
}

// markMovie turns alerts off: BetaSeries signs the member up for them by default.
func (s *Server) markMovie(ctx context.Context, conn connection, movie title, form url.Values) error {
	form.Set("id", strconv.Itoa(movie.id))
	form.Set("state", strconv.Itoa(stateWatched))
	form.Set("mail", "0")
	form.Set("twitter", "0")
	defer s.lockMember(conn)()
	return s.api.post(ctx, conn, "/movies/movie", form)
}

// findEpisode uses the episode's TVDB ID, then the show's TVDB ID and the
// episode's number.
func (s *Server) findEpisode(ctx context.Context, current *batch, media *pluginv1.WatchSyncMedia) (title, error) {
	tvdbID := episodeTVDBID(media)
	if tvdbID != "" {
		episodes := current.episodes
		if episodes == nil { // the lookup of the whole batch failed
			var err error
			if episodes, err = s.lookUpEpisodes(ctx, current.conn, []string{tvdbID}); err != nil {
				return title{}, err
			}
		}
		if episode, known := episodes[tvdbID]; known {
			return episode, nil
		}
	}
	return s.findEpisodeByNumber(ctx, current.conn, media, tvdbID)
}

// findEpisodeByNumber skips an episode whose TVDB ID is not the wanted one, if
// there is one: the two sites then count episodes differently.
func (s *Server) findEpisodeByNumber(ctx context.Context, conn connection, media *pluginv1.WatchSyncMedia, tvdbID string) (title, error) {
	showID := media.GetSeriesExternalIds()["tvdb"]
	if !numericIDPattern.MatchString(showID) || media.GetEpisodeNumber() <= 0 {
		if tvdbID != "" {
			return title{}, errUnknownEpisode
		}
		return title{}, errMissingEpisodeID
	}
	season, number := int(media.GetSeasonNumber()), int(media.GetEpisodeNumber())
	var answer struct {
		Episodes []apiEpisode `json:"episodes"`
	}
	err := s.api.get(ctx, conn, "/shows/episodes", url.Values{
		"thetvdb_id": {showID}, "season": {strconv.Itoa(season)}, "episode": {strconv.Itoa(number)},
	}, &answer)
	if err != nil && asFailure(err).kind != failureNotFound {
		return title{}, err
	}
	for _, episode := range answer.Episodes {
		isOther := tvdbID != "" && episode.TVDBID != 0 && strconv.Itoa(episode.TVDBID) != tvdbID
		if episode.ID != 0 && episode.Season == season && episode.Episode == number && !isOther {
			return episode.title(), nil
		}
	}
	return title{}, errUnknownEpisode
}

// displayEpisodes returns the episodes BetaSeries knows. The IDs are its own or
// those of TVDB, as idName says.
func (s *Server) displayEpisodes(ctx context.Context, conn connection, idName string, ids []string) ([]apiEpisode, error) {
	// For a single ID, BetaSeries answers in another format, and with a general
	// error if it is unknown. Repeating the first one always gives a list.
	query := url.Values{idName: {ids[0] + "," + strings.Join(ids, ",")}}
	var answer struct {
		Episodes []apiEpisode `json:"episodes"`
		Episode  apiEpisode   `json:"episode"` // in case repeating is not enough
	}
	err := s.api.get(ctx, conn, "/episodes/display", query, &answer)
	if answer.Episode.ID != 0 {
		return []apiEpisode{answer.Episode}, err
	}
	return answer.Episodes, err
}

// lookUpEpisodes returns the episodes BetaSeries knows, by TVDB ID.
func (s *Server) lookUpEpisodes(ctx context.Context, conn connection, tvdbIDs []string) (map[string]title, error) {
	episodes, err := s.displayEpisodes(ctx, conn, "thetvdb_id", tvdbIDs)
	if err != nil {
		return nil, err
	}
	found := make(map[string]title, len(episodes))
	for _, episode := range episodes {
		if episode.ID != 0 {
			found[strconv.Itoa(episode.TVDBID)] = episode.title()
		}
	}
	return found, nil
}

func (s *Server) findMovie(ctx context.Context, conn connection, media *pluginv1.WatchSyncMedia) (title, error) {
	return s.findMovieBy(ctx, conn, movieQueries(media))
}

func movieQueries(media *pluginv1.WatchSyncMedia) []url.Values {
	queries := make([]url.Values, 0, 2)
	if imdbID := media.GetExternalIds()["imdb"]; imdbIDPattern.MatchString(imdbID) {
		queries = append(queries, url.Values{"imdb_id": {imdbID}})
	}
	if tmdbID := media.GetExternalIds()["tmdb"]; numericIDPattern.MatchString(tmdbID) {
		queries = append(queries, url.Values{"tmdb_id": {tmdbID}})
	}
	return queries
}

// findMovieBy returns the movie that the first successful query finds.
func (s *Server) findMovieBy(ctx context.Context, conn connection, queries []url.Values) (title, error) {
	if len(queries) == 0 {
		return title{}, errMissingMovieID
	}
	notFound := error(errUnknownMovie)
	for _, query := range queries {
		var answer struct {
			Movie struct {
				ID   int `json:"id"`
				User struct {
					Status    int       `json:"status"`
					Favorited bool      `json:"favorited"`
					Date      looseText `json:"date"`
					Rewatch   rewatches `json:"rewatch"`
				} `json:"user"`
				Notes notes `json:"notes"`
			} `json:"movie"`
		}
		err := s.api.get(ctx, conn, "/movies/movie", query, &answer)
		if err != nil && asFailure(err).kind != failureNotFound {
			return title{}, err
		}
		if movie := answer.Movie; movie.ID != 0 {
			user := movie.User
			return title{
				id: movie.ID, watched: user.Status == stateWatched, inAccount: user.Status >= stateToWatch, favorited: user.Favorited, note: int(movie.Notes.User),
				firstWatch: string(user.Date), rewatches: user.Rewatch,
			}, nil
		}
		if err == nil {
			notFound = &apiFailure{kind: failureItem} // for an unknown movie, BetaSeries answers with an error
		}
	}
	return title{}, notFound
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
