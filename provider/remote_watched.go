package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// looseInt reads a number that BetaSeries may send as text, null or anything
// else. What is not a number is 0.
type looseInt int

func (n *looseInt) UnmarshalJSON(data []byte) error {
	value, _ := strconv.Atoi(strings.Trim(string(data), `"`))
	*n = looseInt(value)
	return nil
}

// looseText reads a text that BetaSeries may leave out. Anything else is empty.
type looseText string

func (s *looseText) UnmarshalJSON(data []byte) error {
	var text string
	_ = json.Unmarshal(data, &text)
	*s = looseText(text)
	return nil
}

// lenient reads a list even if some of its values have an unexpected type: they
// are left empty, so that one odd title does not hide the others.
type lenient struct{ out any }

func (l *lenient) UnmarshalJSON(data []byte) error {
	err := json.Unmarshal(data, l.out)
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) && strings.Contains(mismatch.Field, ".") { // not the list itself
		return nil
	}
	return err
}

// rewatches are the plays after the first. Only BetaSeries club members can
// record them: see sendRewatch.
type rewatches struct {
	total int
	dates []string
}

// UnmarshalJSON accepts anything: an unusual value must not hide the first play.
func (r *rewatches) UnmarshalJSON(data []byte) error {
	var found struct {
		Total looseInt        `json:"total"`
		Dates json.RawMessage `json:"dates"`
	}
	_ = json.Unmarshal(data, &found)
	var dates []string
	_ = json.Unmarshal(found.Dates, &dates)
	*r = rewatches{total: max(0, int(found.Total)), dates: dates}
	return nil
}

type seenEpisode struct {
	ID      looseInt `json:"id"`
	TVDBID  looseInt `json:"thetvdb_id"`
	Season  looseInt `json:"season"`
	Episode looseInt `json:"episode"`
	Title   string   `json:"title"`
	User    struct {
		Seen    bool      `json:"seen"`
		Date    string    `json:"seen_date"`
		Rewatch rewatches `json:"rewatch"`
	} `json:"user"`
}

type listedMovie struct {
	ID     looseInt `json:"id"`
	Title  string   `json:"title"`
	Year   looseInt `json:"production_year"`
	IMDbID string   `json:"imdb_id"`
	TMDBID looseInt `json:"tmdb_id"`
	User   struct {
		Date    string    `json:"date"`
		Rewatch rewatches `json:"rewatch"`
	} `json:"user"`
}

type showDetails struct {
	Title  string   `json:"title"`
	Year   looseInt `json:"creation"`
	IMDbID string   `json:"imdb_id"`
	TMDBID looseInt `json:"themoviedb_id"`
	TVDBID looseInt `json:"thetvdb_id"`
}

// readShow returns up to room watched episodes of the plan's first show.
func (s *Server) readShow(ctx context.Context, conn connection, plan readPlan, room int) ([]*pluginv1.WatchSyncRemoteState, readPlan, error) {
	query := url.Values{"id": {strconv.Itoa(plan.Shows[0])}}
	var details struct {
		Show showDetails `json:"show"`
	}
	if err := s.api.get(ctx, conn, "/shows/display", query, &lenient{&details}); err != nil {
		return nil, plan, err
	}
	var answer struct {
		Episodes []seenEpisode     `json:"episodes"`
		Errors   []json.RawMessage `json:"errors"`
	}
	if err := s.api.get(ctx, conn, "/shows/episodes", query, &lenient{&answer}); err != nil {
		return nil, plan, err
	}
	if len(answer.Episodes) == 0 && len(answer.Errors) > 0 {
		return nil, plan, &apiFailure{kind: failureItem} // not a show without episodes
	}
	var items []*pluginv1.WatchSyncRemoteState
	for position, episode := range answer.Episodes {
		if position < plan.Episode || !episode.User.Seen || episode.ID == 0 || (plan.Next.NoSpecials && episode.isSpecial()) {
			continue
		}
		if len(items) == room {
			plan.Episode = position
			return items, plan, nil
		}
		if watched := watchedState(episode.User.Date, episode.User.Rewatch); watched != nil {
			items = append(items, episode.state(details.Show, watched))
		} else {
			plan.Undated++
		}
	}
	plan.Shows, plan.Episode = plan.Shows[1:], 0
	plan.ShowsRead++
	return items, plan, nil
}

