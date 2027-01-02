package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	testToken    = "member-token-0123456789"
	testClientID = "public-app-key"
)

var connectedAt = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

type receivedRequest struct {
	route  string // "GET /episodes/display"
	values url.Values
	header http.Header
}

type answer struct {
	status int
	body   string
}

func apiError(code string) *answer {
	return &answer{http.StatusBadRequest, `{"errors":[{"code":` + code + `,"text":"` + testToken + `"}]}`}
}

// fakeTitle is an episode or a movie as the member's account has it.
type fakeTitle struct {
	id      int
	watched bool
	toWatch bool   // movies only
	noTVDB  bool   // episodes only: BetaSeries has no TVDB ID for it
	date    string // as received
	// rewatches are the dates as received, duplicates included.
	rewatches []string
}

// fakeBetaSeries behaves like the BetaSeries API for the calls the plugin
// makes, and keeps what it was told.
type fakeBetaSeries struct {
	*httptest.Server
	mu            sync.Mutex
	episodes      map[string]*fakeTitle // by TVDB ID
	numbered      map[string]string     // "show TVDB ID/season/episode" to episode TVDB ID
	movies        map[string]*fakeTitle // by "imdb_id=tt1" or "tmdb_id=1"
	shows         []*fakeShow           // the account's shows, for history import
	watchedMovies []fakeWatch
	toWatch       []fakeWatch
	ignoredMovies []fakeWatch // the member is not interested
	otherMovies   []fakeWatch // not in the account
	// erasesMovieNotes is how BetaSeries should behave.
	erasesMovieNotes bool
	hidden           map[string]int // "shows" or "movies" in the totals but not in the lists
	refused          bool           // the token is no longer valid
	subscribed       []int          // the member's platforms
	clubMember       bool           // only they can record rewatches
	// unarchivesOnWatch takes a show out of the archives when it is watched. It is
	// not known whether BetaSeries does.
	unarchivesOnWatch bool
	events            []map[string]any // the member's timeline, latest first
	// intercept can answer in place of the API. n counts the calls to a route.
	intercept func(route string, values url.Values, n int) *answer
	header    http.Header
	requests  []receivedRequest
}

func newFakeBetaSeries(t *testing.T) *fakeBetaSeries {
	t.Helper()
	heartless := &fakeTitle{id: 501}
	doomsday := &fakeTitle{id: 901}
	fake := &fakeBetaSeries{
		episodes: map[string]*fakeTitle{"10414192": heartless, "2": {id: 502}, "3": {id: 503}, "4": {id: 504}, "5": {id: 505}},
		numbered: map[string]string{"72108/21/8": "10414192"},
		movies:   map[string]*fakeTitle{"imdb_id=tt21357150": doomsday, "tmdb_id=1003596": doomsday},
		header:   http.Header{},
	}
	fake.Server = httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeBetaSeries) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = r.ParseForm()
	route := r.Method + " " + r.URL.Path
	f.requests = append(f.requests, receivedRequest{route: route, values: r.Form, header: r.Header.Clone()})
	reply := (*answer)(nil)
	if f.intercept != nil {
		reply = f.intercept(route, r.Form, f.count(route))
	}
	if reply == nil {
		reply = f.answer(route, r.Form)
	}
	for name, values := range f.header {
		w.Header()[name] = values
	}
	w.WriteHeader(reply.status)
	_, _ = w.Write([]byte(reply.body))
}

