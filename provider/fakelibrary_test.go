package provider

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// fakeShow is a show of the member's account, and fakeWatch one of its episodes
// or a watched movie.
type fakeShow struct {
	id       int
	title    string
	episodes []fakeWatch
	archived bool
	outside  bool // not in the account
	favorite bool
	note     any // the member's, nil without one
	added    string
	status   string // "Continuing" if empty
	// platforms is what BetaSeries says about where to watch it, if anything.
	platforms any
}

// last is the last episode seen.
func (s fakeShow) last() string {
	for _, episode := range s.episodes {
		if episode.seen {
			return "S01E01"
		}
	}
	return "S00E00"
}

func (s fakeShow) broadcast() string {
	if s.status == "" {
		return "Continuing"
	}
	return s.status
}

// remaining counts the episodes left to watch, as BetaSeries does: without the
// specials and those that have not aired.
func (s fakeShow) remaining() int {
	left := 0
	for _, episode := range s.episodes {
		if !episode.seen && !episode.unaired && !episode.hidden && episode.season > 0 {
			left++
		}
	}
	return left
}

type fakeWatch struct {
	id, tvdbID, season, number int
	title                      string
	seen                       bool
	date                       any // text, or nil
	rewatches                  []string
	favorite                   bool
	note                       any
	platforms                  any
	unaired, hidden            bool // episodes only
}

func (w fakeWatch) rewatch() map[string]any { return rewatchOf(w.rewatches) }

// describeEpisode says with a refused token that the episode is not watched.
func (w fakeWatch) describeEpisode(isKnown bool) map[string]any {
	return map[string]any{
		"id": w.id, "thetvdb_id": w.tvdbID, "season": w.season, "episode": w.number, "title": w.title,
		"user": map[string]any{"seen": w.seen && isKnown, "hidden": w.hidden, "seen_date": w.date, "rewatch": w.rewatch()},
	}
}

// answerLibrary answers the calls that read a whole account. Like BetaSeries, it
// says with a refused token that nothing is watched.
func (f *fakeBetaSeries) answerLibrary(route string, values url.Values) *answer {
	switch route {
	case "GET /shows/member":
		return f.listShows(values)
	case "GET /shows/display":
		return describeAll("show", values.Get("id")+values.Get("thetvdb_id")+values.Get("imdb_id"), func(id string) any {
			show := f.show(id)
			if values.Has("thetvdb_id") {
				show = f.show(strings.TrimPrefix(id, "100"))
			} else if values.Has("imdb_id") {
				show = f.show(strings.TrimPrefix(id, "tt300"))
			}
			if show == nil {
				return nil
			}
			return map[string]any{
				"id": show.id, "title": show.title, "creation": "2005", "thetvdb_id": 1000 + show.id, "themoviedb_id": 2000 + show.id, "imdb_id": "tt" + strconv.Itoa(3000+show.id),
				"platforms": show.platforms, "in_account": !show.outside && !f.refused, "status": show.broadcast(), "notes": f.notes(show.note),
				"user": map[string]any{"favorited": show.favorite, "archived": show.archived, "last": show.last(), "remaining": show.remaining()},
			}
		})
	case "GET /movies/movie":
		return describeAll("movie", values.Get("id")+values.Get("tmdb_id"), func(id string) any {
			if values.Has("tmdb_id") {
				id = strings.TrimPrefix(id, "500")
			}
			if movie := f.movie(id); movie != nil {
				described := movie.describe(f.movieStatus(id), false)
				described["notes"] = f.notes(movie.note)
				return described
			}
			return nil
		})
	case "GET /platforms/services":
		services := []any{}
		for _, id := range []int{1, 3, 246} {
			services = append(services, map[string]any{"id": id, "name": "Platform", "subscribed": slices.Contains(f.subscribed, id) && !f.refused})
		}
		return success("services", services)
	case "GET /shows/favorites", "GET /movies/favorites":
		return f.listFavorites(route, values)
	case "DELETE /shows/show", "POST /shows/archive", "DELETE /shows/archive":
		show := f.show(values.Get("id"))
		if show.outside {
			return apiError("2004")
		}
		if strings.HasSuffix(route, "/archive") {
			show.archived = strings.HasPrefix(route, "POST")
		} else { // BetaSeries keeps the note
			show.outside, show.favorite = true, false
		}
		return success("show", map[string]any{})
	case "DELETE /movies/movie":
		f.moveMovie(values.Get("id"), -1)
		return success("movie", map[string]any{})
	case "POST /shows/note", "DELETE /shows/note", "POST /movies/note", "DELETE /movies/note":
		return f.rate(route, values)
	case "POST /shows/show":
		f.show(values.Get("id")).outside = false
		return success("show", map[string]any{})
	case "POST /shows/favorite", "DELETE /shows/favorite":
		// Without the show in the account, BetaSeries says yes and does nothing.
		if show := f.show(values.Get("id")); !show.outside {
			show.favorite = strings.HasPrefix(route, "POST")
		}
		return success("show", map[string]any{})
	case "POST /movies/favorite", "DELETE /movies/favorite":
		if id := values.Get("id"); f.movieStatus(id) >= 0 {
			f.movie(id).favorite = strings.HasPrefix(route, "POST")
		}
		return success("movie", map[string]any{})
	case "GET /shows/episodes":
		show := f.show(values.Get("id"))
		if show == nil {
			return apiError("4001")
		}
		episodes := []any{}
		for _, episode := range show.episodes {
			episodes = append(episodes, episode.describeEpisode(!f.refused))
		}
		return success("episodes", episodes)
	case "GET /movies/member":
		return f.listMovies(values)
	default:
		return &answer{http.StatusNotImplemented, "unexpected route " + route}
	}
}

