package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/edgetts"
)

func TestFinalizeContextSurvivesParentCancellation(t *testing.T) {
	type contextKey struct{}
	parent, cancelParent := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "episode"))
	cancelParent()

	ctx, cancel := finalizeContext(parent)
	defer cancel()
	if err := ctx.Err(); err != nil {
		t.Fatalf("cleanup context inherited cancellation: %v", err)
	}
	if got := ctx.Value(contextKey{}); got != "episode" {
		t.Fatalf("cleanup context value = %v, want episode", got)
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("cleanup context has no deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= 0 || remaining > finalizeTimeout {
		t.Fatalf("cleanup context remaining timeout = %s", remaining)
	}
}

func TestFailureStatus(t *testing.T) {
	t.Parallel()

	remoteCancelCtx, cancelRemote := context.WithCancelCause(context.Background())
	cancelRemote(river.ErrJobCancelledRemotely)

	for _, test := range []struct {
		name        string
		ctx         context.Context
		permanent   bool
		attempt     int
		maxAttempts int
		want        string
	}{
		{name: "retryable", ctx: context.Background(), attempt: 1, maxAttempts: 5, want: "retrying"},
		{name: "attempts exhausted", ctx: context.Background(), attempt: 5, maxAttempts: 5, want: "failed"},
		{name: "permanent", ctx: context.Background(), permanent: true, attempt: 1, maxAttempts: 5, want: "failed"},
		{name: "remotely cancelled", ctx: remoteCancelCtx, attempt: 1, maxAttempts: 5, want: "failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := failureStatus(test.ctx, test.permanent, test.attempt, test.maxAttempts); got != test.want {
				t.Fatalf("failureStatus() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestGeneratedObjectKeysAreScopedToJob(t *testing.T) {
	const (
		episodeID = "episode-id"
		sourceID  = "source-id"
	)
	if first, second := audioSegmentObjectKey(episodeID, 10, 2), audioSegmentObjectKey(episodeID, 11, 2); first == second {
		t.Fatalf("audio segment keys collide across jobs: %q", first)
	}
	if first, second := episodeMediaObjectKey(sourceID, episodeID, 10), episodeMediaObjectKey(sourceID, episodeID, 11); first == second {
		t.Fatalf("episode media keys collide across jobs: %q", first)
	}
}

func TestEdgeSynthesisFailureClassification(t *testing.T) {
	service := config.TTSService{ConnectTimeout: "1s", ReceiveTimeout: "1s"}
	dialogue := config.DialogueProfile{Rate: "+0%", Volume: "+0%", Pitch: "+0Hz"}
	var permanentErr *permanentError
	// Empty input fails before opening a socket, but still exercises the stream error path.
	_, err := synthesizeTurn(t.Context(), "edge", service, dialogue, "voice", "")
	if !errors.Is(err, edgetts.ErrNoAudioReceived) || errors.As(err, &permanentErr) {
		t.Fatalf("expected retryable stream failure, got %v", err)
	}
	for _, invalid := range []config.TTSService{{}, {ConnectTimeout: "1s"}, service} {
		_, err := synthesizeTurn(t.Context(), "edge", invalid, dialogue, "", "text")
		if !errors.Is(err, edgetts.ErrInvalidConfig) || !errors.As(err, &permanentErr) {
			t.Fatalf("expected permanent configuration failure, got %v", err)
		}
	}
}

func TestGenerateTTSUsesFiveRiverAttempts(t *testing.T) {
	if got := (GenerateTTSArgs{}).InsertOpts().MaxAttempts; got != 5 {
		t.Fatalf("GenerateTTS River max attempts = %d, want 5", got)
	}
}

func TestCleanupDataJob(t *testing.T) {
	args := CleanupDataArgs{}
	if got := args.Kind(); got != "cleanup_data" {
		t.Fatalf("CleanupDataArgs.Kind() = %q", got)
	}
	opts := args.InsertOpts()
	if opts.Queue != "source" || opts.MaxAttempts != 5 {
		t.Fatalf("CleanupDataArgs.InsertOpts() = %#v", opts)
	}

	now := time.Date(2026, time.August, 26, 12, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	want := time.Date(2026, time.August, 16, 4, 0, 0, 0, time.UTC)
	if got := cleanupCutoff(now); !got.Equal(want) {
		t.Fatalf("cleanupCutoff() = %s, want %s", got, want)
	}
}
