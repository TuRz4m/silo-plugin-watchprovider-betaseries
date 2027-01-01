package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	showKey  = "bs:show:"
	movieKey = "bs:movie:"
)

// listCheckpoint is the cursor of the watchlist: when each of its titles was
// added on BetaSeries, by item key. Only the changes are given to Silo, because
// it puts back every title it is given, even one the profile removed.
type listCheckpoint struct {
	MemberID int               `json:"member"`
	Titles   map[string]string `json:"titles"`
}

// listPlan is the page token: the changes left to give, and the cursor to return
// at the end.
type listPlan struct {
	Next       listCheckpoint `json:"next"`
	Removed    []string       `json:"removed,omitempty"`
	Added      []string       `json:"added,omitempty"` // the oldest first
	Unreadable int            `json:"unreadable,omitempty"`
}

func (p listPlan) done() bool { return len(p.Removed) == 0 && len(p.Added) == 0 }

// watchlistPage gives the movies to watch and the followed shows that were added
// or removed since the last sync.
func (s *Server) watchlistPage(ctx context.Context, conn connection, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	var plan listPlan
	token := request.GetPageToken()
	if token != "" && json.Unmarshal([]byte(token), &plan) != nil {
		return nil, errPageToken
	}
	account, err := s.fetchMember(ctx, conn)
	if err != nil {
		return nil, err
	}
	if token == "" {
		if plan, err = s.planWatchlist(ctx, conn, request.GetCursor(), account.ID); err != nil {
			return nil, err
		}
	}
	size := min(pageSize(request), defaultPageSize) // it also bounds the calls below
	var items []*pluginv1.WatchSyncRemoteState
	for _, key := range plan.Removed[:min(size, len(plan.Removed))] {
		items = append(items, &pluginv1.WatchSyncRemoteState{ProviderItemKey: key, Watchlist: &pluginv1.WatchSyncRemoteListState{Removed: true}})
	}
	plan.Removed = plan.Removed[len(items):]
	if room := min(size-len(items), len(plan.Added)); room > 0 {
		found, next, err := s.readAdded(ctx, conn, plan, room)
		if err != nil {
			return nil, err
		}
		items, plan = append(items, found...), next
	}
	if !plan.done() {
		return &pluginv1.WatchSyncListRemoteStateResponse{Items: items, NextPageToken: encode(plan)}, nil
	}
	return &pluginv1.WatchSyncListRemoteStateResponse{Items: items, NextCursor: encode(plan.Next), Warnings: unreadableWarnings(plan.Unreadable)}, nil
}

// planWatchlist compares the watchlist with the previous checkpoint. For another
// member it starts over, and leaves in Silo what the previous one had.
func (s *Server) planWatchlist(ctx context.Context, conn connection, cursor string, memberID int) (listPlan, error) {
	var previous listCheckpoint
	if json.Unmarshal([]byte(cursor), &previous) != nil || previous.MemberID != memberID {
		previous = listCheckpoint{}
	}
	titles, isComplete, err := s.listWatchlist(ctx, conn)
	if err != nil {
		return listPlan{}, err
	}
	var plan listPlan
	for key, added := range titles {
		if before, known := previous.Titles[key]; !known || before != added {
			plan.Added = append(plan.Added, key)
		}
	}
	for key, added := range previous.Titles {
		if _, listed := titles[key]; listed {
			continue
		}
		if isComplete {
			plan.Removed = append(plan.Removed, key)
		} else {
			titles[key] = added // it may only be missing from the answer
		}
	}
	slices.SortFunc(plan.Added, func(a, b string) int { return cmp.Or(cmp.Compare(titles[a], titles[b]), cmp.Compare(a, b)) })
	slices.Sort(plan.Removed)
	plan.Next = listCheckpoint{MemberID: memberID, Titles: titles}
	if len(plan.Removed) > 0 {
		// A token refused meanwhile would make the lists look empty.
		if _, err := s.fetchMember(ctx, conn); err != nil {
			return listPlan{}, err
		}
	}
	return plan, nil
}

