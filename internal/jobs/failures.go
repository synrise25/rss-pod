package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// MarkPermanentFailure runs before River turns a typed error into text. A job
// can be manually retried, so the marker is specific to this attempt.
func MarkPermanentFailure(ctx context.Context, job *rivertype.JobRow, err error) error {
	var permanentErr *permanentError
	var cancelled *river.JobCancelError
	if errors.As(err, &cancelled) && errors.As(err, &permanentErr) && !errors.Is(context.Cause(ctx), river.ErrJobCancelledRemotely) {
		if setErr := river.MetadataSet(ctx, "rsspod_permanent_attempt", job.Attempt); setErr != nil {
			slog.Warn("could not mark permanent job failure", "job_id", job.ID)
		}
	}
	return err
}

func IsTerminalFailure(event *river.Event) bool {
	if event == nil || event.Job == nil {
		return false
	}
	job := event.Job
	discarded := event.Kind == river.EventKindJobFailed && job.State == rivertype.JobStateDiscarded
	cancelled := event.Kind == river.EventKindJobCancelled && job.State == rivertype.JobStateCancelled
	if !discarded && !cancelled {
		return false
	}
	// A cancellation can reach the database after the worker's last check.
	// River keeps that timestamp across retries, so compare it to this attempt.
	var meta struct {
		CancelAttemptedAt time.Time `json:"cancel_attempted_at"`
		PermanentAttempt  int       `json:"rsspod_permanent_attempt"`
	}
	if err := json.Unmarshal(job.Metadata, &meta); err != nil {
		return discarded
	}
	if job.AttemptedAt != nil && !meta.CancelAttemptedAt.IsZero() && !meta.CancelAttemptedAt.Before(*job.AttemptedAt) {
		return false
	}
	if discarded {
		return true
	}
	// River can also replace the worker error after the work-end hook.
	if job.Attempt <= 0 || meta.PermanentAttempt != job.Attempt || len(job.Errors) == 0 {
		return false
	}
	last := job.Errors[len(job.Errors)-1]
	return last.Attempt == job.Attempt && last.Error != river.ErrJobCancelledRemotely.Error()
}
