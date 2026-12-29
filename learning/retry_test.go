package learning

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// retryNow makes delayed batches due without changing their attempt counts.
func retryNow(t *testing.T, dir string) {
	t.Helper()
	if err := (Store{Dir: dir}).Transaction(func(r *Registry) error {
		for i := range r.Sessions {
			for j := range r.Sessions[i].Retries {
				r.Sessions[i].Retries[j].NextAttempt = time.Now().UTC().Format(time.RFC3339Nano)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestFailedBatchBacksOffThenIsSetAside(t *testing.T) {
	c, response := workerFixture(t, "pi", "automatic")
	source := filepath.Join(c.Learning.Sources.Pi, "pi.jsonl")
	calls := filepath.Join(filepath.Dir(c.Learning.Executable), "calls")
	injectHarness(t, c.Learning.Executable, "echo x >> '"+calls+"'")
	count := func() int { b, _ := os.ReadFile(calls); return strings.Count(string(b), "x") }
	if err := os.WriteFile(response, []byte("not JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	for i, hours := range []int{1, 2, 4, 8, 12, 12} {
		start := time.Now()
		if _, err := RunOnce(context.Background(), c); err == nil || count() != i+1 {
			t.Fatalf("attempt %d: calls=%d err=%v", i+1, count(), err)
		}
		if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error {
			next, err := time.Parse(time.RFC3339Nano, r.Sessions[0].Retries[0].NextAttempt)
			if wait := next.Sub(start).Round(time.Hour); err != nil || wait != time.Duration(hours)*time.Hour {
				t.Fatalf("attempt %d waits %v, want %dh (%v)", i+1, wait, hours, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if i < 5 {
			if s, err := RunOnce(context.Background(), c); err != nil || s.TurnsWaiting != 1 || count() != i+1 {
				t.Fatalf("retried before its delay: calls=%d %+v %v", count(), s, err)
			}
		}
		retryNow(t, c.Learning.StateDir)
	}
	// A set-aside batch is reported without a model call and does not block new turns.
	setResponse(t, response, Result{Summary: "No reusable lesson.", Changes: []Change{}})
	timedPi(t, source, "p", "2000-01-01T00:00:00Z", "2000-01-02T00:00:00Z")
	s, err := RunOnce(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "sessions retry") || s.TurnsSetAside != 1 || s.TurnsCompleted != 1 || count() != 7 {
		t.Fatalf("calls=%d %+v %v", count(), s, err)
	}
	if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error { return r.Retry("pi/p") }); err != nil {
		t.Fatal(err)
	}
	if s, err = RunOnce(context.Background(), c); err != nil || s.Status != "completed" || s.TurnsSetAside != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	assertReviewed(t, c, 2)
}
