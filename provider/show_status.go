package provider

import (
	"slices"
	"strconv"
	"strings"
)

// finalStatuses are those of a show that will have no new season. BetaSeries does
// not document them, so any other status counts as not final.
var finalStatuses = []looseText{"Ended"}

func isOver(status looseText) bool { return slices.Contains(finalStatuses, status) }

// episodesLeft is how many episodes the member has not seen, if BetaSeries says
// so. Its count ignores specials.
type episodesLeft struct {
	count   int
	isKnown bool
}

// UnmarshalJSON accepts anything: what is not a number is not known, rather than 0.
func (e *episodesLeft) UnmarshalJSON(data []byte) error {
	count, err := strconv.Atoi(strings.Trim(string(data), `"`))
	*e = episodesLeft{}
	if err == nil {
		*e = episodesLeft{count: count, isKnown: true}
	}
	return nil
}

// isFinishedShow reports whether the member has seen all of a show that will have
// no new season.
func isFinishedShow(status looseText, left episodesLeft) bool {
	return isOver(status) && left.isKnown && left.count == 0
}
