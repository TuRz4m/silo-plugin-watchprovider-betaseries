package provider

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// Silo can request the watchlist titles that the library does not have. It does
// so by itself, for each title that comes after the first sync with a TMDB ID.
// These switches of the connection, declared in manifest.json, hold that ID back:
// Silo then finds the title only if the library has it.
const (
	settingRequestMovies = "request_missing_movies"
	settingRequestShows  = "request_missing_shows"
	settingSkipPlatforms = "skip_my_platforms"
)

// requestRules says which new titles must not be requested.
type requestRules struct {
	NoMovies  bool  `json:"noMovies,omitempty"`
	NoShows   bool  `json:"noShows,omitempty"`
	Platforms []int `json:"platforms,omitempty"` // request nothing that is on one of these
}

// refuse reports whether no title of the key's kind may be requested.
func (r requestRules) refuse(key string) bool {
	if strings.HasPrefix(key, movieKey) {
		return r.NoMovies
	}
	return r.NoShows
}

// readRequestRules must be followed by a call that fails with a refused token:
// BetaSeries then says here that the member has no platform.
func (s *Server) readRequestRules(ctx context.Context, conn connection, settings map[string]string) (requestRules, error) {
	rules := requestRules{NoMovies: settings[settingRequestMovies] == "false", NoShows: settings[settingRequestShows] == "false"}
	if settings[settingSkipPlatforms] != "true" || rules.NoMovies && rules.NoShows {
		return rules, nil
	}
	var answer struct {
		Services []struct {
			ID         looseInt `json:"id"`
			Subscribed bool     `json:"subscribed"`
		} `json:"services"`
	}
	if err := s.api.get(ctx, conn, "/platforms/services", url.Values{}, &answer); err != nil {
		return requestRules{}, err
	}
	if len(answer.Services) == 0 { // it lists them all, subscribed or not
		return requestRules{}, &apiFailure{kind: failureUnavailable}
	}
	for _, service := range answer.Services {
		if service.Subscribed {
			rules.Platforms = append(rules.Platforms, int(service.ID))
		}
	}
	return rules, nil
}

// described is a title as BetaSeries describes it.
type described struct {
	media  *pluginv1.WatchSyncMedia
	offers offers
}

// offers are the platforms that have a title, and since when.
type offers []offer

type offer struct {
	ID  looseInt `json:"id"`
	Day string   `json:"day"` // empty if it is already there
}

// UnmarshalJSON accepts the list of a movie, and the lists by kind of platform of
// a show. Anything else counts as no platform.
func (o *offers) UnmarshalJSON(data []byte) error {
	lists := map[string]json.RawMessage{"": data}
	_ = json.Unmarshal(data, &lists)
	var found offers
	for _, list := range lists {
		var some []offer
		_ = json.Unmarshal(list, &some) // what has an unexpected type is left empty
		found = append(found, some...)
	}
	*o = found
	return nil
}

func (o offers) isOnAny(platforms []int, now time.Time) bool {
	today := now.In(betaSeriesZone).Format(time.DateOnly)
	return slices.ContainsFunc(o, func(one offer) bool {
		return slices.Contains(platforms, int(one.ID)) && one.Day <= today
	})
}

// offer returns how to give a title to Silo, or nothing if it must not be given,
// and the plan that remembers it. A title on one of the member's platforms is
// given once without its TMDB ID, then waits: it is given again, and requested,
// when it leaves the platforms.
func (p listPlan) offer(key string, title described, now time.Time) (*pluginv1.WatchSyncMedia, listPlan) {
	isWaiting := slices.Contains(p.Next.Waiting, key)
	switch {
	case slices.Contains(p.Next.Backlog, key):
		p.Next.Backlog = without(p.Next.Backlog, key)
		return withoutTMDB(title.media), p
	case p.Rules.refuse(key) && isWaiting:
		return nil, p
	case p.Rules.refuse(key):
		return withoutTMDB(title.media), p
	case title.offers.isOnAny(p.Rules.Platforms, now):
		if isWaiting {
			return nil, p
		}
		p.Next.Waiting = append(slices.Clone(p.Next.Waiting), key)
		return withoutTMDB(title.media), p
	case isWaiting:
		p.Next.Waiting = without(p.Next.Waiting, key)
	}
	return title.media, p
}

func withoutTMDB(media *pluginv1.WatchSyncMedia) *pluginv1.WatchSyncMedia {
	ids := maps.Clone(media.GetExternalIds())
	delete(ids, "tmdb")
	return &pluginv1.WatchSyncMedia{MediaType: media.GetMediaType(), Title: media.GetTitle(), Year: media.GetYear(), ExternalIds: ids}
}