// readMovies returns up to room watched movies.
func (s *Server) readMovies(ctx context.Context, conn connection, plan readPlan, room int) ([]*pluginv1.WatchSyncRemoteState, readPlan, error) {
	movies, total, err := s.fetchMovies(ctx, conn, stateWatched, plan.MovieStart, room, url.Values{})
	if err != nil {
		return nil, plan, err
	}
	if len(movies) == 0 && total == noTotal {
		return nil, plan, &apiFailure{kind: failureItem} // an error, not the end of the list
	}
	var items []*pluginv1.WatchSyncRemoteState
	for _, movie := range movies {
		if watched := watchedState(movie.User.Date, movie.User.Rewatch); watched != nil {
			items = append(items, movie.state(watched))
		} else {
			plan.Undated++
		}
	}
	plan.MovieStart += len(movies)
	plan.Movies -= len(movies)
	if len(movies) < room {
		plan.Movies = 0
	}
	return items, plan, nil
}

// fetchMovies returns part of the movies in a state, the last added first, and
// how many there are in all.
func (s *Server) fetchMovies(ctx context.Context, conn connection, state, start, limit int, query url.Values) ([]listedMovie, int, error) {
	query.Set("state", strconv.Itoa(state))
	query.Set("order", "added")
	query.Set("start", strconv.Itoa(start))
	query.Set("limit", strconv.Itoa(limit))
	var answer struct {
		Movies []listedMovie `json:"movies"`
		listEnd
	}
	if err := s.api.get(ctx, conn, "/movies/member", query, &lenient{&answer}); err != nil {
		return nil, 0, err
	}
	return answer.Movies, answer.total(), nil
}

func (e seenEpisode) isSpecial() bool { return e.Season == 0 && e.Episode > 0 }

func (e seenEpisode) state(show showDetails, watched *pluginv1.WatchSyncRemoteWatchedState) *pluginv1.WatchSyncRemoteState {
	return &pluginv1.WatchSyncRemoteState{
		ProviderItemKey: "bs:episode:" + strconv.Itoa(int(e.ID)),
		Media: &pluginv1.WatchSyncMedia{
			MediaType:         pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE,
			Title:             e.Title,
			ExternalIds:       externalIDs("", 0, e.TVDBID),
			SeriesTitle:       show.Title,
			SeriesYear:        int32(show.Year),
			SeriesExternalIds: externalIDs(show.IMDbID, show.TMDBID, show.TVDBID),
			SeasonNumber:      int32(e.Season),
			EpisodeNumber:     int32(e.Episode),
		},
		Watched: watched,
	}
}

func (m listedMovie) state(watched *pluginv1.WatchSyncRemoteWatchedState) *pluginv1.WatchSyncRemoteState {
	return &pluginv1.WatchSyncRemoteState{ProviderItemKey: movieKey + strconv.Itoa(int(m.ID)), Media: m.media(), Watched: watched}
}

func (m listedMovie) media() *pluginv1.WatchSyncMedia {
	return &pluginv1.WatchSyncMedia{
		MediaType:   pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE,
		Title:       m.Title,
		Year:        int32(m.Year),
		ExternalIds: externalIDs(m.IMDbID, m.TMDBID, 0),
	}
}

func (d showDetails) media() *pluginv1.WatchSyncMedia {
	return &pluginv1.WatchSyncMedia{
		MediaType:   pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_SERIES,
		Title:       d.Title,
		Year:        int32(d.Year),
		ExternalIds: externalIDs(d.IMDbID, d.TMDBID, d.TVDBID),
	}
}

func externalIDs(imdbID string, tmdbID, tvdbID looseInt) map[string]string {
	ids := map[string]string{}
	if imdbIDPattern.MatchString(imdbID) {
		ids["imdb"] = imdbID
	}
	if tmdbID > 0 {
		ids["tmdb"] = strconv.Itoa(int(tmdbID))
	}
	if tvdbID > 0 {
		ids["tvdb"] = strconv.Itoa(int(tvdbID))
	}
	return ids
}

// watchedState returns nil if no play has a date: Silo cannot use it then.
func watchedState(date string, again rewatches) *pluginv1.WatchSyncRemoteWatchedState {
	var last time.Time
	for _, text := range append([]string{date}, again.dates...) {
		if at, ok := parseWatchDate(text); ok && at.After(last) {
			last = at
		}
	}
	if last.IsZero() {
		return nil
	}
	return &pluginv1.WatchSyncRemoteWatchedState{PlayCount: int32(1 + again.total), LastWatchedAt: timestamppb.New(last)}
}

// parseWatchDate reads a date of BetaSeries, which uses 1970 for an unknown one.
// When the clocks go back, an hour happens twice. The date is then read as the
// first one: if that is wrong, Silo may list the play twice, but it does not take
// it for a newer one.
func parseWatchDate(text string) (time.Time, bool) {
	at, err := time.ParseInLocation(apiDateFormat, text, betaSeriesZone)
	if err != nil || at.Year() <= 1970 {
		return time.Time{}, false
	}
	if earlier := at.Add(-time.Hour); earlier.Format(apiDateFormat) == text {
		at = earlier
	}
	return at, true
}
