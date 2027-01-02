package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	// fullReadEvery is how often everything is read again, for the few changes
	// that a show's progress does not reveal.
	fullReadEvery = 7 * 24 * time.Hour
	// pageBudget is how long a page may keep starting reads.
	pageBudget = 60 * time.Second
	// readBudget is when a sync stops reading and leaves the rest to the next
	// one. Silo gives a sync started by hand ten minutes for everything.
	readBudget      = 5 * time.Minute
	defaultPageSize = 50
)

var errPageToken = errors.New("Suite de liste inconnue")

// checkpoint is the cursor Silo keeps between two syncs: what the account looked
// like, so that the next sync reads only what changed.
type checkpoint struct {
	MemberID   int            `json:"member"`
	FullReadAt time.Time      `json:"full_read_at"`
	Movies     string         `json:"movies"`
	Shows      map[int]string `json:"shows"`                 // fingerprints by show ID
	NoSpecials bool           `json:"no_specials,omitempty"` // season 0 was ignored
}

// readPlan is the page token: what is left to read, and the cursor to return at
// the end. The cursor describes the account before the first read, so a change
// made meanwhile is found by the next sync.
type readPlan struct {
	Next       checkpoint `json:"next"`
	StartedAt  time.Time  `json:"started_at"`
	ShowsRead  int        `json:"shows_read,omitempty"`
	Shows      []int      `json:"shows,omitempty"`
	Episode    int        `json:"episode,omitempty"` // where to resume in the first show
	Movies     int        `json:"movies,omitempty"`  // how many are left
	MovieStart int        `json:"movie_start,omitempty"`
	Undated    int        `json:"undated,omitempty"`
	Unreadable int        `json:"unreadable,omitempty"`
	Postponed  bool       `json:"postponed,omitempty"`
}

func (p readPlan) done() bool { return len(p.Shows) == 0 && p.Movies <= 0 }

// withoutCurrent gives up on what was to be read next, and forgets its
// fingerprint so that the next sync tries again.
func (p readPlan) withoutCurrent() readPlan {
	p.Unreadable++
	if len(p.Shows) == 0 {
		p.Movies, p.Next.Movies = 0, ""
		return p
	}
	p.Next.Shows = maps.Clone(p.Next.Shows)
	delete(p.Next.Shows, p.Shows[0])
	p.Shows, p.Episode = p.Shows[1:], 0
	return p
}

// postponed leaves all the rest to the next sync.
func (p readPlan) postponed() readPlan {
	p.Next.Shows = maps.Clone(p.Next.Shows)
	for _, id := range p.Shows {
		delete(p.Next.Shows, id)
	}
	if p.Movies > 0 {
		p.Next.Movies = ""
	}
	p.Shows, p.Episode, p.Movies, p.Postponed = nil, 0, 0, true
	return p
}

func (p readPlan) warnings() []string {
	var warnings []string
	if p.Postponed {
		warnings = append(warnings, "L'historique BetaSeries n'a pas pu être lu en entier, la suite sera importée à la prochaine synchronisation")
	}
	if p.Undated > 0 {
		warnings = append(warnings, fmt.Sprintf("%d titres vus n'ont pas de date sur BetaSeries et ne peuvent pas être importés", p.Undated))
	}
	return append(warnings, unreadableWarnings(p.Unreadable)...)
}

func unreadableWarnings(count int) []string {
	if count == 0 {
		return nil
	}
	return []string{fmt.Sprintf("BetaSeries n'a pas pu fournir %d élément(s), nouvel essai à la prochaine synchronisation", count)}
}

// ListRemoteState gives Silo what the member has on BetaSeries, one kind at a
// time. Each kind has its own cursor and page tokens.
func (s *Server) ListRemoteState(ctx context.Context, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	conn, fault := readConnection(request.GetContext())
	if fault != nil {
		return &pluginv1.WatchSyncListRemoteStateResponse{Fault: fault}, nil
	}
	read := s.watchedPage
	switch kinds := request.GetStateKinds(); {
	case len(kinds) == 0 || slices.Contains(kinds, pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_WATCHED):
	case slices.Contains(kinds, pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_WATCHLIST):
		read = s.watchlistPage
	case slices.Contains(kinds, pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_FAVORITE):
		read = s.favoritesPage
	case slices.Contains(kinds, pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_RATING):
		read = s.ratingsPage
	case slices.Contains(kinds, pluginv1.WatchSyncRemoteStateKind_WATCH_SYNC_REMOTE_STATE_KIND_DROPPED):
		read = s.droppedPage
	default:
		return &pluginv1.WatchSyncListRemoteStateResponse{NextCursor: request.GetCursor()}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, batchLimit)
	defer cancel()
	response, err := read(ctx, conn, request)
	if errors.Is(err, errPageToken) {
		return &pluginv1.WatchSyncListRemoteStateResponse{Fault: invalidRequest(err)}, nil
	}
	if err != nil {
		return &pluginv1.WatchSyncListRemoteStateResponse{Fault: faultOf(err)}, nil
	}
	return response, nil
}

// watchedPage gives the movies and episodes watched. The first sync gives all of
// them, and later ones those of the shows that changed.
func (s *Server) watchedPage(ctx context.Context, conn connection, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	items, plan, err := s.nextPage(ctx, conn, request)
	if err != nil {
		return nil, err
	}
	if !plan.done() {
		return &pluginv1.WatchSyncListRemoteStateResponse{Items: items, NextPageToken: encode(plan)}, nil
	}
	return &pluginv1.WatchSyncListRemoteStateResponse{Items: items, NextCursor: encode(plan.Next), Warnings: plan.warnings()}, nil
}

