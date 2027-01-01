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
}

type movieList struct {
	count       int
	fingerprint string // empty without movies
}

// listShows reads the progress of every show. The timeline would be shorter, but
// BetaSeries does not add an episode to it when a whole season or show is marked.
func (s *Server) listShows(ctx context.Context, conn connection) ([]showProgress, error) {
	var shows []showProgress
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
				} `json:"user"`
			} `json:"shows"`
		}
		query := url.Values{"summary": {"true"}, "includes": {"user"}, "limit": {strconv.Itoa(showsPerCall)}, "offset": {strconv.Itoa(offset)}}
		if err := s.api.get(ctx, conn, "/shows/member", query, &lenient{&answer}); err != nil {
			return nil, err
		}
		before := len(shows)
		for _, show := range answer.Shows {
			id, user := int(show.ID), show.User
			if id == 0 || known[id] {
				continue
			}
			known[id] = true
			shows = append(shows, showProgress{
				id:          id,
				fingerprint: fingerprint(string(user.Last), string(user.Remaining), string(user.Status), string(user.Latest), string(user.Rewatch)),
				started:     !strings.HasPrefix(string(user.Latest), `"`+neverWatched),
			})
		}
		if len(answer.Shows) < showsPerCall || len(shows) == before {
			return shows, nil
		}
	}
}

// listMovies reads the watched movies to know if any changed.
func (s *Server) listMovies(ctx context.Context, conn connection) (movieList, error) {
	var lines []string
	known := map[int]bool{}
	for start := 0; ; start += moviesPerCall {
		movies, err := s.fetchMovies(ctx, conn, start, moviesPerCall, url.Values{"summary": {"true"}, "includes": {"user"}})
		if err != nil {
			return movieList{}, err
		}
		before := len(lines)
		for _, movie := range movies {
			if id := int(movie.ID); !known[id] {
				known[id] = true
				lines = append(lines, fmt.Sprintf("%d %s %d", id, movie.User.Date, movie.User.Rewatch.total))
			}
		}
		if len(movies) < moviesPerCall || len(lines) == before {
			break
		}
	}
	if len(lines) == 0 {
		return movieList{}, nil
	}
	slices.Sort(lines)
	return movieList{count: len(lines), fingerprint: fingerprint(lines...)}, nil
}

func fingerprint(parts ...string) string {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(strings.Join(parts, "\n")))
	return strconv.FormatUint(hash.Sum64(), 36)
}
