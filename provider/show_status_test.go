package provider

import (
	"encoding/json"
	"net/url"
	"testing"
)

// An archived show disappears from view, so a doubt must never archive one.
func TestOnlyKnownStatusesAreFinal(t *testing.T) {
	for status, want := range map[looseText]bool{"Ended": true, "Continuing": false, "": false, "Unknown": false, "Pilot": false} {
		if got := isOver(status); got != want {
			t.Errorf("isOver(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestFinishedNeedsAKnownCount(t *testing.T) {
	for _, tc := range []struct {
		status    looseText
		remaining string
		want      bool
	}{
		{"Ended", "0", true},
		{"Ended", `"0"`, true},
		{"Ended", "1", false},
		{"Ended", "-1", false},
		{"Ended", "null", false},
		{"Ended", `""`, false},
		{"Ended", "{}", false},
		{"Ended", "", false}, // not given
		{"Continuing", "0", false},
		{"", "0", false},
	} {
		var left episodesLeft
		if tc.remaining != "" {
			if err := json.Unmarshal([]byte(tc.remaining), &left); err != nil {
				t.Fatalf("%s: %v", tc.remaining, err)
			}
		}
		if got := isFinishedShow(tc.status, left); got != tc.want {
			t.Errorf("%q with %s left: got %v, want %v", tc.status, tc.remaining, got, tc.want)
		}
	}
}

func TestAccountShowsCarryTheirState(t *testing.T) {
	fake := newFakeBetaSeries(t)
	finished, started := seenShow(1, 2, 2), seenShow(2, 1, 3)
	finished.status, finished.archived = "Ended", true
	special := fakeWatch{id: 1900, tvdbID: 19000, season: 0, number: 1}
	announced := fakeWatch{id: 2900, tvdbID: 29000, season: 2, number: 1, unaired: true}
	finished.episodes, started.episodes = append(finished.episodes, special), append(started.episodes, announced)
	fake.shows = []*fakeShow{finished, started}
	shows, isComplete, err := newTestServer(fake.URL).accountShows(t.Context(), connection{token: testToken})
	if err != nil || !isComplete || len(shows) != 2 {
		t.Fatalf("got %v, complete: %v, error: %v", shows, isComplete, err)
	}
	if one := shows[0]; !one.Archived || one.Status != "Ended" || !isFinishedShow(one.Status, one.Remaining) {
		t.Errorf("finished show = %+v", one)
	}
	if one := shows[1]; one.Archived || one.Status != "Continuing" || one.Remaining != (episodesLeft{count: 2, isKnown: true}) {
		t.Errorf("started show = %+v", one)
	}
}

func TestOddShowStatesHideNoOtherShow(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.intercept = func(route string, _ url.Values, _ int) *answer {
		return &answer{200, `{"total":3,"errors":[],"shows":[
			{"id":1,"status":7,"user":{"archived":true,"remaining":null}},
			{"id":2,"status":"Ended","user":{"archived":true}},
			{"id":3,"status":"Ended","user":{"archived":true,"remaining":0}}]}`}
	}
	shows, isComplete, err := newTestServer(fake.URL).accountShows(t.Context(), connection{token: testToken})
	if err != nil || !isComplete || len(shows) != 3 {
		t.Fatalf("got %v, complete: %v, error: %v", shows, isComplete, err)
	}
	for i, want := range []bool{false, false, true} {
		if got := isFinishedShow(shows[i].Status, shows[i].Remaining); got != want || !shows[i].Archived {
			t.Errorf("show %d = %+v, want finished: %v", i+1, shows[i], want)
		}
	}
}
