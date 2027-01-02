package betarating

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testKey = "public-app-key"

// newAPI answers each request URI with a fixed body, and "not found" otherwise.
// It records the URIs it receives.
func newAPI(t *testing.T, answers map[string]string) (*Client, *[]string) {
	t.Helper()
	var calls []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.RequestURI())
		if r.Method != http.MethodGet || r.Header.Get("X-BetaSeries-Key") != testKey || r.Header.Get("X-BetaSeries-Version") == "" ||
			r.Header.Get("User-Agent") != "test-agent" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request %s %v", r.Method, r.Header)
		}
		body, known := answers[r.URL.RequestURI()]
		if !known {
			w.WriteHeader(http.StatusBadRequest)
			body = `{"errors":[{"code":4001,"text":"Aucun film trouvé."}]}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(api.Close)
	return New(Options{Key: testKey, UserAgent: "test-agent", BaseURL: api.URL}), &calls
}

func TestLookupFindsTheRating(t *testing.T) {
	const movie = `{"movie":{"id":200,"notes":{"total":6560,"mean":4.35,"user":0}},"errors":[]}`
	const show = `{"show":{"id":481,"notes":{"total":"14171","mean":"4.7","user":null}},"errors":[]}`
	for name, test := range map[string]struct {
		query   Query
		answers map[string]string
		want    Rating
		calls   int
	}{
		"movie by TMDB ID": {Query{Type: Movie, TMDB: "603", IMDb: "tt0133093"}, map[string]string{"/movies/movie?tmdb_id=603": movie}, Rating{4.35, 6560}, 1},
		"movie by IMDb ID": {Query{Type: Movie, IMDb: "tt0133093"}, map[string]string{"/movies/movie?imdb_id=tt0133093": movie}, Rating{4.35, 6560}, 1},
		"movie by IMDb ID when the TMDB ID is unknown": {
			Query{Type: Movie, TMDB: "603", IMDb: "tt0133093"}, map[string]string{"/movies/movie?imdb_id=tt0133093": movie}, Rating{4.35, 6560}, 2},
		"show by TVDB ID, numbers as text": {Query{Type: Show, TVDB: "81189", TMDB: "1396"}, map[string]string{"/shows/display?thetvdb_id=81189": show}, Rating{4.7, 14171}, 1},
		"show by IMDb ID":                  {Query{Type: Show, IMDb: "tt0903747"}, map[string]string{"/shows/display?imdb_id=tt0903747": show}, Rating{4.7, 14171}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			client, calls := newAPI(t, test.answers)
			got, found, err := client.Lookup(context.Background(), test.query)
			if err != nil || !found || got != test.want {
				t.Fatalf("got %+v, %v, %v, want %+v", got, found, err, test.want)
			}
			if len(*calls) != test.calls {
				t.Fatalf("calls = %v, want %d", *calls, test.calls)
			}
		})
	}
}

func TestLookupWithoutRating(t *testing.T) {
	for name, body := range map[string]string{
		"unknown title":   `{"movie":{},"errors":[{"code":4001,"text":"?"}]}`,
		"no votes":        `{"movie":{"id":1,"notes":{"total":0,"mean":0}}}`,
		"no notes":        `{"movie":{"id":1,"notes":null}}`,
		"null numbers":    `{"movie":{"id":1,"notes":{"total":null,"mean":null}}}`,
		"mean too high":   `{"movie":{"id":1,"notes":{"total":5,"mean":5.1}}}`,
		"mean below zero": `{"movie":{"id":1,"notes":{"total":5,"mean":-1}}}`,
		"mean of zero":    `{"movie":{"id":1,"notes":{"total":5,"mean":0}}}`,
		"not a number":    `{"movie":{"id":1,"notes":{"total":"5","mean":"NaN"}}}`,
		"odd vote count":  `{"movie":{"id":1,"notes":{"total":1.5,"mean":4}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := newAPI(t, map[string]string{"/movies/movie?tmdb_id=603": body})
			if got, found, err := client.Lookup(context.Background(), Query{Type: Movie, TMDB: "603"}); err != nil || found {
				t.Fatalf("got %+v, %v, %v, want nothing", got, found, err)
			}
		})
	}
}

