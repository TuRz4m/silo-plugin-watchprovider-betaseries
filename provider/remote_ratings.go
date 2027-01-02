package provider

import (
	"context"
	"encoding/json"
	"slices"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// stateIgnored is the state of a movie the member is not interested in.
const stateIgnored = 2

// ratingCheckpoint is the cursor of the ratings: the titles that had one. The
// next sync finds there those that lost it.
type ratingCheckpoint struct {
	MemberID int      `json:"member"`
	Rated    []string `json:"rated,omitempty"`
}

// ratingPlan is the page token: the ratings left to give, and the cursor to
// return at the end.
type ratingPlan struct {
	Next    ratingCheckpoint `json:"next"`
	Removed []string         `json:"removed,omitempty"`
	Left    []knownTitle     `json:"left,omitempty"`
}

// ratingsPage gives every rating of the account each time, as Silo takes only
// those of its library. The list is never called complete: BetaSeries keeps the
// rating of a title that leaves the account, but no longer lists it. Only a title
// still listed without its rating has lost it.
func (s *Server) ratingsPage(ctx context.Context, conn connection, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	var plan ratingPlan
	if token := request.GetPageToken(); token != "" {
		if json.Unmarshal([]byte(token), &plan) != nil {
			return nil, errPageToken
		}
	} else {
		var err error
		if plan, err = s.planRatings(ctx, conn, request.GetCursor()); err != nil {
			return nil, err
		}
	}
	size := pageSize(request)
	response := &pluginv1.WatchSyncListRemoteStateResponse{}
	count := min(size, len(plan.Removed))
	for _, key := range plan.Removed[:count] {
		response.Items = append(response.Items, &pluginv1.WatchSyncRemoteState{ProviderItemKey: key, Rating: &pluginv1.WatchSyncRemoteRatingState{Removed: true}})
	}
	plan.Removed = plan.Removed[count:]
	count = min(size-count, len(plan.Left))
	for _, title := range plan.Left[:count] {
		response.Items = append(response.Items, &pluginv1.WatchSyncRemoteState{
			ProviderItemKey: title.Key, Media: title.media(), Rating: &pluginv1.WatchSyncRemoteRatingState{Rating: int32(title.Note) * pointsPerNote},
		})
	}
	if plan.Left = plan.Left[count:]; len(plan.Left)+len(plan.Removed) > 0 {
		response.NextPageToken = encode(plan)
	} else {
		response.NextCursor = encode(plan.Next)
	}
	return response, nil
}

func (s *Server) planRatings(ctx context.Context, conn connection, cursor string) (ratingPlan, error) {
	account, err := s.fetchMember(ctx, conn)
	if err != nil {
		return ratingPlan{}, err
	}
	var previous ratingCheckpoint
	if json.Unmarshal([]byte(cursor), &previous) != nil || previous.MemberID != account.ID {
		previous = ratingCheckpoint{}
	}
	titles, _, err := s.accountShows(ctx, conn)
	if err != nil {
		return ratingPlan{}, err
	}
	for _, state := range []int{stateToWatch, stateWatched, stateIgnored} {
		movies, _, err := s.accountMovies(ctx, conn, state)
		if err != nil {
			return ratingPlan{}, err
		}
		titles = append(titles, movies...)
	}
	plan := ratingPlan{Next: ratingCheckpoint{MemberID: account.ID}}
	listed := make(map[string]bool, len(titles))
	for _, title := range titles {
		if listed[title.Key] {
			continue // a movie that changed state meanwhile
		}
		listed[title.Key] = true
		switch {
		case title.Note > 0:
			plan.Left = append(plan.Left, title)
			plan.Next.Rated = append(plan.Next.Rated, title.Key)
		case slices.Contains(previous.Rated, title.Key):
			plan.Removed = append(plan.Removed, title.Key)
		}
	}
	for _, key := range previous.Rated {
		if !listed[key] {
			plan.Next.Rated = append(plan.Next.Rated, key)
		}
	}
	return plan, nil
}
