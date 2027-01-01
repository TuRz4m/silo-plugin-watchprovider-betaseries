package provider

import (
	"context"
	"encoding/json"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// favoritesCursor means nothing: every sync gives all the favorites. Silo takes
// only those of its library, so one must be given again in case its title arrives
// later.
const favoritesCursor = "all"

// favoritesPlan is the page token. It holds all the favorites left to give, read
// at once: if they were read page by page, a change meanwhile could hide one, and
// Silo may remove what is missing from a complete list.
type favoritesPlan struct {
	IsComplete bool         `json:"complete"`
	Left       []knownTitle `json:"left"`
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
