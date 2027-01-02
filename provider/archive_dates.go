package provider

import (
	"context"
	"net/url"
	"strconv"
)

const (
	archiveEvent = "archive"
	// eventsPerCall is the most that BetaSeries gives at once.
	eventsPerCall = 100
)

// archiveDates returns when shows were last archived, by key and as BetaSeries
// writes it, from the member's latest events. Only the timeline says it, and not
// for the oldest. Dates are a help, so it fails only if going on is pointless.
func (s *Server) archiveDates(ctx context.Context, conn connection, memberID int) (map[string]string, error) {
	var answer struct {
		Events []struct {
			Type   looseText `json:"type"`
			ShowID looseInt  `json:"ref_id"`
			Date   looseText `json:"date"`
		} `json:"events"`
	}
	query := url.Values{"id": {strconv.Itoa(memberID)}, "types": {archiveEvent}, "nbpp": {strconv.Itoa(eventsPerCall)}}
	err := s.api.get(ctx, conn, "/timeline/member", query, &lenient{&answer})
	if kind := asFailure(err).kind; kind == failureRateLimited || kind == failureUnauthorized {
		return nil, err
	}
	dates := map[string]string{}
	for _, event := range answer.Events {
		if key, date := keyOf(showKey, event.ShowID), string(event.Date); event.Type == archiveEvent && date > dates[key] {
			dates[key] = date // written from the year to the second, so they sort as text
		}
	}
	return dates, nil
}
