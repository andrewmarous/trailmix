package learning

import (
	"fmt"
	"slices"
	"time"
)

const (
	batchMaxRetries = 5
	batchMaxDelay   = 12 * time.Hour
	// Hourly jobs start batches at slightly different times. Without slack, a
	// batch due seconds after a job starts would wait for the next one.
	batchRetrySlack = 10 * time.Minute
)

// BatchRetry tracks a review batch that has started but not completed. Counting
// starts instead of failures also covers crashes and timeouts.
type BatchRetry struct {
	FromTurn    int    `json:"from_turn"`
	ThroughTurn int    `json:"through_turn"`
	Attempts    int    `json:"attempts"`
	NextAttempt string `json:"next_attempt"`
}

func (b BatchRetry) setAside() bool { return b.Attempts > batchMaxRetries }

// recordAttempt schedules the next try after 1, 2, 4, 8, then 12 hours. The first
// turn identifies a batch, because new turns can extend its end between tries.
func (s *Session) recordAttempt(item Range, now time.Time) {
	i := slices.IndexFunc(s.Retries, func(b BatchRetry) bool { return b.FromTurn == item.FromTurn })
	if i < 0 {
		s.Retries = append(s.Retries, BatchRetry{FromTurn: item.FromTurn})
		i = len(s.Retries) - 1
	}
	b := &s.Retries[i]
	b.ThroughTurn = item.ThroughTurn
	b.Attempts++
	delay := min(time.Hour<<min(b.Attempts-1, 4), batchMaxDelay)
	b.NextAttempt = now.Add(delay).UTC().Format(time.RFC3339Nano)
}

// held reports whether a turn must wait for a later job, and whether its batch
// has used all retries. Other turns in the session stay eligible.
func (s *Session) held(turn int, now time.Time) (waiting, setAside bool) {
	for _, b := range s.Retries {
		if turn < b.FromTurn || turn > b.ThroughTurn {
			continue
		}
		if b.setAside() {
			return false, true
		}
		next, err := time.Parse(time.RFC3339Nano, b.NextAttempt)
		waiting = waiting || (err == nil && now.Add(batchRetrySlack).Before(next))
	}
	return waiting, false
}

// Retry makes waiting and set-aside turns eligible for the next job.
func (r *Registry) Retry(id string) error {
	s := r.session(id)
	if s == nil {
		return fmt.Errorf("unknown session %q", id)
	}
	s.Retries = nil
	return nil
}
