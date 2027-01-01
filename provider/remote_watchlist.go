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
	// Waiting are the titles not to request while they are on a platform of the
	// member.
	Waiting []string `json:"waiting,omitempty"`
	// Backlog are the titles that the first sync could not read. They are not new.
	Backlog []string `json:"backlog,omitempty"`
}

// listPlan is the page token: the changes left to give, and the cursor to return
// at the end.
type listPlan struct {
	Next       listCheckpoint `json:"next"`
	Rules      requestRules   `json:"rules"`
	IsFirst    bool           `json:"first,omitempty"` // Silo requests nothing of its first import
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
		if plan, err = s.planWatchlist(ctx, conn, request, account.ID); err != nil {
			return nil, err
		}
	}
	size := min(pageSize(request), defaultPageSize) // it also bounds the calls below
	gone, err := s.siloKeys(ctx, conn, plan.Removed[:min(size, len(plan.Removed))])
	if err != nil {
		return nil, err
	}
	var items []*pluginv1.WatchSyncRemoteState
	for _, key := range gone {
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
func (s *Server) planWatchlist(ctx context.Context, conn connection, request *pluginv1.WatchSyncListRemoteStateRequest, memberID int) (listPlan, error) {
	var previous listCheckpoint
	plan := listPlan{IsFirst: request.GetCursor() == ""}
	if json.Unmarshal([]byte(request.GetCursor()), &previous) != nil || previous.MemberID != memberID {
		// For Silo, the titles of another member are all new.
		previous, plan.Rules = listCheckpoint{}, requestRules{NoMovies: !plan.IsFirst, NoShows: !plan.IsFirst}
	} else {
		var err error
		if plan.Rules, err = s.readRequestRules(ctx, conn, request.GetContext().GetConnectionSettings()); err != nil {
			return listPlan{}, err
		}
	}
	titles, isComplete, err := s.listWatchlist(ctx, conn, plan.IsFirst)
	if err != nil {
		return listPlan{}, err
	}
	for key, added := range titles {
		if before, known := previous.Titles[key]; !known || before != added || !plan.Rules.refuse(key) && slices.Contains(previous.Waiting, key) {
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
	plan.Next = listCheckpoint{
		MemberID: memberID, Titles: titles, Waiting: without(previous.Waiting, plan.Removed...), Backlog: without(previous.Backlog, plan.Removed...),
	}
	if len(plan.Removed) > 0 {
		// A token refused meanwhile would make the lists look empty.
		if _, err := s.fetchMember(ctx, conn); err != nil {
			return listPlan{}, err
		}
	}
	return plan, nil
}

// listWatchlist returns when each title was added, and whether BetaSeries listed
// as many titles as it says there are. A first sync needs a real answer: what it
// misses would be new for the next one, and requested.
func (s *Server) listWatchlist(ctx context.Context, conn connection, isFirst bool) (map[string]string, bool, error) {
	shows, err := s.listShows(ctx, conn)
	if err != nil {
		return nil, false, err
	}
	movies, err := s.listMovies(ctx, conn, stateToWatch)
	if err != nil {
		return nil, false, err
	}
	if isFirst && (shows.total == noTotal || movies.total == noTotal) {
		return nil, false, &apiFailure{kind: failureUnavailable}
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
	found, err := s.describeTitles(ctx, conn, wanted)
	if err != nil {
		return nil, plan, err
	}
	if plan.IsFirst && (lacksAll(wanted, showKey, found) || lacksAll(wanted, movieKey, found)) {
		return nil, plan, &apiFailure{kind: failureUnavailable}
	}
	var items []*pluginv1.WatchSyncRemoteState
	titles := maps.Clone(plan.Next.Titles)
	for _, key := range wanted {
		title, isFound := found[key]
		if !isFound {
			plan.Unreadable++
			titles[key] = "" // it differs, so it is read again, and its removal is still noticed
			if plan.IsFirst {
				plan.Next.Backlog = append(slices.Clone(plan.Next.Backlog), key)
			}
			continue
		}
		var media *pluginv1.WatchSyncMedia
		if media, plan = plan.offer(key, title, s.now()); media == nil {
			continue
		}
		listed := &pluginv1.WatchSyncRemoteListState{}
		if at, ok := parseWatchDate(titles[key]); ok {
			listed.ListedAt = timestamppb.New(at)
		}
		items = append(items, &pluginv1.WatchSyncRemoteState{ProviderItemKey: siloKey(key, title.media), Media: media, Watchlist: listed})
	}
	plan.Next.Titles, plan.Added = titles, plan.Added[count:]
	return items, plan, nil
}

// siloKeys returns the keys under which Silo has titles. One that BetaSeries can
// no longer describe keeps our key.
func (s *Server) siloKeys(ctx context.Context, conn connection, keys []string) ([]string, error) {
	found, err := s.describeTitles(ctx, conn, keys)
	if err != nil {
		return nil, err
	}
	named := make([]string, 0, len(keys))
	for _, key := range keys {
		named = append(named, siloKey(key, found[key].media))
	}
	return named, nil
}

// siloKey returns the key that Silo makes for a title. When it sends its
// watchlist, Silo puts that key in place of ours, and it would then not know
// which title a removal is about.
func siloKey(key string, media *pluginv1.WatchSyncMedia) string {
	for _, namespace := range []string{"imdb", "tmdb", "tvdb"} {
		if id := media.GetExternalIds()[namespace]; id != "" {
			return namespace + ":" + id
		}
	}
	return key
}

// lacksAll reports whether none of several titles of a kind could be read.
func lacksAll(keys []string, prefix string, found map[string]described) bool {
	wanted := 0
	for _, key := range keys {
		if _, isFound := found[key]; strings.HasPrefix(key, prefix) {
			if isFound {
				return false
			}
			wanted++
		}
	}
	return wanted > 1
}

// without returns keys without some of them.
func without(keys []string, some ...string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return slices.Contains(some, key) })
}

// describeTitles returns the titles that BetaSeries can describe, by our key.
func (s *Server) describeTitles(ctx context.Context, conn connection, keys []string) (map[string]described, error) {
	found := map[string]described{}
	for _, describe := range []describer{s.describeShows, s.describeMovies} {
		if err := s.describeEach(ctx, conn, describe, keys, found); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// describer adds to found the titles of its kind among keys.
type describer func(ctx context.Context, conn connection, keys []string, found map[string]described) error

// describeEach asks for the titles together, or one by one if that fails, so that
// one bad title does not hide the others. An error means that BetaSeries itself
// is the problem.
func (s *Server) describeEach(ctx context.Context, conn connection, describe describer, keys []string, found map[string]described) error {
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

func (s *Server) describeShows(ctx context.Context, conn connection, keys []string, found map[string]described) error {
	var answer struct {
		Shows []struct {
			ID looseInt `json:"id"`
			showDetails
			Platforms offers `json:"platforms"`
		} `json:"shows"`
	}
	if err := s.describe(ctx, conn, "/shows/display", keys, showKey, &answer); err != nil {
		return err
	}
	for _, show := range answer.Shows {
		found[showKey+strconv.Itoa(int(show.ID))] = described{show.media(), show.Platforms}
	}
	return nil
}

func (s *Server) describeMovies(ctx context.Context, conn connection, keys []string, found map[string]described) error {
	var answer struct {
		Movies []struct {
			listedMovie
			Platforms offers `json:"platforms_svod"`
		} `json:"movies"`
	}
	if err := s.describe(ctx, conn, "/movies/movie", keys, movieKey, &answer); err != nil {
		return err
	}
	for _, movie := range answer.Movies {
		found[movieKey+strconv.Itoa(int(movie.ID))] = described{movie.media(), movie.Platforms}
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