// nextPage returns a page and what is left to read after it. Silo forgets all
// the pages of a sync that fails, so once a show has been read, an interruption
// ends the sync instead: a large account would otherwise start over each time.
func (s *Server) nextPage(ctx context.Context, conn connection, request *pluginv1.WatchSyncListRemoteStateRequest) ([]*pluginv1.WatchSyncRemoteState, readPlan, error) {
	deadline := s.now().Add(pageBudget)
	var plan readPlan
	isFirst := request.GetPageToken() == ""
	if !isFirst && json.Unmarshal([]byte(request.GetPageToken()), &plan) != nil {
		return nil, plan, errPageToken
	}
	// Every page checks the login, because the other reads answer a refused
	// token as if nothing was watched.
	account, err := s.fetchMember(ctx, conn)
	if err == nil && isFirst {
		plan, err = s.planRead(ctx, conn, s.previousCheckpoint(request.GetCursor(), checkpoint{
			MemberID: account.ID, NoSpecials: isOn(request.GetContext().GetConnectionSettings(), settingSkipSpecials),
		}))
	}
	var items []*pluginv1.WatchSyncRemoteState
	if err == nil {
		items, plan, err = s.readPage(ctx, conn, plan, pageSize(request), deadline)
	}
	isRefused := asFailure(err).kind == failureUnauthorized
	if err != nil && (isRefused || plan.ShowsRead == 0) {
		return nil, plan, err
	}
	if !plan.done() && (err != nil || s.now().Sub(plan.StartedAt) >= readBudget) {
		plan = plan.postponed()
	}
	return items, plan, nil
}

func pageSize(request *pluginv1.WatchSyncListRemoteStateRequest) int {
	if size := int(request.GetPageSize()); size > 0 {
		return size
	}
	return defaultPageSize
}

// previousCheckpoint returns an empty checkpoint when everything must be read: for
// another member, once in a while, or to find the specials ignored until now.
func (s *Server) previousCheckpoint(cursor string, wanted checkpoint) checkpoint {
	var previous checkpoint
	err := json.Unmarshal([]byte(cursor), &previous)
	age := s.now().Sub(previous.FullReadAt)
	if err != nil || previous.MemberID != wanted.MemberID || age < 0 || age >= fullReadEvery || (previous.NoSpecials && !wanted.NoSpecials) {
		wanted.FullReadAt = s.now().UTC()
		return wanted
	}
	previous.NoSpecials = wanted.NoSpecials
	return previous
}

// planRead compares the account with the previous checkpoint.
func (s *Server) planRead(ctx context.Context, conn connection, previous checkpoint) (readPlan, error) {
	shows, err := s.listShows(ctx, conn)
	if err != nil {
		return readPlan{}, err
	}
	movies, err := s.listMovies(ctx, conn, stateWatched)
	if err != nil {
		return readPlan{}, err
	}
	plan := readPlan{StartedAt: s.now().UTC(), Next: checkpoint{
		MemberID: previous.MemberID, FullReadAt: previous.FullReadAt, NoSpecials: previous.NoSpecials,
		Movies: movies.fingerprint(), Shows: make(map[int]string, len(shows.shows)),
	}}
	for _, show := range shows.shows {
		plan.Next.Shows[show.id] = show.fingerprint
		if show.started && previous.Shows[show.id] != show.fingerprint {
			plan.Shows = append(plan.Shows, show.id)
		}
	}
	if previous.Movies != movies.fingerprint() {
		plan.Movies = len(movies.movies)
	}
	return plan, nil
}

// readPage follows the plan until the page is full or takes too long, and
// returns what is left of it. A title that BetaSeries cannot provide is skipped.
// An error means that BetaSeries itself is the problem; what was read before it
// is returned too.
func (s *Server) readPage(ctx context.Context, conn connection, plan readPlan, size int, deadline time.Time) ([]*pluginv1.WatchSyncRemoteState, readPlan, error) {
	if plan.done() {
		return nil, plan, nil
	}
	var items []*pluginv1.WatchSyncRemoteState
	for first := true; !plan.done() && len(items) < size && (first || s.now().Before(deadline)); first = false {
		read := s.readMovies
		if len(plan.Shows) > 0 {
			read = s.readShow
		}
		found, next, err := read(ctx, conn, plan, size-len(items))
		if err != nil {
			if err := s.reasonToStop(ctx, conn, err); err != nil {
				return items, plan, err
			}
			next = plan.withoutCurrent()
		}
		items, plan = append(items, found...), next
	}
	if !plan.done() {
		return items, plan, nil // the next page checks the login
	}
	if _, err := s.fetchMember(ctx, conn); asFailure(err).kind == failureUnauthorized {
		return nil, plan, err
	}
	return items, plan, nil
}

// reasonToStop returns nil if only one title is concerned by the error.
func (s *Server) reasonToStop(ctx context.Context, conn connection, err error) error {
	if kind := asFailure(err).kind; kind == failureUnauthorized || kind == failureRateLimited {
		return err
	}
	_, err = s.fetchMember(ctx, conn)
	return err
}

func encode(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err) // cannot happen: these types always encode
	}
	return string(data)
}
