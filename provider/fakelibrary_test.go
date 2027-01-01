package provider

import (
	"net/http"
	"net/url"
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
	added    string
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
		return describeAll("show", values.Get("id"), func(id string) any {
			show := f.show(id)
			if show == nil {
				return nil
			}
			return map[string]any{
				"id": show.id, "title": show.title, "creation": "2005", "thetvdb_id": 1000 + show.id, "themoviedb_id": 2000 + show.id, "imdb_id": "tt" + strconv.Itoa(3000+show.id),
			}
		})
	case "GET /movies/movie":
		return describeAll("movie", values.Get("id"), func(id string) any {
			for _, movie := range f.toWatch {
				if strconv.Itoa(movie.id) == id {
					return movie.describe(0, false)
				}
			}
			return nil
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
	described := map[string]any{"id": w.id, "title": w.title, "user": map[string]any{"status": status, "date": w.date, "rewatch": w.rewatch()}}
	if !summary {
		described["tmdb_id"], described["imdb_id"], described["production_year"] = 5000+w.id, "tt"+strconv.Itoa(6000+w.id), 1998
	}
	return described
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
	if f.refused {
		return apiError("3001")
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
			"archived": show.archived, "date": show.added,
		}})
	}
	return &answer{http.StatusOK, jsonText(map[string]any{"shows": shows, "total": len(f.shows) + f.hidden["shows"], "errors": []any{}})}
}

func (f *fakeBetaSeries) listMovies(values url.Values) *answer {
	limit, _ := strconv.Atoi(values.Get("limit"))
	state, err := strconv.Atoi(values.Get("state"))
	if limit > 1000 || err != nil || values.Get("order") != "added" {
		return apiError("3001")
	}
	all := f.toWatch
	if state == 1 {
		all = f.watchedMovies
	}
	if f.refused {
		all = nil
	}
	movies := []any{}
	for _, movie := range page(all, values.Get("start"), limit) {
		movies = append(movies, movie.describe(state, values.Get("summary") == "true"))
	}
	return &answer{http.StatusOK, jsonText(map[string]any{"movies": movies, "total": len(all) + f.hidden["movies"], "errors": []any{}})}
}

func page[T any](all []T, start string, limit int) []T {
	from, _ := strconv.Atoi(start)
	from = min(from, len(all))
	return all[from:min(from+limit, len(all))]
}