// listWatchlist returns when each title was added, and whether BetaSeries listed
// as many titles as it says there are.
func (s *Server) listWatchlist(ctx context.Context, conn connection) (map[string]string, bool, error) {
	shows, err := s.listShows(ctx, conn)
	if err != nil {
		return nil, false, err
	}
	movies, err := s.listMovies(ctx, conn, stateToWatch)
	if err != nil {
		return nil, false, err
	}
	titles := make(map[string]string, len(shows.shows)+len(movies.movies))
	for _, show := range shows.shows {
		if !show.archived {
			titles[showKey+strconv.Itoa(show.id)] = show.added
		}
	}
	for _, movie := range movies.movies {
		titles[movieKey+strconv.Itoa(int(movie.ID))] = movie.User.Date
	}
	return titles, shows.isComplete() && movies.isComplete(), nil
}

// readAdded describes the next count added titles. Those that BetaSeries cannot
// describe are left to the next sync.
func (s *Server) readAdded(ctx context.Context, conn connection, plan listPlan, count int) ([]*pluginv1.WatchSyncRemoteState, listPlan, error) {
	wanted := plan.Added[:count]
	found := map[string]*pluginv1.WatchSyncMedia{}
	for _, describe := range []describer{s.describeShows, s.describeMovies} {
		if err := s.describeEach(ctx, conn, describe, wanted, found); err != nil {
			return nil, plan, err
		}
	}
	var items []*pluginv1.WatchSyncRemoteState
	titles := maps.Clone(plan.Next.Titles)
	for _, key := range wanted {
		media := found[key]
		if media == nil {
			plan.Unreadable++
			titles[key] = "" // it differs, so it is read again, and its removal is still noticed
			continue
		}
		listed := &pluginv1.WatchSyncRemoteListState{}
		if at, ok := parseWatchDate(titles[key]); ok {
			listed.ListedAt = timestamppb.New(at)
		}
		items = append(items, &pluginv1.WatchSyncRemoteState{ProviderItemKey: key, Media: media, Watchlist: listed})
	}
	plan.Next.Titles, plan.Added = titles, plan.Added[count:]
	return items, plan, nil
}

// describer adds to found the titles of its kind among keys.
type describer func(ctx context.Context, conn connection, keys []string, found map[string]*pluginv1.WatchSyncMedia) error

// describeEach asks for the titles together, or one by one if that fails, so that
// one bad title does not hide the others. An error means that BetaSeries itself
// is the problem.
func (s *Server) describeEach(ctx context.Context, conn connection, describe describer, keys []string, found map[string]*pluginv1.WatchSyncMedia) error {
	err := describe(ctx, conn, keys, found)
	if err == nil {
		return nil
	}
	if err := s.reasonToStop(ctx, conn, err); err != nil {
		return err
	}
	for _, key := range keys {
		if err := describe(ctx, conn, []string{key}, found); err != nil {
			if err := s.reasonToStop(ctx, conn, err); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) describeShows(ctx context.Context, conn connection, keys []string, found map[string]*pluginv1.WatchSyncMedia) error {
	var answer struct {
		Shows []struct {
			ID looseInt `json:"id"`
			showDetails
		} `json:"shows"`
	}
	if err := s.describe(ctx, conn, "/shows/display", keys, showKey, &answer); err != nil {
		return err
	}
	for _, show := range answer.Shows {
		found[showKey+strconv.Itoa(int(show.ID))] = show.media()
	}
	return nil
}

func (s *Server) describeMovies(ctx context.Context, conn connection, keys []string, found map[string]*pluginv1.WatchSyncMedia) error {
	var answer struct {
		Movies []listedMovie `json:"movies"`
	}
	if err := s.describe(ctx, conn, "/movies/movie", keys, movieKey, &answer); err != nil {
		return err
	}
	for _, movie := range answer.Movies {
		found[movieKey+strconv.Itoa(int(movie.ID))] = movie.media()
	}
	return nil
}

// describe asks for the titles whose key starts with prefix, if any.
func (s *Server) describe(ctx context.Context, conn connection, path string, keys []string, prefix string, out any) error {
	var ids []string
	for _, key := range keys {
		if id, ok := strings.CutPrefix(key, prefix); ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	// A single ID gives another format. Repeating the first always gives a list.
	query := url.Values{"id": {ids[0] + "," + strings.Join(ids, ",")}}
	return s.api.get(ctx, conn, path, query, &lenient{out})
}
