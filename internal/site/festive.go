package site

import (
	"slices"
	"time"
)

// Season is one festive look. Its drawing is in web/src/festive.ts, under the same ID.
type Season struct {
	ID string `json:"id"`
	// The first and last day it is shown when the look follows the date, as
	// month and day. A season may run over the end of the year.
	From string `json:"from"`
	To   string `json:"to"`
}

// ByDate is the choice that follows the calendar of the computer HiveOps runs on.
const ByDate = "auto"

// Seasons holds every festive look. Where two overlap, the first one is shown.
var Seasons = []Season{
	{"christmas", "12-01", "12-26"},
	{"newyear", "12-30", "01-02"},
	{"valentines", "02-10", "02-14"},
	{"winter", "12-27", "02-29"},
	{"spring", "03-20", "04-30"},
	{"halloween", "10-17", "11-01"},
}

func festiveKnown(choice string) bool {
	return choice == "" || choice == ByDate || slices.ContainsFunc(Seasons, func(s Season) bool { return s.ID == choice })
}

func (s Season) on(day string) bool {
	if s.From <= s.To {
		return s.From <= day && day <= s.To
	}
	return day >= s.From || day <= s.To
}

// FestiveNow is the look to show at that moment, or empty for none.
func (v Settings) FestiveNow(now time.Time) string {
	if v.Festive != ByDate {
		return v.Festive
	}
	day := now.Format("01-02")
	for _, s := range Seasons {
		if s.on(day) {
			return s.ID
		}
	}
	return ""
}
