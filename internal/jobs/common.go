package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type permanentError struct{ err error }

const finalizeTimeout = 5 * time.Second

var errEpisodeAttemptSuperseded = errors.New("episode attempt was superseded by a newer job")

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func permanent(format string, args ...any) error {
	return &permanentError{err: fmt.Errorf(format, args...)}
}

type episodeStatus string

const (
	resolvingContent episodeStatus = "resolving_content"
	screeningContent episodeStatus = "screening_content"
	generatingScript episodeStatus = "generating_script"
	generatingTTS    episodeStatus = "generating_tts"
	composing        episodeStatus = "composing"
)

// Each stage claims the episode before doing work. The stage itself commits
// its artifacts and hands ownership to the next job in one transaction.
func runEpisodeAttempt(
	ctx context.Context, pool *pgxpool.Pool, episodeID string, job *rivertype.JobRow,
	status episodeStatus, work func(context.Context, string, int64) error,
) error {
	tag, err := pool.Exec(ctx, `
		UPDATE episodes
		SET status = $3, error = '', active_job_id = $2, updated_at = now()
		WHERE id = $1 AND (active_job_id IS NULL OR active_job_id = $2)
	`, episodeID, job.ID, status)
	switch {
	case err != nil:
		err = fmt.Errorf("start episode stage %s: %w", status, err)
	case tag.RowsAffected() == 0:
		err = errEpisodeAttemptSuperseded
	default:
		err = work(ctx, episodeID, job.ID)
	}
	if err == nil {
		return nil
	}
	return failEpisodeAttempt(ctx, pool, episodeID, job, err)
}

func failEpisodeAttempt(ctx context.Context, pool *pgxpool.Pool, episodeID string, job *rivertype.JobRow, workErr error) error {
	if errors.Is(workErr, errEpisodeAttemptSuperseded) {
		return river.JobCancel(workErr)
	}
	_, isPermanent := errors.AsType[*permanentError](workErr)
	status := failureStatus(ctx, isPermanent, job.Attempt, job.MaxAttempts)
	updateCtx, cancel := finalizeContext(ctx)
	defer cancel()
	if _, err := pool.Exec(updateCtx, `
		UPDATE episodes
		SET status = $3, error = $4, active_job_id = $2, updated_at = now()
		WHERE id = $1 AND (active_job_id IS NULL OR active_job_id = $2)
	`, episodeID, job.ID, status, workErr.Error()); err != nil {
		return fmt.Errorf("%w; update episode failure: %w", workErr, err)
	}
	if isPermanent {
		return river.JobCancel(workErr)
	}
	return workErr
}

func lockEpisodeAttempt(ctx context.Context, tx pgx.Tx, episodeID string, jobID int64) error {
	tag, err := tx.Exec(ctx, "SELECT 1 FROM episodes WHERE id = $1 AND active_job_id = $2 FOR UPDATE", episodeID, jobID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errEpisodeAttemptSuperseded
	}
	return nil
}

func failureStatus(ctx context.Context, isPermanent bool, attempt, maxAttempts int) string {
	// River does not retry a remotely cancelled job, even with attempts left.
	if isPermanent || attempt >= maxAttempts || errors.Is(context.Cause(ctx), river.ErrJobCancelledRemotely) {
		return "failed"
	}
	return "retrying"
}

// Bound final writes and publication checks even if the worker was cancelled.
func finalizeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), finalizeTimeout)
}

type ResolveContentArgs struct {
	EpisodeID string `json:"episode_id" river:"unique"`
}

func (ResolveContentArgs) Kind() string { return "resolve_content" }
func (ResolveContentArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: "content", MaxAttempts: 5}
}

type GenerateScriptArgs struct {
	EpisodeID string `json:"episode_id" river:"unique"`
}

func (GenerateScriptArgs) Kind() string { return "generate_script" }
func (GenerateScriptArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: "llm", MaxAttempts: 4}
}

type GenerateTTSArgs struct {
	EpisodeID string `json:"episode_id" river:"unique"`
}

func (GenerateTTSArgs) Kind() string { return "generate_tts" }
func (GenerateTTSArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: "tts", MaxAttempts: 5}
}

type ComposeEpisodeArgs struct {
	EpisodeID string `json:"episode_id" river:"unique"`
}

func (ComposeEpisodeArgs) Kind() string { return "compose_episode" }
func (ComposeEpisodeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: "media", MaxAttempts: 5}
}

type ScreenContentArgs struct {
	EpisodeID string `json:"episode_id" river:"unique"`
}

func (ScreenContentArgs) Kind() string { return "screen_content" }
func (ScreenContentArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: "llm", MaxAttempts: 4}
}
