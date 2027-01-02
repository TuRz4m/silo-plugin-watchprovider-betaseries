package provider

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betarating"
)

const (
	// ratingSourceID names the rating in Silo, as declared in manifest.json.
	ratingSourceID = "betaseries"

	// Two lookups a second stay below the relay's limit, even for two servers
	// that share an address. Silo also looks titles up while it scans: a longer
	// wait would slow the scan down, and a refused title gets its rating later.
	// The wait fits bulk_lookup_limit in manifest.json, so Silo's own pass over
	// the library is refused only during a scan.
	lookupInterval = time.Second / 2
	maxLookupWait  = time.Second
	// lookupPause follows a failure that is not about one title.
	lookupPause = time.Minute
)

// PublicRatings implements metadata_provider.v1. It gives what BetaSeries
// members think of a movie or show, and nothing else, so that it cannot change
// a title in Silo.
type PublicRatings struct {
	pluginv1.UnimplementedMetadataProviderServer
	apiURL string // empty for BetaSeries, set by tests
	now    func() time.Time

	mu          sync.Mutex
	source      ratingSource
	settingsErr error
	pace        pace
	pausedUntil time.Time
	pauseErr    error
}

// NewPublicRatings returns a source of ratings that uses the relay until
// Configure says otherwise.
func NewPublicRatings() *PublicRatings { return newPublicRatings("") }

func newPublicRatings(apiURL string) *PublicRatings {
	return &PublicRatings{
		apiURL: apiURL, now: time.Now,
		source: newRatingSource(loginSettings{serviceURL: relayURL}, apiURL),
		pace:   pace{interval: lookupInterval, maxWait: maxLookupWait},
	}
}

// Configure receives the extension's settings when Silo starts the plugin. Bad
// ones stop the ratings only: an error here would stop the whole plugin.
func (p *PublicRatings) Configure(_ context.Context, entries []*pluginv1.ConfigEntry) error {
	settings, err := readLoginSettings(entryValues(entries))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.source, p.settingsErr = nil, err
	if err == nil {
		p.source = newRatingSource(settings, p.apiURL)
	}
	return nil
}

// GetMetadata returns the rating of a title, or no title if there is none.
func (p *PublicRatings) GetMetadata(ctx context.Context, request *pluginv1.GetMetadataRequest) (*pluginv1.GetMetadataResponse, error) {
	query := ratingQuery(request)
	if !query.Valid() {
		return &pluginv1.GetMetadataResponse{}, nil
	}
	source, err := p.takeTurn(ctx)
	if err != nil {
		return nil, err
	}
	rating, found, err := source.lookup(ctx, query)
	if err != nil {
		return nil, p.failed(ctx, err)
	}
	if !found {
		return &pluginv1.GetMetadataResponse{}, nil
	}
	return &pluginv1.GetMetadataResponse{Item: &pluginv1.MetadataItem{Ratings: ratingFields(rating)}}, nil
}

// ratingQuery keeps the well-formed IDs that BetaSeries can look up.
func ratingQuery(request *pluginv1.GetMetadataRequest) betarating.Query {
	id := func(name string) string { return request.GetProviderIds().GetFields()[name].GetStringValue() }
	query := betarating.Query{}
	if imdbID := id("imdb"); imdbIDPattern.MatchString(imdbID) {
		query.IMDb = imdbID
	}
	switch request.GetItemType() {
	case "movie":
		query.Type = betarating.Movie
		if tmdbID := id("tmdb"); numericIDPattern.MatchString(tmdbID) {
			query.TMDB = tmdbID
		}
	case "series":
		query.Type = betarating.Show
		if tvdbID := id("tvdb"); numericIDPattern.MatchString(tvdbID) {
			query.TVDB = tvdbID
		}
	}
	return query
}

// ratingFields is the form Silo expects: a score out of 100, whatever the scale
// the source is shown with.
func ratingFields(rating betarating.Rating) *structpb.Struct {
	score := math.Round(rating.Mean/betarating.MaxMean*1000) / 10
	entry := &structpb.Struct{Fields: map[string]*structpb.Value{
		"score": structpb.NewNumberValue(score),
		"votes": structpb.NewNumberValue(float64(rating.Votes)),
	}}
	sources := &structpb.Struct{Fields: map[string]*structpb.Value{ratingSourceID: structpb.NewStructValue(entry)}}
	return &structpb.Struct{Fields: map[string]*structpb.Value{"sources": structpb.NewStructValue(sources)}}
}