func (f *fakeBetaSeries) answer(route string, values url.Values) *answer {
	switch route {
	case "GET /members/infos":
		if f.refused {
			return apiError("2001")
		}
		return success("member", map[string]any{"id": 4242, "login": "Someone"})
	case "GET /episodes/display":
		return f.displayEpisodes(values)
	case "GET /shows/episodes":
		if values.Has("id") {
			return f.answerLibrary(route, values)
		}
		key := values.Get("thetvdb_id") + "/" + values.Get("season") + "/" + values.Get("episode")
		if episode := f.describe(f.numbered[key]); episode != nil {
			return success("episodes", []any{episode})
		}
		return success("episodes", []any{})
	case "GET /timeline/member":
		return success("events", append([]map[string]any{}, f.events...))
	case "POST /episodes/watched":
		if f.watchEpisode(values) {
			return success("episode", map[string]any{})
		}
		return mark(f.episodes, values, "episode")
	case "GET /movies/movie":
		for key, movie := range f.movies {
			if name, value, _ := strings.Cut(key, "="); values.Get(name) == value || values.Get("id") == strconv.Itoa(movie.id) {
				return success("movie", map[string]any{"id": movie.id, "user": map[string]any{"status": status(movie), "date": dateOrNil(movie), "rewatch": rewatchOf(movie.rewatches)}})
			}
		}
		if values.Has("id") || f.watchedMovies != nil {
			return f.answerLibrary(route, values)
		}
		return apiError("4001")
	case "POST /episodes/rewatch", "POST /movies/rewatch":
		return f.addRewatch(route, values)
	case "POST /movies/movie":
		if f.movie(values.Get("id")) != nil {
			state, _ := strconv.Atoi(values.Get("state"))
			f.moveMovie(values.Get("id"), state)
			return success("movie", map[string]any{})
		}
		return mark(f.movies, values, "movie")
	default:
		return f.answerLibrary(route, values)
	}
}

// displayEpisodes answers as BetaSeries does: one ID gives "episode" or an
// error, and several give "episodes" next to an error for each unknown one.
func (f *fakeBetaSeries) displayEpisodes(values url.Values) *answer {
	found, failed := []any{}, []any{}
	ids := strings.Split(values.Get("id")+values.Get("thetvdb_id"), ",")
	for _, id := range ids {
		if episode := f.describeEpisode(id, values.Has("id")); episode != nil {
			found = append(found, episode)
		} else {
			failed = append(failed, map[string]any{"code": 0, "text": "Aucun épisode trouvé"})
		}
	}
	switch {
	case len(ids) > 1:
		return &answer{http.StatusOK, jsonText(map[string]any{"episodes": found, "errors": failed})}
	case len(found) == 1:
		return success("episode", found[0])
	default:
		return apiError("0")
	}
}

func (f *fakeBetaSeries) describe(tvdbID string) any {
	episode := f.episodes[tvdbID]
	if episode == nil {
		return nil
	}
	shownID := json.RawMessage(tvdbID)
	if episode.noTVDB {
		shownID = json.RawMessage("null")
	}
	return map[string]any{
		"id": episode.id, "thetvdb_id": shownID, "season": 21, "episode": 8,
		"user": map[string]any{"seen": episode.watched, "seen_date": dateOrNil(episode), "rewatch": rewatchOf(episode.rewatches)},
	}
}

// describeEpisode finds an episode by its TVDB ID or its own.
func (f *fakeBetaSeries) describeEpisode(id string, isOwnID bool) any {
	for tvdbID, episode := range f.episodes {
		if isOwnID && strconv.Itoa(episode.id) == id || !isOwnID && tvdbID == id {
			return f.describe(tvdbID)
		}
	}
	for _, show := range f.shows {
		for _, episode := range show.episodes {
			if isOwnID && strconv.Itoa(episode.id) == id || !isOwnID && strconv.Itoa(episode.tvdbID) == id {
				described := episode.describeEpisode(!f.refused)
				described["show"] = map[string]any{"id": show.id, "title": show.title, "status": show.broadcast()}
				return described
			}
		}
	}
	return nil
}

// watchEpisode marks an episode of the account's shows, if it is one.
func (f *fakeBetaSeries) watchEpisode(values url.Values) bool {
	for _, show := range f.shows {
		for i := range show.episodes {
			if one := &show.episodes[i]; strconv.Itoa(one.id) == values.Get("id") && !one.seen {
				one.seen, one.date = true, values.Get("date")
				show.outside, show.archived = false, show.archived && !f.unarchivesOnWatch
				return true
			}
		}
	}
	return false
}

func dateOrNil(one *fakeTitle) any {
	if one.date == "" {
		return nil
	}
	return one.date
}

func rewatchOf(dates []string) map[string]any {
	return map[string]any{"total": len(dates), "dates": append([]string{}, dates...)}
}