// describeAll answers as BetaSeries does: one ID gives a title or an error, and
// several give a list next to an error for each unknown one.
func describeAll(name, ids string, describe func(id string) any) *answer {
	found, failed := []any{}, []any{}
	wanted := strings.Split(ids, ",")
	for _, id := range wanted {
		if title := describe(id); title != nil {
			found = append(found, title)
		} else {
			failed = append(failed, map[string]any{"code": 4001, "text": "n'existe pas"})
		}
	}
	switch {
	case len(wanted) > 1:
		return &answer{http.StatusOK, jsonText(map[string]any{name + "s": found, "errors": failed})}
	case len(found) == 1:
		return success(name, found[0])
	default:
		return apiError("4001")
	}
}

func (w fakeWatch) describe(status int, summary bool) map[string]any {
	described := map[string]any{"id": w.id, "title": w.title, "user": map[string]any{"status": status, "date": w.date, "rewatch": w.rewatch(), "favorited": w.favorite}}
	if !summary {
		described["tmdb_id"], described["imdb_id"], described["production_year"] = 5000+w.id, "tt"+strconv.Itoa(6000+w.id), 1998
		described["platforms_svod"] = w.platforms
	}
	return described
}

func (f *fakeBetaSeries) listFavorites(route string, values url.Values) *answer {
	limit, _ := strconv.Atoi(values.Get("limit"))
	name, start, found := "movies", values.Get("start"), []any{}
	if route == "GET /shows/favorites" {
		name, start = "shows", values.Get("offset")
		if limit >= 200 {
			return apiError("3004")
		}
		if f.refused {
			return apiError("3001")
		}
		for _, show := range f.shows {
			if show.favorite {
				found = append(found, map[string]any{"id": show.id, "title": show.title, "creation": 2005, "thetvdb_id": 1000 + show.id, "themoviedb_id": 2000 + show.id, "imdb_id": "tt" + strconv.Itoa(3000+show.id)})
			}
		}
	}
	for status, movies := range [][]fakeWatch{f.toWatch, f.watchedMovies} {
		for _, movie := range movies {
			if name == "movies" && movie.favorite {
				found = append(found, movie.describe(status, false))
			}
		}
	}
	if f.refused {
		found = nil
	}
	return &answer{http.StatusOK, jsonText(map[string]any{name: page(found, start, limit), "total": len(found) + f.hidden[name], "errors": []any{}})}
}

func (f *fakeBetaSeries) movie(id string) *fakeWatch {
	for _, movies := range [][]fakeWatch{f.toWatch, f.watchedMovies, f.ignoredMovies, f.otherMovies} {
		for i := range movies {
			if strconv.Itoa(movies[i].id) == id {
				return &movies[i]
			}
		}
	}
	return nil
}

func (f *fakeBetaSeries) movieStatus(id string) int {
	for status, movies := range [][]fakeWatch{f.toWatch, f.watchedMovies, f.ignoredMovies} {
		for _, movie := range movies {
			if strconv.Itoa(movie.id) == id {
				return status
			}
		}
	}
	return -1
}

func (f *fakeBetaSeries) show(id string) *fakeShow {
	for _, show := range f.shows {
		if strconv.Itoa(show.id) == id {
			return show
		}
	}
	return nil
}

