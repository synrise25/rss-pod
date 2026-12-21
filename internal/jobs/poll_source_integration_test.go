package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/synrise25/rss-pod/internal/config"
)

func TestPollSourceRecordsInterruptedAttemptIntegration(t *testing.T) {
	pool := jobsTestPool(t)
	for _, tc := range []struct {
		name    string
		cause   error
		attempt int
		want    string
	}{
		{"shutdown", context.Canceled, 1, "retrying"},
		{"last attempt", context.DeadlineExceeded, 5, "failed"},
		{"remote cancellation", river.ErrJobCancelledRemotely, 1, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				cancel(tc.cause)
				http.Error(w, "interrupted", http.StatusServiceUnavailable)
			}))
			defer feed.Close()
			args := PollSourceArgs{SourceID: "test", RunID: uuid.NewString()}
			if _, err := pool.Exec(ctx, "INSERT INTO source_runs (id, source_id, status) VALUES ($1, $2, 'queued')", args.RunID, args.SourceID); err != nil {
				t.Fatal(err)
			}
			worker := PollSourceWorker{Pool: pool, Config: &config.Config{Sources: []config.SourceConfig{
				{ID: args.SourceID, Enabled: true, Feed: config.FeedConfig{URL: feed.URL}},
			}}}
			err := worker.Work(ctx, &river.Job[PollSourceArgs]{
				JobRow: &rivertype.JobRow{Attempt: tc.attempt, MaxAttempts: 5}, Args: args,
			})
			if err == nil {
				t.Fatal("expected interrupted poll to fail")
			}
			var status, message string
			var completed bool
			if err := pool.QueryRow(t.Context(), "SELECT status, error, completed_at IS NOT NULL FROM source_runs WHERE id=$1", args.RunID).Scan(&status, &message, &completed); err != nil {
				t.Fatal(err)
			}
			if status != tc.want || message == "" || completed != (tc.want == "failed") {
				t.Fatalf("status=%s error=%q completed=%t, want %s with error", status, message, completed, tc.want)
			}
		})
	}
}
