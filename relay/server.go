package relay

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"time"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betalogin"
	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betarating"
)

const (
	userAgent       = "silo-betaseries-relay"
	limitWindow     = time.Minute
	maxRequestBytes = 1 << 10
)

// A login needs one device call, then a token call at most every five seconds.
var (
	deviceLimits = limits{client: 5, total: 60}
	tokenLimits  = limits{client: 30, total: 600}
)

// Error codes, as the plugin receives them.
const (
	errorPrivate        = "private"
	errorRateLimited    = "rate_limited"
	errorInvalidRequest = "invalid_request"
	errorUpstream       = "upstream"
	// errorTitleFailed means that BetaSeries fails on this title only.
	errorTitleFailed = "title_failed"
)

// BetaSeries does not document what a device code looks like, so any printable
// text is accepted. It is always sent form-encoded.
var deviceCodePattern = regexp.MustCompile(`^[!-~]{8,512}$`)

type server struct {
	access  AccessList
	trusted []netip.Prefix
	login   *betalogin.Client
	ratings *betarating.Client
	cache   *ratingCache
	gate    *lookupGate
	// clientID is the app's public key, which the plugin needs for every call.
	clientID string
	log      *slog.Logger
}

// NewHandler returns the relay's routes: one starts a login, one finishes it, one
// gives the public rating of a title, and one reports that the relay is running.
func NewHandler(config Config, log *slog.Logger) http.Handler {
	return newHandler(config, log, "")
}

func newHandler(config Config, log *slog.Logger, baseURL string) http.Handler {
	s := &server{
		access: config.Access, trusted: config.TrustedProxies,
		login: betalogin.New(betalogin.Options{
			ClientID: config.ClientID, ClientSecret: config.ClientSecret, UserAgent: userAgent, BaseURL: baseURL,
		}),
		ratings: betarating.New(betarating.Options{
			Key: config.ClientID, UserAgent: userAgent, BaseURL: baseURL,
		}),
		cache:    newRatingCache(maxCachedRatings, ratingLifetime, time.Now),
		gate:     newLookupGate(maxLookups, lookupsPerMinute, time.Now),
		clientID: config.ClientID, log: log,
	}
	mux := http.NewServeMux()
	mux.Handle("POST /v1/device", s.guard(newLimiter(deviceLimits, limitWindow, time.Now), s.device))
	mux.Handle("POST /v1/token", s.guard(newLimiter(tokenLimits, limitWindow, time.Now), s.token))
	mux.Handle("POST /v1/rating", s.guard(newLimiter(ratingLimits, limitWindow, time.Now), s.rating))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		s.reply(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	return hangUp(mux)
}

// hangUp stops reading a request once it is answered. Go would otherwise wait
// for the rest of a refused request, so a stranger could hold many connections.
func hangUp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		// Not every ResponseWriter can do this, and the server's read timeout
		// remains.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now())
	})
}

// guard lets a request through only from an allowed address and within the
// limit.
func (s *server) guard(limits *limiter, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client, err := clientAddr(r, s.trusted)
		if err != nil {
			s.log.Warn("refused: unknown client address", "reason", err.Error(), "connection", r.RemoteAddr)
			s.fail(w, http.StatusForbidden, errorPrivate)
			return
		}
		if !s.access.Allows(client) {
			s.log.Warn("refused: address is not in "+envAllowedIPs, "client", client.String())
			s.fail(w, http.StatusForbidden, errorPrivate)
			return
		}
		if allowed, wait := limits.allow(client); !allowed {
			s.slowDown(w, wait)
			return
		}
		next(w, r)
	})
}

func (s *server) device(w http.ResponseWriter, r *http.Request) {
	login, err := s.login.Start(r.Context())
	if err != nil {
		s.upstreamFailed(w, "could not start a login", err)
		return
	}
	s.log.Info("login started")
	s.reply(w, http.StatusOK, login)
}

func (s *server) token(w http.ResponseWriter, r *http.Request) {
	code, err := readDeviceCode(w, r)
	if err != nil {
		s.fail(w, http.StatusBadRequest, errorInvalidRequest)
		return
	}
	status, token, err := s.login.Exchange(r.Context(), code)
	if err != nil {
		s.upstreamFailed(w, "could not finish a login", err)
		return
	}
	if status == betalogin.StatusRefused {
		// Plugins do not know this status: for them the login goes on until the
		// code expires, so only this log can say what is wrong.
		s.log.Warn("BetaSeries refused a login: " + envClientSecret + " or the device code is wrong")
		status = betalogin.StatusPending
	}
	answer := map[string]string{"status": status}
	if status == betalogin.StatusAuthorized {
		answer = map[string]string{"status": status, "access_token": token, "client_id": s.clientID}
	}
	if status != betalogin.StatusPending {
		s.log.Info("login finished", "status", status)
	}
	s.reply(w, http.StatusOK, answer)
}

func readDeviceCode(w http.ResponseWriter, r *http.Request) (string, error) {
	var request struct {
		DeviceCode string `json:"device_code"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err := decodeOnly(decoder, &request); err != nil {
		return "", err
	}
	if !deviceCodePattern.MatchString(request.DeviceCode) {
		return "", errors.New("invalid device code")
	}
	return request.DeviceCode, nil
}

// decodeOnly reads the one JSON value of a request.
func decodeOnly(decoder *json.Decoder, out any) error {
	if err := decoder.Decode(out); err != nil {
		return err
	}
	// Nothing may follow, and reading to the end enforces the size limit.
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected data after the request")
	}
	return nil
}

func (s *server) upstreamFailed(w http.ResponseWriter, message string, err error) {
	s.log.Error(message, "error", err.Error())
	s.fail(w, http.StatusBadGateway, errorUpstream)
}

// slowDown says when to try again.
func (s *server) slowDown(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	s.fail(w, http.StatusTooManyRequests, errorRateLimited)
}

func (s *server) fail(w http.ResponseWriter, status int, code string) {
	s.reply(w, status, map[string]string{"error": code})
}

func (s *server) reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		s.log.Warn("could not send the answer", "error", err.Error())
	}
}
