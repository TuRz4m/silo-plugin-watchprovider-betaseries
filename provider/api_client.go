package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	apiURL     = "https://api.betaseries.com"
	apiVersion = "3.0"
	// A show with a thousand episodes is several megabytes.
	maxAnswerBytes = 32 << 20
)

// BetaSeries error codes. They come with HTTP 400, whatever the error is.
const (
	codeBadKey   = 1001
	codeBadToken = 2001
	codeNotFound = 4001
	// codeClubOnly answers a rewatch sent for someone who is not a club member.
	codeClubOnly = 403
)

// failureKind is what a failed call means for the item it was about.
type failureKind int

const (
	failureItem         failureKind = iota // this call failed, others may still work
	failureNotFound                        // BetaSeries does not know the title
	failureUnavailable                     // BetaSeries cannot be reached or does not answer normally
	failureRateLimited                     // BetaSeries asks to slow down
	failureUnauthorized                    // the profile must log in again
)

// apiFailure is the error of a BetaSeries call. It never holds the address, the
// answer's text or a Go HTTP error, so it cannot reveal the token.
type apiFailure struct {
	kind       failureKind
	code       int // BetaSeries error code, 0 if none
	retryAfter time.Duration
}

func (f *apiFailure) Error() string {
	return fmt.Sprintf("BetaSeries call failed (kind %d, code %d)", f.kind, f.code)
}

// apiClient calls the BetaSeries API for one member at a time.
type apiClient struct {
	http    *http.Client
	baseURL string
}

func newAPIClient() *apiClient {
	return &apiClient{http: newHTTPClient(), baseURL: apiURL}
}

// get reads path into out.
func (c *apiClient) get(ctx context.Context, conn connection, path string, query url.Values, out any) error {
	return c.call(ctx, conn, http.MethodGet, path+"?"+query.Encode(), nil, out)
}

// post sends a form. BetaSeries answers with the changed title, which is not
// needed.
func (c *apiClient) post(ctx context.Context, conn connection, path string, form url.Values) error {
	return c.call(ctx, conn, http.MethodPost, path, form, nil)
}

// remove deletes what query says.
func (c *apiClient) remove(ctx context.Context, conn connection, path string, query url.Values) error {
	return c.call(ctx, conn, http.MethodDelete, path+"?"+query.Encode(), nil, nil)
}

// call returns nil or an *apiFailure.
func (c *apiClient) call(ctx context.Context, conn connection, method, target string, form url.Values, out any) error {
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+target, strings.NewReader(form.Encode()))
	if err != nil {
		return &apiFailure{kind: failureItem}
	}
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+conn.token)
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("X-BetaSeries-Key", conn.clientID)
	request.Header.Set("X-BetaSeries-Version", apiVersion)
	response, err := c.http.Do(request)
	if err != nil {
		return &apiFailure{kind: failureUnavailable}
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes))
	if err != nil {
		return &apiFailure{kind: failureUnavailable}
	}
	if failure := classify(response, body); failure != nil {
		return failure
	}
	if out != nil && json.Unmarshal(body, out) != nil { // JSON, but not as expected
		return &apiFailure{kind: failureItem}
	}
	return nil
}

// classify returns nil for a normal answer. The status alone decides for an
// outage, and the BetaSeries code for everything else. An answer without a code,
// such as a 404 page, concerns BetaSeries as a whole and may pass. When reading
// several titles, codes 0 and 4001 with HTTP 200 only say that some are unknown.
func classify(response *http.Response, body []byte) *apiFailure {
	switch status := response.StatusCode; {
	case status == http.StatusTooManyRequests:
		return &apiFailure{kind: failureRateLimited, retryAfter: parseRetryAfter(response.Header.Get("Retry-After"), time.Now())}
	case status == http.StatusInternalServerError:
		return &apiFailure{kind: failureItem}
	case status > http.StatusInternalServerError:
		return &apiFailure{kind: failureUnavailable}
	}
	var answer struct {
		Errors []struct {
			Code int `json:"code"`
		} `json:"errors"`
	}
	readable := json.Unmarshal(body, &answer) == nil
	isOK := response.StatusCode == http.StatusOK
	isPartial := isOK && response.Request.Method == http.MethodGet
	code := 0
	if len(answer.Errors) > 0 {
		code = answer.Errors[0].Code
	}
	switch {
	case readable && len(answer.Errors) > 0 && !(isPartial && (code == 0 || code == codeNotFound)):
		return &apiFailure{kind: kindOf(code), code: code}
	case response.StatusCode == http.StatusUnauthorized:
		return &apiFailure{kind: failureUnauthorized}
	case response.StatusCode == http.StatusBadRequest:
		return &apiFailure{kind: failureItem}
	case !isOK || !readable:
		return &apiFailure{kind: failureUnavailable}
	}
	return nil
}

func kindOf(code int) failureKind {
	switch code {
	case codeBadKey, codeBadToken: // a new login also brings the current key
		return failureUnauthorized
	case codeNotFound:
		return failureNotFound
	default:
		return failureItem
	}
}
