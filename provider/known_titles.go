package provider

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// knownTitle is a movie or show that the member has on BetaSeries. Page tokens
// keep what identifies it, and its note.
type knownTitle struct {
	Key    string   `json:"key"`
	Title  string   `json:"title"`
	Year   looseInt `json:"year,omitempty"`
	IMDbID string   `json:"imdb,omitempty"`
	TMDBID looseInt `json:"tmdb,omitempty"`
	TVDBID looseInt `json:"tvdb,omitempty"`
	IsShow bool     `json:"show,omitempty"`
	Note   note     `json:"note,omitempty"`
	// What follows is for shows, and is not kept in page tokens.
	Archived  bool         `json:"-"`
	Status    looseText    `json:"-"`
	Remaining episodesLeft `json:"-"`
}

// id returns the BetaSeries ID.
func (t knownTitle) id() string { return t.Key[strings.LastIndex(t.Key, ":")+1:] }

// notes holds what the member thinks of a title, as BetaSeries gives it.
type notes struct {
	User note `json:"user"`
}

// note is from 1 to 5, or 0 if there is none.
type note int

// UnmarshalJSON rounds half a point up, like the notes that are sent.
func (n *note) UnmarshalJSON(data []byte) error {
	value, _ := strconv.ParseFloat(strings.Trim(string(data), `"`), 64)
	*n = note(math.Floor(min(value, 5) + 0.5))
	return nil
}

// listEnd is what follows the titles in a list.
type listEnd struct {
	Total  *looseInt         `json:"total"`
	Errors []json.RawMessage `json:"errors"`
}

// total returns noTotal if the list may lack something.
func (e listEnd) total() int {
	if len(e.Errors) > 0 {
		return noTotal
	}
	return totalOf(e.Total)
}

// keyOf returns an empty key for a title whose ID could not be read.
func keyOf(prefix string, id looseInt) string {
	if id == 0 {
		return ""
	}
	return prefix + strconv.Itoa(int(id))
}

func (s *Server) favoriteShows(ctx context.Context, conn connection) ([]knownTitle, bool, error) {
	return s.knownShows(ctx, conn, "/shows/favorites")
}

// accountShows returns every show of the account, archived or not.
func (s *Server) accountShows(ctx context.Context, conn connection) ([]knownTitle, bool, error) {
	return s.knownShows(ctx, conn, "/shows/member")
}

func (s *Server) favoriteMovies(ctx context.Context, conn connection) ([]knownTitle, bool, error) {
	return s.knownMovies(ctx, conn, "/movies/favorites", url.Values{})
}

func (s *Server) moviesToWatch(ctx context.Context, conn connection) ([]knownTitle, bool, error) {
	return s.accountMovies(ctx, conn, stateToWatch)
}

func (s *Server) accountMovies(ctx context.Context, conn connection, state int) ([]knownTitle, bool, error) {
	return s.knownMovies(ctx, conn, "/movies/member", url.Values{"state": {strconv.Itoa(state)}, "order": {"added"}})
}

// knownShows and knownMovies return the titles of a list, and whether none is
// missing.
func (s *Server) knownShows(ctx context.Context, conn connection, path string) ([]knownTitle, bool, error) {
	return collect(showsPerCall, func(offset int) ([]knownTitle, int, error) {
		var answer struct {
			Shows []struct {
				ID looseInt `json:"id"`
				showDetails
				Status looseText `json:"status"`
				User   struct {
					Archived  bool         `json:"archived"`
					Remaining episodesLeft `json:"remaining"`
				} `json:"user"`
				Notes notes `json:"notes"`
			} `json:"shows"`
			listEnd
		}
		query := url.Values{"limit": {strconv.Itoa(showsPerCall)}, "offset": {strconv.Itoa(offset)}}
		err := s.api.get(ctx, conn, path, query, &lenient{&answer})
		found := make([]knownTitle, 0, len(answer.Shows))
		for _, show := range answer.Shows {
			found = append(found, knownTitle{
				Key: keyOf(showKey, show.ID), IsShow: true, Title: show.Title, Year: show.Year,
				IMDbID: show.IMDbID, TMDBID: show.TMDBID, TVDBID: show.TVDBID, Note: show.Notes.User,
				Archived: show.User.Archived, Status: show.Status, Remaining: show.User.Remaining,
			})
		}
		return found, answer.total(), err
	})
}

func (s *Server) knownMovies(ctx context.Context, conn connection, path string, filter url.Values) ([]knownTitle, bool, error) {
	return collect(moviesPerCall, func(start int) ([]knownTitle, int, error) {
		var answer struct {
			Movies []struct {
				ID     looseInt `json:"id"`
				Title  string   `json:"title"`
				Year   looseInt `json:"production_year"`
				IMDbID string   `json:"imdb_id"`
				TMDBID looseInt `json:"tmdb_id"`
				Notes  notes    `json:"notes"`
			} `json:"movies"`
			listEnd
		}
		query := maps.Clone(filter)
		query.Set("limit", strconv.Itoa(moviesPerCall))
		query.Set("start", strconv.Itoa(start))
		err := s.api.get(ctx, conn, path, query, &lenient{&answer})
		found := make([]knownTitle, 0, len(answer.Movies))
		for _, movie := range answer.Movies {
			found = append(found, knownTitle{
				Key: keyOf(movieKey, movie.ID), Title: movie.Title, Year: movie.Year,
				IMDbID: movie.IMDbID, TMDBID: movie.TMDBID, Note: movie.Notes.User,
			})
		}
		return found, answer.total(), err
	})
}

// collect reads a whole list, and reports whether none is missing: every call
// must announce as many titles as were found in the end. If the total changed
// meanwhile, a title may have moved to a page that was already read.
func collect(perCall int, read func(start int) ([]knownTitle, int, error)) ([]knownTitle, bool, error) {
	var found []knownTitle
	var totals []int
	known := map[string]bool{}
	for start := 0; ; start += perCall {
		page, total, err := read(start)
		if err != nil {
			return nil, false, err
		}
		before := len(found)
		for _, title := range page {
			if title.Key != "" && !known[title.Key] {
				known[title.Key] = true
				found = append(found, title)
			}
		}
		totals = append(totals, total)
		if len(page) < perCall || len(found) == before {
			isOther := func(total int) bool { return total != len(found) }
			return found, !slices.ContainsFunc(totals, isOther), nil
		}
	}
}

func (t knownTitle) media() *pluginv1.WatchSyncMedia {
	if t.IsShow {
		return showDetails{Title: t.Title, Year: t.Year, IMDbID: t.IMDbID, TMDBID: t.TMDBID, TVDBID: t.TVDBID}.media()
	}
	return listedMovie{Title: t.Title, Year: t.Year, IMDbID: t.IMDbID, TMDBID: t.TMDBID}.media()
}
