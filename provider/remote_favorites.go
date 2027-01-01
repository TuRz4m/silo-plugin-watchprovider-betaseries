package provider

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// favoritesCursor means nothing: every sync gives all the favorites. Silo takes
// only those of its library, so one must be given again in case its title arrives
// later.
const favoritesCursor = "all"

// favorite is a favorite movie or show, as kept in a page token.
type favorite struct {
	Key    string   `json:"key"`
	Title  string   `json:"title"`
	Year   looseInt `json:"year,omitempty"`
	IMDbID string   `json:"imdb,omitempty"`
	TMDBID looseInt `json:"tmdb,omitempty"`
	TVDBID looseInt `json:"tvdb,omitempty"`
	IsShow bool     `json:"show,omitempty"`
}

// favoritesPlan is the page token. It holds all the favorites left to give, read
// at once: if they were read page by page, a change meanwhile could hide one, and
// Silo may remove what is missing from a complete list.
type favoritesPlan struct {
	IsComplete bool       `json:"complete"`
	Left       []favorite `json:"left"`
}

func (s *Server) favoritesPage(ctx context.Context, conn connection, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	var plan favoritesPlan
	if token := request.GetPageToken(); token != "" {
		if json.Unmarshal([]byte(token), &plan) != nil {
			return nil, errPageToken
		}
	} else {
		var err error
		if plan, err = s.readFavorites(ctx, conn); err != nil {
			return nil, err
		}
	}
	count := min(pageSize(request), len(plan.Left))
	response := &pluginv1.WatchSyncListRemoteStateResponse{CompleteSnapshot: plan.IsComplete}
	for _, title := range plan.Left[:count] {
		response.Items = append(response.Items, &pluginv1.WatchSyncRemoteState{
			ProviderItemKey: title.Key, Media: title.media(), Favorite: &pluginv1.WatchSyncRemoteListState{},
		})
	}
	if plan.Left = plan.Left[count:]; len(plan.Left) > 0 {
		response.NextPageToken = encode(plan)
	} else {
		response.NextCursor = favoritesCursor
	}
	return response, nil
}

// readFavorites checks the login before and after, because a token refused
// meanwhile makes the lists look empty.
func (s *Server) readFavorites(ctx context.Context, conn connection) (favoritesPlan, error) {
	if _, err := s.fetchMember(ctx, conn); err != nil {
		return favoritesPlan{}, err
	}
	shows, areShowsComplete, err := s.favoriteShows(ctx, conn)
	if err != nil {
		return favoritesPlan{}, err
	}
	movies, areMoviesComplete, err := s.favoriteMovies(ctx, conn)
	if err != nil {
		return favoritesPlan{}, err
	}
	if _, err := s.fetchMember(ctx, conn); err != nil {
		return favoritesPlan{}, err
	}
	return favoritesPlan{IsComplete: areShowsComplete && areMoviesComplete, Left: append(shows, movies...)}, nil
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

// favoriteShows and favoriteMovies return the favorites, and whether none is
// missing.
func (s *Server) favoriteShows(ctx context.Context, conn connection) ([]favorite, bool, error) {
	return collect(showsPerCall, func(offset int) ([]favorite, int, error) {
		var answer struct {
			Shows []struct {
				ID looseInt `json:"id"`
				showDetails
			} `json:"shows"`
			listEnd
		}
		query := url.Values{"limit": {strconv.Itoa(showsPerCall)}, "offset": {strconv.Itoa(offset)}}
		err := s.api.get(ctx, conn, "/shows/favorites", query, &lenient{&answer})
		found := make([]favorite, 0, len(answer.Shows))
		for _, show := range answer.Shows {
			found = append(found, favorite{
				Key: keyOf(showKey, show.ID), IsShow: true, Title: show.Title, Year: show.Year,
				IMDbID: show.IMDbID, TMDBID: show.TMDBID, TVDBID: show.TVDBID,
			})
		}
		return found, answer.total(), err
	})
}

func (s *Server) favoriteMovies(ctx context.Context, conn connection) ([]favorite, bool, error) {
	return collect(moviesPerCall, func(start int) ([]favorite, int, error) {
		var answer struct {
			Movies []listedMovie `json:"movies"`
			listEnd
		}
		query := url.Values{"limit": {strconv.Itoa(moviesPerCall)}, "start": {strconv.Itoa(start)}}
		err := s.api.get(ctx, conn, "/movies/favorites", query, &lenient{&answer})
		found := make([]favorite, 0, len(answer.Movies))
		for _, movie := range answer.Movies {
			found = append(found, favorite{
				Key: keyOf(movieKey, movie.ID), Title: movie.Title, Year: movie.Year,
				IMDbID: movie.IMDbID, TMDBID: movie.TMDBID,
			})
		}
		return found, answer.total(), err
	})
}

// collect reads a whole list, and reports whether none is missing: every call
// must announce as many titles as were found in the end. If the total changed
// meanwhile, a title may have moved to a page that was already read.
func collect(perCall int, read func(start int) ([]favorite, int, error)) ([]favorite, bool, error) {
	var found []favorite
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

func (f favorite) media() *pluginv1.WatchSyncMedia {
	if f.IsShow {
		return showDetails{Title: f.Title, Year: f.Year, IMDbID: f.IMDbID, TMDBID: f.TMDBID, TVDBID: f.TVDBID}.media()
	}
	return listedMovie{Title: f.Title, Year: f.Year, IMDbID: f.IMDbID, TMDBID: f.TMDBID}.media()
}
