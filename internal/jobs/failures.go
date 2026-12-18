package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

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
	switch event.Kind {
	case river.EventKindJobFailed:
		return job.State == rivertype.JobStateDiscarded
	case river.EventKindJobCancelled:
		// Manual cancellations and attempts superseded by a new job are quiet.
		var meta struct {
			PermanentAttempt int `json:"rsspod_permanent_attempt"`
		}
		return job.State == rivertype.JobStateCancelled && job.Attempt > 0 &&
			json.Unmarshal(job.Metadata, &meta) == nil && meta.PermanentAttempt == job.Attempt
	}
	return false
}