func (f *fakeBetaSeries) listShows(values url.Values) *answer {
	limit, _ := strconv.Atoi(values.Get("limit"))
	if limit >= 200 {
		return apiError("3004")
	}
	if f.refused {
		return apiError("3001")
	}
	isSummary := values.Get("summary") == "true"
	if isSummary && values.Get("includes") != "user" {
		return &answer{http.StatusNotImplemented, "the progress is not included by default"}
	}
	all := slices.DeleteFunc(slices.Clone(f.shows), func(show *fakeShow) bool { return show.outside })
	shows := []any{}
	for _, show := range page(all, values.Get("offset"), limit) {
		// The total stays 0 however many episodes are rewatched.
		seen, isRewatched, latest := 0, false, "1970-01-01 01:00:00"
		for _, episode := range show.episodes {
			if episode.seen {
				seen++
				for _, date := range episode.rewatches {
					isRewatched, latest = true, max(latest, date)
				}
				if date, ok := episode.date.(string); ok {
					latest = max(latest, date)
				}
			}
		}
		listed := map[string]any{"id": show.id, "title": show.title, "status": show.broadcast(), "user": map[string]any{
			"remaining": show.remaining(), "status": seen, "last": show.last(), "latest_date": latest, "rewatch": map[string]any{"total": 0, "agenda": isRewatched},
			"archived": show.archived, "date": show.added,
		}}
		if !isSummary {
			listed["creation"], listed["thetvdb_id"], listed["themoviedb_id"], listed["imdb_id"] = 2005, 1000+show.id, 2000+show.id, "tt"+strconv.Itoa(3000+show.id)
			listed["notes"] = f.notes(show.note)
		}
		shows = append(shows, listed)
	}
	return &answer{http.StatusOK, jsonText(map[string]any{"shows": shows, "total": len(all) + f.hidden["shows"], "errors": []any{}})}
}

func (f *fakeBetaSeries) listMovies(values url.Values) *answer {
	limit, _ := strconv.Atoi(values.Get("limit"))
	state, err := strconv.Atoi(values.Get("state"))
	if limit > 1000 || err != nil || values.Get("order") != "added" {
		return apiError("3001")
	}
	all := [][]fakeWatch{f.toWatch, f.watchedMovies, f.ignoredMovies}[state]
	if f.refused {
		all = nil
	}
	movies := []any{}
	for _, movie := range page(all, values.Get("start"), limit) {
		described := movie.describe(state, values.Get("summary") == "true")
		if values.Get("summary") != "true" {
			described["notes"] = f.notes(movie.note)
		}
		movies = append(movies, described)
	}
	return &answer{http.StatusOK, jsonText(map[string]any{"movies": movies, "total": len(all) + f.hidden["movies"], "errors": []any{}})}
}

// notes hides the member's note from a refused token.
func (f *fakeBetaSeries) notes(user any) map[string]any {
	if user == nil || f.refused {
		user = 0
	}
	return map[string]any{"mean": 4.2, "total": 3, "user": user}
}

// rate takes whole notes from 1 to 5, for titles of the account. Like BetaSeries,
// it says yes but keeps the note of a movie that should lose it.
func (f *fakeBetaSeries) rate(route string, values url.Values) *answer {
	note, err := strconv.Atoi(values.Get("note"))
	isShow, isRemoval := strings.Contains(route, "/shows/"), strings.HasPrefix(route, "DELETE")
	id := values.Get("id")
	switch {
	case !isRemoval && (err != nil || note < 1 || note > 5):
		return apiError("3001")
	case !isRemoval && (isShow && f.show(id).outside || !isShow && f.movieStatus(id) < 0):
		return apiError("2004")
	case isShow && isRemoval:
		f.show(id).note = nil
	case isShow:
		f.show(id).note = note
	case !isRemoval || f.erasesMovieNotes:
		f.movie(id).note = note
	}
	return success("title", map[string]any{})
}

// moveMovie gives a movie another state, -1 being outside the account.
func (f *fakeBetaSeries) moveMovie(id string, state int) {
	movie := *f.movie(id)
	lists := []*[]fakeWatch{&f.toWatch, &f.watchedMovies, &f.ignoredMovies, &f.otherMovies}
	for _, list := range lists {
		*list = slices.DeleteFunc(slices.Clone(*list), func(one fakeWatch) bool { return one.id == movie.id })
	}
	if state < 0 {
		state, movie.favorite = 3, false
	}
	*lists[state] = append(*lists[state], movie)
}

func page[T any](all []T, start string, limit int) []T {
	from, _ := strconv.Atoi(start)
	from = min(from, len(all))
	return all[from:min(from+limit, len(all))]
}
