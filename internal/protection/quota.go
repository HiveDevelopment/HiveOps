package protection

import "time"

// xDefcon's author offers it free without a key up to 150 requests an hour for each
// requesting address. The quota starts empty and never sends more than
// lookupBurst + lookupHourly in any hour, so restarts cannot exceed the limit either.
const (
	lookupBurst  = 30
	lookupHourly = 110
	lookupPause  = time.Hour // after the service says there were too many requests
)

type quota struct {
	tokens float64
	at     time.Time // when tokens was last brought up to date
	paused time.Time
}

func (q *quota) take(now time.Time) bool {
	if earned := now.Sub(q.at).Hours() * lookupHourly; earned > 0 {
		q.tokens = min(lookupBurst, q.tokens+earned)
	}
	q.at = now
	if q.tokens < 1 || now.Before(q.paused) {
		return false
	}
	q.tokens--
	return true
}

func (q *quota) pause(now time.Time) { q.paused = now.Add(lookupPause) }
