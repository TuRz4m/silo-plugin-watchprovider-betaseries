package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// droppedCheckpoint is the cursor of the abandoned shows. It holds the keys of
//   - the archived shows that were finished: with a new season such a show looks
//     abandoned, but the profile may well want to watch it. Each has the date of
//     its archiving: archived again since, it is abandoned;
//   - the shows given to Silo as abandoned, to name those that left the archives.
type droppedCheckpoint struct {
	MemberID  int               `json:"member"`
	Finished  map[string]string `json:"finished,omitempty"`
	Abandoned []string          `json:"abandoned,omitempty"`
}

// droppedPlan is the page token. Like favoritesPlan, it holds all that is left to
// give, read at once.
type droppedPlan struct {
	Next       droppedCheckpoint `json:"next"`
	IsComplete bool              `json:"complete"`
	Left       []knownTitle      `json:"left"`
	Gone       []string          `json:"gone,omitempty"`  // keys in Left that left the archives
	Dates      map[string]string `json:"dates,omitempty"` // of the archiving, by key
}

// droppedPage gives the archived shows that are not finished. Silo ends the drops
// that are missing from a complete list, so a setting that is off must not look
// like empty archives.
func (s *Server) droppedPage(ctx context.Context, conn connection, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	if !isOn(request.GetContext().GetConnectionSettings(), settingFollowArchives) {
		return &pluginv1.WatchSyncListRemoteStateResponse{NextCursor: request.GetCursor()}, nil
	}
	var plan droppedPlan
	if token := request.GetPageToken(); token != "" {
		if json.Unmarshal([]byte(token), &plan) != nil {
			return nil, errPageToken
		}
	} else {
		var err error
		if plan, err = s.planDropped(ctx, conn, request.GetCursor()); err != nil {
			return nil, err
		}
	}
	count := min(pageSize(request), len(plan.Left))
	response := &pluginv1.WatchSyncListRemoteStateResponse{CompleteSnapshot: plan.IsComplete}
	for _, show := range plan.Left[:count] {
		response.Items = append(response.Items, plan.item(show))
	}
	if plan.Left = plan.Left[count:]; len(plan.Left) > 0 {
		response.NextPageToken = encode(plan)
	} else {
		response.NextCursor = encode(plan.Next)
	}
	return response, nil
}

// planDropped checks the login before and after, because a token refused meanwhile
// makes the list look empty.
func (s *Server) planDropped(ctx context.Context, conn connection, cursor string) (droppedPlan, error) {
	account, err := s.fetchMember(ctx, conn)
	if err != nil {
		return droppedPlan{}, err
	}
	var previous droppedCheckpoint
	if json.Unmarshal([]byte(cursor), &previous) != nil || previous.MemberID != account.ID {
		previous = droppedCheckpoint{}
	}
	shows, isComplete, err := s.accountShows(ctx, conn)
	if err != nil {
		return droppedPlan{}, err
	}
	var dates map[string]string
	if slices.ContainsFunc(shows, func(show knownTitle) bool { return show.Archived }) {
		if dates, err = s.archiveDates(ctx, conn, account.ID); err != nil {
			return droppedPlan{}, err
		}
	}
	plan := newDroppedPlan(shows, isComplete, dates, previous)
	plan.Next.MemberID = account.ID
	_, err = s.fetchMember(ctx, conn)
	return plan, err
}

// newDroppedPlan names the shows that left the archives, because Silo does not
// believe an empty list when it holds several drops. It would keep them, and warn
// at every sync, so a list with nothing but such names is not called complete.
func newDroppedPlan(shows []knownTitle, isComplete bool, dates map[string]string, previous droppedCheckpoint) droppedPlan {
	dropped, finished := sortArchives(shows, dates, previous.Finished)
	var abandoned []string
	for _, show := range dropped {
		abandoned = append(abandoned, show.Key)
	}
	if !isComplete {
		for key, date := range previous.Finished {
			if _, isThere := finished[key]; !isThere && !slices.Contains(abandoned, key) {
				finished[key] = date
			}
		}
		return droppedPlan{Left: dropped, Dates: dates, Next: droppedCheckpoint{
			Finished: finished, Abandoned: withMissing(abandoned, previous.Abandoned),
		}}
	}
	gone := withMissing(abandoned, previous.Abandoned)[len(abandoned):]
	plan := droppedPlan{
		Next:       droppedCheckpoint{Finished: finished, Abandoned: abandoned},
		IsComplete: len(dropped) > 0 || len(gone) == 0,
		Left:       dropped,
		Gone:       gone,
		Dates:      dates,
	}
	for _, key := range gone {
		plan.Left = append(plan.Left, knownTitle{Key: key})
	}
	return plan
}

func (p droppedPlan) item(show knownTitle) *pluginv1.WatchSyncRemoteState {
	if slices.Contains(p.Gone, show.Key) {
		return &pluginv1.WatchSyncRemoteState{ProviderItemKey: show.Key, Dropped: &pluginv1.WatchSyncRemoteListState{Removed: true}}
	}
	return &pluginv1.WatchSyncRemoteState{ProviderItemKey: show.Key, Media: show.media(), Dropped: droppedSince(p.Dates[show.Key])}
}

// droppedSince leaves an unknown date out. Silo then uses the time of the sync.
func droppedSince(date string) *pluginv1.WatchSyncRemoteListState {
	at, isKnown := parseWatchDate(date)
	if !isKnown {
		return &pluginv1.WatchSyncRemoteListState{}
	}
	return &pluginv1.WatchSyncRemoteListState{ListedAt: timestamppb.New(at)}
}

// sortArchives tells the archived shows that the member abandoned from those that
// are, or were, finished. It leaves out a show without any ID that Silo knows,
// which would make Silo doubt the whole list.
func sortArchives(shows []knownTitle, dates, wereFinished map[string]string) (dropped []knownTitle, finished map[string]string) {
	finished = map[string]string{}
	for _, show := range shows {
		date := dates[show.Key]
		before, wasFinished := wereFinished[show.Key]
		isAgain := before != "" && date > before
		switch {
		case !show.Archived:
		case isFinishedShow(show.Status, show.Remaining):
			finished[show.Key] = cmp.Or(date, before)
		case wasFinished && !isAgain:
			finished[show.Key] = cmp.Or(before, date)
		case len(show.media().GetExternalIds()) > 0:
			dropped = append(dropped, show)
		}
	}
	return dropped, finished
}

// withMissing returns keys, then those of more that are not in it.
func withMissing(keys, more []string) []string {
	all := slices.Clone(keys)
	for _, key := range more {
		if !slices.Contains(all, key) {
			all = append(all, key)
		}
	}
	return all
}
