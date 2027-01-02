package provider

import (
	"context"
	"encoding/json"
	"slices"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// droppedCheckpoint is the cursor of the abandoned shows: the archived ones that
// were finished. If such a show gets a new season, it looks abandoned, but the
// profile may well want to watch it.
type droppedCheckpoint struct {
	MemberID int      `json:"member"`
	Finished []string `json:"finished,omitempty"`
}

// droppedPlan is the page token. Like favoritesPlan, it holds all that is left to
// give, read at once.
type droppedPlan struct {
	Next       droppedCheckpoint `json:"next"`
	IsComplete bool              `json:"complete"`
	Left       []knownTitle      `json:"left"`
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
		response.Items = append(response.Items, &pluginv1.WatchSyncRemoteState{
			ProviderItemKey: show.Key, Media: show.media(), Dropped: &pluginv1.WatchSyncRemoteListState{},
		})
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
	if _, err := s.fetchMember(ctx, conn); err != nil {
		return droppedPlan{}, err
	}
	dropped, finished := sortArchives(shows, previous.Finished)
	if !isComplete {
		finished = withMissing(finished, previous.Finished)
	}
	return droppedPlan{Next: droppedCheckpoint{MemberID: account.ID, Finished: finished}, IsComplete: isComplete, Left: dropped}, nil
}

// sortArchives tells the archived shows that the member abandoned from those that
// are, or were, finished. It leaves out a show without any ID that Silo knows,
// which would make Silo doubt the whole list.
func sortArchives(shows []knownTitle, wereFinished []string) (dropped []knownTitle, finished []string) {
	for _, show := range shows {
		switch {
		case !show.Archived:
		case isFinishedShow(show.Status, show.Remaining) || slices.Contains(wereFinished, show.Key):
			finished = append(finished, show.Key)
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
