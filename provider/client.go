package provider

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	webhookEndpoint   = "https://www.betaseries.com" + webhookPath
	requestTimeout    = 15 * time.Second
	userAgent         = "silo-plugin-watchprovider-betaseries"
	defaultRetryAfter = time.Minute
	maxRetryAfter     = time.Hour
	maxDiscardedBytes = 64 << 10
)

// outcome is what a webhook request means for the event it carried.
type outcome int

const (
	outcomeUnknown      outcome = iota
	outcomeSent                 // accepted; BetaSeries never says whether it matched the title
	outcomeRejected             // BetaSeries will not accept this request
	outcomeFailed               // this request failed, others may still work
	outcomeUnavailable          // BetaSeries cannot be reached, or its webhook does not respond normally
	outcomeRateLimited          // BetaSeries asks to slow down
	outcomeUnauthorized         // BetaSeries refuses the token
)

// delivery deliberately carries no error: Go's HTTP errors include the request
// URL, and the URL contains the token.
type delivery struct {
	outcome    outcome
	retryAfter time.Duration
}

type webhookClient struct {
	http     *http.Client
	endpoint string
}

func newWebhookClient() *webhookClient {
	return &webhookClient{
		endpoint: webhookEndpoint,
		http: &http.Client{
			Timeout: requestTimeout,
			// Following a redirect could hand the token to another site.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// send posts one Plex payload the way Plex does: as a multipart form with a
// single "payload" field.
func (c *webhookClient) send(ctx context.Context, token string, payload []byte) delivery {
	request, err := c.newRequest(ctx, token, payload)
	if err != nil {
		return delivery{outcome: outcomeFailed}
	}
	response, err := c.http.Do(request)
	if err != nil {
		return delivery{outcome: outcomeUnavailable}
	}
	defer func() { _ = response.Body.Close() }()
	// Reading the body lets the connection be reused. Its content is unused,
	// so a read error changes nothing.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxDiscardedBytes))
	return classifyResponse(response)
}

func (c *webhookClient) newRequest(ctx context.Context, token string, payload []byte) (*http.Request, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("payload", string(payload)); err != nil {
		return nil, err
	}
	if err := form.Close(); err != nil {
		return nil, err
	}
	target := c.endpoint + "?" + url.Values{"token": {token}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, &body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.Header.Set("User-Agent", userAgent)
	return request, nil
}

// classifyResponse gives up on an event only when the answer is about its
// content. The address is the same for every event, so an answer such as 403,
// 404, or a redirect concerns BetaSeries as a whole and may pass.
func classifyResponse(response *http.Response) delivery {
	switch status := response.StatusCode; {
	case status >= 200 && status < 300:
		return delivery{outcome: outcomeSent}
	case status == http.StatusBadRequest, status == http.StatusRequestEntityTooLarge, status == http.StatusUnprocessableEntity:
		return delivery{outcome: outcomeRejected}
	case status == http.StatusUnauthorized:
		return delivery{outcome: outcomeUnauthorized}
	case status == http.StatusTooManyRequests:
		return delivery{
			outcome:    outcomeRateLimited,
			retryAfter: parseRetryAfter(response.Header.Get("Retry-After"), time.Now()),
		}
	case status == http.StatusInternalServerError:
		return delivery{outcome: outcomeFailed}
	default:
		return delivery{outcome: outcomeUnavailable}
	}
}

// parseRetryAfter reads a Retry-After header, in seconds or as a date, and
// keeps the delay between one second and maxRetryAfter.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	var delay time.Duration
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil {
		delay = time.Duration(seconds) * time.Second
	} else if date, err := http.ParseTime(value); err == nil {
		delay = date.Sub(now)
	}
	if delay <= 0 {
		return defaultRetryAfter
	}
	return min(delay, maxRetryAfter)
}
