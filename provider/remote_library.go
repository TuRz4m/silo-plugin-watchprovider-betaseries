package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	// BetaSeries refuses 200 shows or more, and more than 1000 movies.
	showsPerCall  = 199
	moviesPerCall = 1000

	// neverWatched starts the date of the latest watch of a show without any.
	neverWatched = "1970-01-01"
)

// showProgress is a show of the account. Its fingerprint changes when an episode
// is watched.
type showProgress struct {
	id          int
	fingerprint string
	started     bool
	archived    bool
	added       string // when it was added to the account
}

// noTotal is the total of a list when BetaSeries gives none that can be trusted.
// The list then counts as incomplete.
const noTotal = -1

// totalSoFar returns the total of a list after another of its pages. If the pages
// disagree, a title may have moved to one that was already read.
func totalSoFar(isFirstPage bool, before, now int) int {
	if isFirstPage || before == now {
		return now
	}
	return noTotal
}

// showList and movieList hold what BetaSeries listed, and how many titles it
// says there are.
type showList struct {
	shows []showProgress
	total int
}

func (l showList) isComplete() bool { return len(l.shows) == l.total }

type movieList struct {
	movies []listedMovie
	total  int
}

func (l movieList) isComplete() bool { return len(l.movies) == l.total }

// fingerprint changes when a movie does. It is empty without movies.
func (l movieList) fingerprint() string {
	if len(l.movies) == 0 {
		return ""
	}
	lines := make([]string, 0, len(l.movies))
	for _, movie := range l.movies {
		lines = append(lines, fmt.Sprintf("%d %s %d", movie.ID, movie.User.Date, movie.User.Rewatch.total))
	}
	slices.Sort(lines)
	return fingerprint(lines...)
}

// listShows reads the progress of every show. The timeline would be shorter, but
// BetaSeries does not add an episode to it when a whole season or show is marked.
func (s *Server) listShows(ctx context.Context, conn connection) (showList, error) {
	var list showList
	known := map[int]bool{}
	for offset := 0; ; offset += showsPerCall {
		var answer struct {
			Shows []struct {
				ID   looseInt `json:"id"`
				User struct {
					Last      json.RawMessage `json:"last"`
					Remaining json.RawMessage `json:"remaining"`
					Status    json.RawMessage `json:"status"`
					Latest    json.RawMessage `json:"latest_date"`
					Rewatch   json.RawMessage `json:"rewatch"`
					Archived  bool            `json:"archived"`
					Added     string          `json:"date"`
				} `json:"user"`
			} `json:"shows"`
			listEnd
		}
		query := url.Values{"summary": {"true"}, "includes": {"user"}, "limit": {strconv.Itoa(showsPerCall)}, "offset": {strconv.Itoa(offset)}}
		if err := s.api.get(ctx, conn, "/shows/member", query, &lenient{&answer}); err != nil {
			return showList{}, err
		}
		before := len(list.shows)
		list.total = totalSoFar(offset == 0, list.total, answer.total())
		for _, show := range answer.Shows {
			id, user := int(show.ID), show.User
			if id == 0 || known[id] {
				continue
			}
			known[id] = true
			list.shows = append(list.shows, showProgress{
				id:          id,
				fingerprint: fingerprint(string(user.Last), string(user.Remaining), string(user.Status), string(user.Latest), string(user.Rewatch)),
				started:     !strings.HasPrefix(string(user.Latest), `"`+neverWatched),
				archived:    user.Archived,
				added:       user.Added,
			})
		}
		if len(answer.Shows) < showsPerCall || len(list.shows) == before {
			return list, nil
		}
	}
}

func totalOf(total *looseInt) int {
	if total == nil {
		return noTotal
	}
	return int(*total)
}

// listMovies reads the movies that are watched or to watch.
func (s *Server) listMovies(ctx context.Context, conn connection, state int) (movieList, error) {
	var list movieList
	known := map[looseInt]bool{}
	for start := 0; ; start += moviesPerCall {
		movies, total, err := s.fetchMovies(ctx, conn, state, start, moviesPerCall, url.Values{"summary": {"true"}, "includes": {"user"}})
		if err != nil {
			return movieList{}, err
		}
		before := len(list.movies)
		list.total = totalSoFar(start == 0, list.total, total)
		for _, movie := range movies {
			if movie.ID != 0 && !known[movie.ID] {
				known[movie.ID] = true
				list.movies = append(list.movies, movie)
			}
		}
		if len(movies) < moviesPerCall || len(list.movies) == before {
			return list, nil
		}
	}
}

func fingerprint(parts ...string) string {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(strings.Join(parts, "\n")))
	return strconv.FormatUint(hash.Sum64(), 36)
}
