package jobs

import (
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

func TestCancellationAppliesOnlyToCurrentAttempt(t *testing.T) {
	cancelAt := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		kind  river.EventKind
		state rivertype.JobState
	}{
		{river.EventKindJobFailed, rivertype.JobStateDiscarded},
		{river.EventKindJobCancelled, rivertype.JobStateCancelled},
	} {
		event := &river.Event{Kind: test.kind, Job: &rivertype.JobRow{
			State: test.state, Attempt: 2, Errors: []rivertype.AttemptError{{Attempt: 2, Error: "failed"}},
			Metadata: []byte(`{"rsspod_permanent_attempt":2,"cancel_attempted_at":"2026-01-01T01:00:00Z"}`),
		}}
		for _, offset := range []time.Duration{-time.Second, 0, time.Second} {
			start := cancelAt.Add(offset)
			event.Job.AttemptedAt = &start
			if got := IsTerminalFailure(event); got != (offset > 0) {
				t.Errorf("state=%s start offset=%s, IsTerminalFailure() = %v", test.state, offset, got)
			}
		}
	}
}

func TestPermanentFailureRequiresCurrentWorkerError(t *testing.T) {
	remote := river.ErrJobCancelledRemotely.Error()
	for _, test := range []struct {
		name   string
		errors []rivertype.AttemptError
		want   bool
	}{
		{"missing", nil, false},
		{"previous attempt", []rivertype.AttemptError{{Attempt: 1, Error: "permanent"}}, false},
		{"late cancellation", []rivertype.AttemptError{{Attempt: 2, Error: remote}}, false},
		{"retried after cancellation", []rivertype.AttemptError{{Attempt: 1, Error: remote}, {Attempt: 2, Error: "permanent"}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := &river.Event{Kind: river.EventKindJobCancelled, Job: &rivertype.JobRow{
				State: rivertype.JobStateCancelled, Attempt: 2, Errors: test.errors,
				Metadata: []byte(`{"rsspod_permanent_attempt":2}`),
			}}
			if got := IsTerminalFailure(event); got != test.want {
				t.Fatalf("IsTerminalFailure() = %v, want %v", got, test.want)
			}
		})
	}
}
