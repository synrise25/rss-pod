package jobs

import (
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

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