// takeTurn waits until the next lookup may start, and returns where to ask.
func (p *PublicRatings) takeTurn(ctx context.Context) (ratingSource, error) {
	source, wait, err := p.reserve()
	if err != nil {
		return nil, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
	if ctx.Err() != nil {
		return nil, grpcstatus.FromContextError(ctx.Err()).Err()
	}
	// Another lookup may have failed in the meantime.
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.now().Before(p.pausedUntil) {
		return nil, p.pauseErr
	}
	return source, nil
}

func (p *PublicRatings) reserve() (ratingSource, time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.settingsErr != nil {
		return nil, 0, grpcstatus.Error(codes.FailedPrecondition, p.settingsErr.Error())
	}
	now := p.now()
	if now.Before(p.pausedUntil) {
		return nil, 0, p.pauseErr
	}
	wait, ok := p.pace.reserve(now)
	if !ok {
		return nil, 0, grpcstatus.Error(codes.ResourceExhausted, slowDownText)
	}
	return p.source, wait, nil
}

// failed returns the error for Silo. If the failure is not about one title, the
// next lookups fail the same way for a while, without a call.
func (p *PublicRatings) failed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return grpcstatus.FromContextError(ctx.Err()).Err()
	}
	failure := &ratingFailure{code: codes.Unavailable, message: err.Error()}
	_ = errors.As(err, &failure)
	answer := grpcstatus.Error(failure.code, failure.message)
	if failure.code == codes.NotFound {
		return answer
	}
	delay := failure.retryAfter
	if delay <= 0 {
		delay = lookupPause
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if until := p.now().Add(delay); until.After(p.pausedUntil) {
		p.pausedUntil, p.pauseErr = until, answer
	}
	return answer
}

// pace spreads lookups over time.
type pace struct {
	interval time.Duration
	maxWait  time.Duration
	next     time.Time
}

// reserve returns how long to wait for a turn. It refuses a turn that is too far
// away, so that a long queue does not hold up Silo's own work.
func (p *pace) reserve(now time.Time) (time.Duration, bool) {
	wait := max(0, p.next.Sub(now))
	if wait > p.maxWait {
		return 0, false
	}
	p.next = now.Add(wait + p.interval)
	return wait, true
}

// The rest of the service has nothing to give: this source never identifies a
// title.

func (p *PublicRatings) Search(context.Context, *pluginv1.SearchMetadataRequest) (*pluginv1.SearchMetadataResponse, error) {
	return &pluginv1.SearchMetadataResponse{}, nil
}

func (p *PublicRatings) GetPersonDetail(context.Context, *pluginv1.GetPersonDetailRequest) (*pluginv1.GetPersonDetailResponse, error) {
	return &pluginv1.GetPersonDetailResponse{}, nil
}

func (p *PublicRatings) GetSeasons(context.Context, *pluginv1.GetSeasonsRequest) (*pluginv1.GetSeasonsResponse, error) {
	return &pluginv1.GetSeasonsResponse{}, nil
}

func (p *PublicRatings) GetEpisodes(context.Context, *pluginv1.GetEpisodesRequest) (*pluginv1.GetEpisodesResponse, error) {
	return &pluginv1.GetEpisodesResponse{}, nil
}

func (p *PublicRatings) GetImages(context.Context, *pluginv1.GetImagesRequest) (*pluginv1.GetImagesResponse, error) {
	return &pluginv1.GetImagesResponse{}, nil
}

func (p *PublicRatings) ResolveImageURL(context.Context, *pluginv1.ResolveImageURLRequest) (*pluginv1.ResolveImageURLResponse, error) {
	return &pluginv1.ResolveImageURLResponse{}, nil
}

func (p *PublicRatings) ResolveImageURLs(context.Context, *pluginv1.ResolveImageURLsRequest) (*pluginv1.ResolveImageURLsResponse, error) {
	return &pluginv1.ResolveImageURLsResponse{}, nil
}
