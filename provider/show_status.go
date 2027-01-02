package provider

import (
	"slices"
	"strconv"
	"strings"
)

// finalStatuses are those of a show that will have no new season. Cancelled shows
// have this one too. BetaSeries does not document its statuses, so any other counts
// as not final.
var finalStatuses = []looseText{"Ended"}

func isOver(status looseText) bool { return slices.Contains(finalStatuses, status) }

// maybeInt is a number, if BetaSeries gives one.
type maybeInt struct {
	value   int
	isKnown bool
}

// UnmarshalJSON accepts anything: what is not a number is not known, rather than 0.
func (e *maybeInt) UnmarshalJSON(data []byte) error {
	value, err := strconv.Atoi(strings.Trim(string(data), `"`))
	*e = maybeInt{}
	if err == nil {
		*e = maybeInt{value: value, isKnown: true}
	}
	return nil
}

// isFinishedShow reports whether the member has seen all of a show that will have
// no new season. The count of those left ignores specials.
func isFinishedShow(status looseText, left maybeInt) bool {
	return isOver(status) && left.isKnown && left.value == 0
}
