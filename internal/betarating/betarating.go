// Package betarating reads the public rating of a movie or show, which
// BetaSeries gives without a member. It needs the app's key, so it runs in the
// relay, or in the plugin when an administrator gives their own key.
package betarating

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://api.betaseries.com"
	apiVersion     = "3.0"
	// A title can take two calls, and Silo waits 30 seconds.
	timeout        = 10 * time.Second
	maxAnswerBytes = 4 << 20

	// MaxMean is the best rating. Members give at least one star, so a mean close
	// to 0 is an error, as is an absurd number of votes.
	MaxMean  = 5
	minMean  = 0.1
	maxVotes = 1_000_000_000

	// CodeBadKey is the code of an Error when BetaSeries does not know the key.
	CodeBadKey   = 1001
	codeBadToken = 2001
	codeNotFound = 4001
)

// Types of title.
const (
	Movie = "movie"
	Show  = "show"
)

var (
	// ErrInvalidQuery means that a query has no usable ID, or a malformed one.
	ErrInvalidQuery = errors.New("invalid title")
	// ErrUnreachable means that BetaSeries did not answer. The cause is left
	// out, as it can quote the request.
	ErrUnreachable = errors.New("could not reach BetaSeries")

	numericID = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
	imdbID    = regexp.MustCompile(`^tt[0-9]{1,17}$`)
)

// Query names a title by its IDs on other sites. BetaSeries finds movies by
// TMDB or IMDb ID, and shows by TVDB or IMDb ID.
type Query struct {
	Type string `json:"type"`
	TMDB string `json:"tmdb,omitempty"`
	IMDb string `json:"imdb,omitempty"`
	TVDB string `json:"tvdb,omitempty"`
}

// Valid reports whether BetaSeries can look for the title, and every ID is well
// formed.
func (q Query) Valid() bool {
	return matches(numericID, q.TMDB) && matches(numericID, q.TVDB) && matches(imdbID, q.IMDb) && len(q.lookups()) > 0
}

func matches(pattern *regexp.Regexp, id string) bool { return id == "" || pattern.MatchString(id) }

// lookups returns the calls that can find the title, the surest first.
func (q Query) lookups() []string {
	path, name, id := "", "", ""
	switch q.Type {
	case Movie:
		path, name, id = "/movies/movie", "tmdb_id", q.TMDB
	case Show:
		path, name, id = "/shows/display", "thetvdb_id", q.TVDB
	default:
		return nil
	}
	var calls []string
	if id != "" {
		calls = append(calls, path+"?"+url.Values{name: {id}}.Encode())
	}
	if q.IMDb != "" {
		calls = append(calls, path+"?"+url.Values{"imdb_id": {q.IMDb}}.Encode())
	}
	return calls
}

// Rating is what BetaSeries members think of a title, from 0 to 5.
type Rating struct {
	Mean  float64
	Votes int64
}

// Valid reports whether somebody rated the title, on the expected scale.
func (r Rating) Valid() bool {
	return r.Mean >= minMean && r.Mean <= MaxMean && r.Votes > 0 && r.Votes <= maxVotes
}

// Options are the app's key and how to call BetaSeries.
type Options struct {
	Key       string
	UserAgent string
	BaseURL   string // empty for BetaSeries, set by tests
}

// Client reads ratings. Its errors are safe to log: they never include text
// from BetaSeries, which could repeat the key.
type Client struct {
	options Options
	http    *http.Client
}

// New returns a client for one app.
func New(options Options) *Client {
	options.BaseURL = cmp.Or(options.BaseURL, defaultBaseURL)
	return &Client{
		options: options,
		http: &http.Client{
			Timeout: timeout,
			// Following a redirect could hand the key to another site.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Error is an answer that gives neither a rating nor its absence.
type Error struct {
	HTTPStatus int
	Code       int    // first BetaSeries error code, 0 if none
	RetryAfter string // the header, if any
	// TitleOnly means that BetaSeries works, and fails on this title.
	TitleOnly bool
}

func (e *Error) Error() string {
	return fmt.Sprintf("unexpected answer from BetaSeries (HTTP %d, code %d)", e.HTTPStatus, e.Code)
}

// Lookup returns the rating of a title. It finds nothing if BetaSeries does not
// know the title or nobody rated it.
func (c *Client) Lookup(ctx context.Context, query Query) (rating Rating, found bool, err error) {
	if !query.Valid() {
		return Rating{}, false, ErrInvalidQuery
	}
	for _, target := range query.lookups() {
		title, err := c.get(ctx, target)
		if err != nil {
			return Rating{}, false, err
		}
		if title != nil {
			rating, found = title.rating()
			return rating, found, nil
		}
	}
	return Rating{}, false, nil
}

// title is a movie or show as BetaSeries gives it. Numbers may come as text.
type title struct {
	ID    int `json:"id"`
	Notes struct {
		Total json.RawMessage `json:"total"`
		Mean  json.RawMessage `json:"mean"`
	} `json:"notes"`
}

func (t title) rating() (Rating, bool) {
	votes, votesErr := strconv.ParseInt(unquote(t.Notes.Total), 10, 64)
	mean, meanErr := strconv.ParseFloat(unquote(t.Notes.Mean), 64)
	rating := Rating{Mean: mean, Votes: votes}
	if votesErr != nil || meanErr != nil || !rating.Valid() { // NaN is not valid
		return Rating{}, false
	}
	return rating, true
}

func unquote(number json.RawMessage) string { return strings.Trim(string(number), `"`) }

// get returns nil if BetaSeries does not know the title.
func (c *Client) get(ctx context.Context, target string) (*title, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.options.BaseURL+target, nil)
	if err != nil {
		return nil, ErrUnreachable
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.options.UserAgent)
	request.Header.Set("X-BetaSeries-Version", apiVersion)
	request.Header.Set("X-BetaSeries-Key", c.options.Key)
	response, err := c.http.Do(request)
	if err != nil {
		return nil, ErrUnreachable
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes))
	if err != nil {
		return nil, ErrUnreachable
	}
	return parse(response, body)
}

func parse(response *http.Response, body []byte) (*title, error) {
	var answer struct {
		Movie  *title `json:"movie"`
		Show   *title `json:"show"`
		Errors []struct {
			Code int `json:"code"`
		} `json:"errors"`
	}
	readErr := json.Unmarshal(body, &answer)
	code := 0
	if len(answer.Errors) > 0 {
		code = answer.Errors[0].Code
	}
	status := response.StatusCode
	// BetaSeries gives its error codes with HTTP 400, or 200.
	if code == codeNotFound && (status == http.StatusOK || status == http.StatusBadRequest) {
		return nil, nil
	}
	if readErr != nil || status != http.StatusOK || code != 0 {
		return nil, &Error{
			HTTPStatus: status, Code: code, RetryAfter: response.Header.Get("Retry-After"),
			TitleOnly: isTitleOnly(status, code, json.Valid(body)),
		}
	}
	found := cmp.Or(answer.Movie, answer.Show)
	if found == nil || found.ID == 0 {
		return nil, nil
	}
	return found, nil
}

// isTitleOnly follows what BetaSeries does: it answers some titles with HTTP
// 500, and explains its refusals with HTTP 400 or 200. Anything else, such as a
// page that is not JSON, is an outage.
func isTitleOnly(status, code int, isJSON bool) bool {
	switch status {
	case http.StatusInternalServerError:
		return true
	case http.StatusOK, http.StatusBadRequest:
		return isJSON && code != CodeBadKey && code != codeBadToken
	}
	return false
}
