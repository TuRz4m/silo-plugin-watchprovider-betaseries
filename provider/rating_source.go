package provider

import (
	"context"
	"errors"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betarating"
)

// ratingSource is one of the two ways to read a public rating: the relay, or
// the administrator's own key. Its errors are *ratingFailure.
type ratingSource interface {
	lookup(ctx context.Context, query betarating.Query) (betarating.Rating, bool, error)
}

// ratingFailure tells Silo what to do with the code: try the title again in a
// day for NotFound, or stop for now and come back to it for the others. Silo
// refuses to reset a title's metadata while a source fails, except for NotFound,
// FailedPrecondition and PermissionDenied. The message is shown to
// administrators.
type ratingFailure struct {
	code       codes.Code
	message    string
	retryAfter time.Duration // 0 if unknown
}

func (f *ratingFailure) Error() string { return f.message }

var errTitleFailed = &ratingFailure{code: codes.NotFound, message: "BetaSeries n'a pas pu donner la note de ce titre"}

func newRatingSource(settings loginSettings, apiURL string) ratingSource {
	if settings.serviceURL != "" {
		return relayRatings{relay: newRelayClient(settings.serviceURL)}
	}
	return directRatings{client: betarating.New(betarating.Options{Key: settings.apiKey, UserAgent: userAgent, BaseURL: apiURL})}
}

// relayRatings asks the relay, which keeps the key for itself.
type relayRatings struct{ relay *relayClient }

func (s relayRatings) lookup(ctx context.Context, query betarating.Query) (betarating.Rating, bool, error) {
	var answer struct {
		Found bool    `json:"found"`
		Mean  float64 `json:"mean"`
		Votes int64   `json:"votes"`
	}
	if err := s.relay.call(ctx, "/v1/rating", query, &answer); err != nil {
		return betarating.Rating{}, false, relayRatingFailure(err)
	}
	if !answer.Found {
		return betarating.Rating{}, false, nil
	}
	rating := betarating.Rating{Mean: answer.Mean, Votes: answer.Votes}
	if !rating.Valid() {
		return betarating.Rating{}, false, relayRatingFailure(&relayError{})
	}
	return rating, true, nil
}

func relayRatingFailure(err *relayError) *ratingFailure {
	switch err.code {
	case relayPrivate:
		return &ratingFailure{code: codes.PermissionDenied, message: relayPrivateText}
	case relayRateLimited:
		return &ratingFailure{code: codes.ResourceExhausted, message: slowDownText, retryAfter: err.retryAfter}
	case relayTitleFailed, relayInvalidRequest:
		return errTitleFailed
	}
	if err.noRoute {
		return &ratingFailure{code: codes.FailedPrecondition, message: "Le service de connexion ne sait pas encore donner les notes. Il faut le mettre à jour"}
	}
	return &ratingFailure{code: codes.Unavailable, message: "Le service de connexion ne donne pas les notes pour le moment"}
}

// directRatings asks BetaSeries with the administrator's own key.
type directRatings struct{ client *betarating.Client }

func (s directRatings) lookup(ctx context.Context, query betarating.Query) (betarating.Rating, bool, error) {
	rating, found, err := s.client.Lookup(ctx, query)
	if err != nil {
		return betarating.Rating{}, false, directRatingFailure(err)
	}
	return rating, found, nil
}

func directRatingFailure(err error) *ratingFailure {
	var answer *betarating.Error
	if errors.As(err, &answer) {
		switch {
		case answer.HTTPStatus == http.StatusTooManyRequests:
			return &ratingFailure{code: codes.ResourceExhausted, message: slowDownText, retryAfter: parseRetryAfter(answer.RetryAfter, time.Now())}
		case answer.Code == betarating.CodeBadKey:
			return &ratingFailure{code: codes.PermissionDenied, message: errRefusedKey.Error()}
		case answer.TitleOnly:
			return errTitleFailed
		}
	}
	return &ratingFailure{code: codes.Unavailable, message: unreachableText}
}
