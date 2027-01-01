package provider

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	requestTimeout    = 15 * time.Second
	userAgent         = "silo-plugin-watchprovider-betaseries"
	defaultRetryAfter = time.Minute
	maxRetryAfter     = time.Hour
)

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
		// Following a redirect could hand a token or a login code to another site.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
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