func TestQueriesAreChecked(t *testing.T) {
	for name, query := range map[string]Query{
		"no type":                 {TMDB: "603"},
		"unknown type":            {Type: "episode", TMDB: "603"},
		"no ID":                   {Type: Movie},
		"movie with TVDB ID only": {Type: Movie, TVDB: "1"},
		"show with TMDB ID only":  {Type: Show, TMDB: "1"},
		"injected parameter":      {Type: Movie, TMDB: "603&id=1"},
		"bad second ID":           {Type: Movie, TMDB: "603", IMDb: "../members"},
		"bad unused ID":           {Type: Movie, TMDB: "603", TVDB: "x"},
		"zero":                    {Type: Movie, TMDB: "0"},
		"too long":                {Type: Movie, TMDB: strings.Repeat("9", 19)},
	} {
		t.Run(name, func(t *testing.T) {
			client, calls := newAPI(t, nil)
			if query.Valid() {
				t.Error("the query is valid")
			}
			if _, _, err := client.Lookup(context.Background(), query); !errors.Is(err, ErrInvalidQuery) {
				t.Errorf("err = %v", err)
			}
			if len(*calls) != 0 {
				t.Errorf("BetaSeries was called: %v", *calls)
			}
		})
	}
}

func TestFailures(t *testing.T) {
	const leak = `{"errors":[{"code":CODE,"text":"bad key ` + testKey + `"}]}`
	for name, test := range map[string]struct {
		status int
		body   string
		want   Error
	}{
		"bad key":          {400, strings.Replace(leak, "CODE", "1001", 1), Error{HTTPStatus: 400, Code: CodeBadKey}},
		"other error":      {400, strings.Replace(leak, "CODE", "9", 1), Error{HTTPStatus: 400, Code: 9, TitleOnly: true}},
		"error with 200":   {200, strings.Replace(leak, "CODE", "1001", 1), Error{HTTPStatus: 200, Code: CodeBadKey}},
		"broken title":     {500, testKey, Error{HTTPStatus: 500, TitleOnly: true}},
		"unexpected JSON":  {200, `{"movie":{"id":1,"notes":[]}}`, Error{HTTPStatus: 200, TitleOnly: true}},
		"bad token":        {400, strings.Replace(leak, "CODE", "2001", 1), Error{HTTPStatus: 400, Code: 2001}},
		"slow down":        {429, testKey, Error{HTTPStatus: 429, RetryAfter: "7"}},
		"outage":           {503, strings.Replace(leak, "CODE", "4001", 1), Error{HTTPStatus: 503, Code: 4001, RetryAfter: "7"}},
		"a page, not JSON": {200, "<html>" + testKey, Error{HTTPStatus: 200}},
		"redirect":         {302, "", Error{HTTPStatus: 302}},
		"missing page":     {404, "{}", Error{HTTPStatus: 404}},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Location", "/elsewhere")
				if test.want.RetryAfter != "" {
					w.Header().Set("Retry-After", test.want.RetryAfter)
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer api.Close()
			client := New(Options{Key: testKey, BaseURL: api.URL})
			_, found, err := client.Lookup(context.Background(), Query{Type: Movie, TMDB: "603", IMDb: "tt0133093"})
			var failure *Error
			if found || !errors.As(err, &failure) || *failure != test.want {
				t.Fatalf("got %v, %#v, want %#v", found, err, test.want)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("the error repeats the key: %v", err)
			}
			if calls != 1 {
				t.Errorf("%d calls, want 1", calls)
			}
		})
	}
}

func TestUnreachable(t *testing.T) {
	for name, url := range map[string]string{"closed port": "http://127.0.0.1:1", "bad address": "http://\x7f"} {
		t.Run(name, func(t *testing.T) {
			_, _, err := New(Options{Key: testKey, BaseURL: url}).Lookup(context.Background(), Query{Type: Show, TVDB: "81189"})
			if !errors.Is(err, ErrUnreachable) || strings.Contains(err.Error(), "81189") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// The relay can be anyone's, so what it says is checked too.
func TestImplausibleRatings(t *testing.T) {
	for _, rating := range []Rating{
		{Mean: 4, Votes: 0}, {Mean: 4, Votes: -1}, {Mean: 4, Votes: 1 << 62},
		{Mean: 0, Votes: 5}, {Mean: 1e-300, Votes: 5}, {Mean: 5.1, Votes: 5}, {Mean: math.NaN(), Votes: 5},
	} {
		if rating.Valid() {
			t.Errorf("%+v is valid", rating)
		}
	}
	for _, rating := range []Rating{{Mean: 5, Votes: 1}, {Mean: 0.5, Votes: 3}, {Mean: 4.7, Votes: 14171}} {
		if !rating.Valid() {
			t.Errorf("%+v is not valid", rating)
		}
	}
}
