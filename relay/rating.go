package relay

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betarating"
)

const (
	ratingLifetime   = 24 * time.Hour
	maxCachedRatings = 10_000
)

// A plugin asks for at most 120 ratings a minute, and two servers may share an
// address. Most answers come from memory, and lookupGate limits the others.
var ratingLimits = limits{client: 250, total: 1200}

// ratingAnswer is all that the relay tells about a title.
type ratingAnswer struct {
	Found bool    `json:"found"`
	Mean  float64 `json:"mean,omitempty"` // from 0 to 5
	Votes int64   `json:"votes,omitempty"`
}

// rating answers with the public rating of one title. The caller only names the
// title: it chooses neither the BetaSeries call nor what comes back, so this
// cannot be used as a general access to the API.
func (s *server) rating(w http.ResponseWriter, r *http.Request) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	decoder.DisallowUnknownFields()
	var query betarating.Query
	if decodeOnly(decoder, &query) != nil || !query.Valid() {
		s.fail(w, http.StatusBadRequest, errorInvalidRequest)
		return
	}
	if answer, known := s.cache.get(query); known {
		s.reply(w, http.StatusOK, answer)
		return
	}
	leave, wait := s.gate.enter()
	if leave == nil {
		s.slowDown(w, wait)
		return
	}
	defer leave()
	rating, found, err := s.ratings.Lookup(r.Context(), query)
	if r.Context().Err() != nil {
		return // the caller left
	}
	if err != nil {
		s.ratingFailed(w, err)
		return
	}
	answer := ratingAnswer{Found: found, Mean: rating.Mean, Votes: rating.Votes}
	s.cache.put(query, answer)
	s.reply(w, http.StatusOK, answer)
}

func (s *server) ratingFailed(w http.ResponseWriter, err error) {
	var answer *betarating.Error
	switch {
	case errors.As(err, &answer) && answer.HTTPStatus == http.StatusTooManyRequests:
		wait := s.gate.pause(answer.RetryAfter)
		s.log.Warn("BetaSeries asks to slow down, ratings are paused", "pause", wait.String())
		s.slowDown(w, wait)
	case errors.As(err, &answer) && answer.TitleOnly:
		s.log.Warn("could not read the rating of a title", "error", err.Error())
		s.fail(w, http.StatusBadGateway, errorTitleFailed)
	default:
		s.upstreamFailed(w, "could not read a rating", err)
	}
}

// ratingCache remembers answers, unknown titles included. Once full, it forgets
// the expired ones, or else any one, so strangers can neither make it grow nor
// keep new titles out.
type ratingCache struct {
	size     int
	lifetime time.Duration
	now      func() time.Time

	mu      sync.Mutex
	entries map[betarating.Query]cachedRating
}

type cachedRating struct {
	answer  ratingAnswer
	expires time.Time
}

func newRatingCache(size int, lifetime time.Duration, now func() time.Time) *ratingCache {
	return &ratingCache{size: size, lifetime: lifetime, now: now, entries: map[betarating.Query]cachedRating{}}
}

func (c *ratingCache) get(query betarating.Query) (ratingAnswer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, known := c.entries[query]
	if !known || !c.now().Before(entry.expires) {
		return ratingAnswer{}, false
	}
	return entry.answer, true
}

func (c *ratingCache) put(query betarating.Query, answer ratingAnswer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if _, known := c.entries[query]; !known && len(c.entries) >= c.size {
		for key, entry := range c.entries {
			if !now.Before(entry.expires) {
				delete(c.entries, key)
			}
		}
		for key := range c.entries {
			if len(c.entries) < c.size {
				break
			}
			delete(c.entries, key)
		}
	}
	c.entries[query] = cachedRating{answer: answer, expires: now.Add(c.lifetime)}
}