// addRewatch keeps the same rewatch as often as it comes, like BetaSeries.
func (f *fakeBetaSeries) addRewatch(route string, values url.Values) *answer {
	id, date := values.Get("id"), values.Get("date")
	if !f.clubMember {
		return apiError("403")
	}
	isEpisode := strings.Contains(route, "/episodes/")
	if isEpisode && values.Get("bulk") != "false" {
		return &answer{http.StatusNotImplemented, "every earlier episode is rewatched too"}
	}
	if _, err := time.Parse(apiDateFormat, date); err != nil {
		return apiError("3001")
	}
	titles := f.movies
	if isEpisode {
		titles = f.episodes
	}
	for _, one := range titles {
		if strconv.Itoa(one.id) == id && one.watched {
			one.rewatches = append(one.rewatches, date)
			return success("title", map[string]any{})
		}
	}
	for _, show := range f.shows {
		for i := range show.episodes {
			if one := &show.episodes[i]; isEpisode && strconv.Itoa(one.id) == id && one.seen {
				one.rewatches = append(one.rewatches, date)
				return success("title", map[string]any{})
			}
		}
	}
	if !isEpisode && f.movieStatus(id) == stateWatched {
		one := f.movie(id)
		one.rewatches = append(one.rewatches, date)
		return success("title", map[string]any{})
	}
	return apiError("4001")
}

func mark(titles map[string]*fakeTitle, values url.Values, name string) *answer {
	for _, title := range titles {
		if values.Get("id") == jsonText(title.id) {
			if title.watched && name == "episode" {
				return apiError("0")
			}
			title.watched, title.date = true, values.Get("date")
			return success(name, map[string]any{"id": title.id})
		}
	}
	return apiError("4001")
}

func status(movie *fakeTitle) int {
	switch {
	case movie.watched:
		return 1
	case movie.toWatch:
		return 0
	default:
		return -1 // not in the account
	}
}

func success(name string, value any) *answer {
	return &answer{http.StatusOK, jsonText(map[string]any{name: value, "errors": []any{}})}
}

func jsonText(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func (f *fakeBetaSeries) count(route string) int {
	n := 0
	for _, request := range f.requests {
		if request.route == route {
			n++
		}
	}
	return n
}

// received returns the requests to a route, or all of them without one.
func (f *fakeBetaSeries) received(route string) []receivedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []receivedRequest
	for _, request := range f.requests {
		if route == "" || request.route == route {
			found = append(found, request)
		}
	}
	return found
}

func newTestServer(apiURL string) *Server {
	server := NewServer()
	server.api.baseURL = apiURL
	server.now = func() time.Time { return connectedAt }
	return server
}

func authContext() *pluginv1.WatchSyncAuthenticatedContext {
	return &pluginv1.WatchSyncAuthenticatedContext{
		CapabilityId: capabilityID,
		Credentials: &pluginv1.WatchSyncCredentials{
			AccessToken: testToken,
			SecretAttributes: map[string]string{
				attributeConnectedAt: connectedAt.Format(time.RFC3339Nano),
				attributeClientID:    testClientID,
			},
		},
	}
}

func episodeMedia(tvdbID string) *pluginv1.WatchSyncMedia {
	return &pluginv1.WatchSyncMedia{
		MediaType:         pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE,
		ExternalIds:       map[string]string{"tvdb": tvdbID},
		SeriesExternalIds: map[string]string{"tvdb": "72108"},
		SeasonNumber:      21,
		EpisodeNumber:     8,
	}
}

func movieMedia() *pluginv1.WatchSyncMedia {
	return &pluginv1.WatchSyncMedia{
		MediaType:   pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE,
		ExternalIds: map[string]string{"imdb": "tt21357150", "tmdb": "1003596"},
	}
}

func watchedEvent(id, tvdbID string) *pluginv1.WatchSyncEvent {
	return &pluginv1.WatchSyncEvent{
		EventId:    id,
		Operation:  pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_WATCHED,
		OccurredAt: timestamppb.New(connectedAt.Add(time.Minute)),
		Media:      episodeMedia(tvdbID),
	}
}

func movieEvent(id string) *pluginv1.WatchSyncEvent {
	event := watchedEvent(id, "")
	event.Media = movieMedia()
	return event
}
