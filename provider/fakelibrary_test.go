package provider

import (
	"net/http"
	"net/url"
	"strconv"
)

// fakeShow is a show of the member's account, and fakeWatch one of its episodes
// or a watched movie.
type fakeShow struct {
	id       int
	title    string
	episodes []fakeWatch
}

type fakeWatch struct {
	id, tvdbID, season, number int
	title                      string
	seen                       bool
	date                       any // text, or nil
	rewatches                  []string
}

func (w fakeWatch) rewatch() map[string]any {
	return map[string]any{"total": len(w.rewatches), "dates": w.rewatches}
}

// answerLibrary answers the calls that read a whole account. Like BetaSeries, it
// says with a refused token that nothing is watched.
func (f *fakeBetaSeries) answerLibrary(route string, values url.Values) *answer {
	switch route {
	case "GET /shows/member":
		return f.listShows(values)
	case "GET /shows/display":
		show := f.show(values.Get("id"))
		if show == nil {
			return apiError("4001")
		}
		return success("show", map[string]any{
			"id": show.id, "title": show.title, "creation": "2005", "thetvdb_id": 1000 + show.id, "themoviedb_id": 2000 + show.id, "imdb_id": "tt" + strconv.Itoa(3000+show.id),
		})
	case "GET /shows/episodes":
		show := f.show(values.Get("id"))
		if show == nil {
			return apiError("4001")
		}
		episodes := []any{}
		for _, episode := range show.episodes {
			episodes = append(episodes, map[string]any{
				"id": episode.id, "thetvdb_id": episode.tvdbID, "season": episode.season, "episode": episode.number, "title": episode.title,
				"user": map[string]any{"seen": episode.seen && !f.refused, "seen_date": episode.date, "rewatch": episode.rewatch()},
			})
		}
		return success("episodes", episodes)
	case "GET /movies/member":
		return f.listMovies(values)
	default:
		return &answer{http.StatusNotImplemented, "unexpected route " + route}
	}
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
	if values.Get("summary") != "true" || values.Get("includes") != "user" {
		return &answer{http.StatusNotImplemented, "the progress is only in the summary"}
	}
	shows := []any{}
	for _, show := range page(f.shows, values.Get("offset"), limit) {
		seen, rewatched, latest := 0, 0, "1970-01-01 01:00:00"
		for _, episode := range show.episodes {
			if episode.seen {
				seen++
				rewatched += len(episode.rewatches)
				if date, ok := episode.date.(string); ok {
					latest = max(latest, date)
				}
			}
		}
		shows = append(shows, map[string]any{"id": show.id, "title": show.title, "user": map[string]any{
			"remaining": len(show.episodes) - seen, "status": seen, "last": "S01E01", "latest_date": latest, "rewatch": map[string]any{"total": rewatched},
		}})
	}
	return success("shows", shows)
}

func (f *fakeBetaSeries) listMovies(values url.Values) *answer {
	limit, _ := strconv.Atoi(values.Get("limit"))
	if limit > 1000 || values.Get("state") != "1" || values.Get("order") != "added" {
		return apiError("3001")
	}
	movies := []any{}
	for _, movie := range page(f.watchedMovies, values.Get("start"), limit) {
		described := map[string]any{"id": movie.id, "title": movie.title, "user": map[string]any{"status": 1, "date": movie.date, "rewatch": movie.rewatch()}}
		if values.Get("summary") != "true" {
			described["tmdb_id"], described["imdb_id"], described["production_year"] = 5000+movie.id, "tt"+strconv.Itoa(6000+movie.id), 1998
		}
		movies = append(movies, described)
	}
	return success("movies", movies)
}

func page[T any](all []T, start string, limit int) []T {
	from, _ := strconv.Atoi(start)
	from = min(from, len(all))
	return all[from:min(from+limit, len(all))]
}
