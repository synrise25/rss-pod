package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/synrise25/rss-pod/internal/audioinfo"
	"github.com/synrise25/rss-pod/internal/storage"
)

type ComposeEpisodeWorker struct {
	river.WorkerDefaults[ComposeEpisodeArgs]
	Pool    *pgxpool.Pool
	Storage *storage.Client
}

func (w *ComposeEpisodeWorker) Work(ctx context.Context, job *river.Job[ComposeEpisodeArgs]) error {
	return runEpisodeAttempt(ctx, w.Pool, job.Args.EpisodeID, job.JobRow, composing, w.compose)
}

func (w *ComposeEpisodeWorker) compose(ctx context.Context, episodeID string, jobID int64) error {
	var sourceID string
	if err := w.Pool.QueryRow(ctx, `
		SELECT e.source_id
		FROM episodes e WHERE e.id = $1
	`, episodeID).Scan(&sourceID); err != nil {
		return fmt.Errorf("load episode composition input: %w", err)
	}
	rows, err := w.Pool.Query(ctx, `
		SELECT position, object_key FROM audio_segments WHERE episode_id = $1 ORDER BY position
	`, episodeID)
	if err != nil {
		return fmt.Errorf("query audio segments: %w", err)
	}
	type segment struct {
		Position  int
		ObjectKey string
	}
	segments, err := pgx.CollectRows(rows, pgx.RowToStructByName[segment])
	if err != nil {
		return fmt.Errorf("read audio segments: %w", err)
	}
	if len(segments) == 0 {
		return fmt.Errorf("episode has no audio segments")
	}

	var audio bytes.Buffer
	var audioDuration time.Duration
	for expected, segment := range segments {
		if segment.Position != expected {
			return fmt.Errorf("audio segment position gap at %d", expected)
		}
		data, err := w.Storage.GetPrivate(ctx, segment.ObjectKey)
		if err != nil {
			return err
		}
		duration, err := audioinfo.MP3Duration(data)
		if err != nil {
			return fmt.Errorf("read duration of audio segment %s: %w", segment.ObjectKey, err)
		}
		audioDuration += duration
		audio.Write(data)
	}
	durationSeconds := int64(math.Round(audioDuration.Seconds()))
	if durationSeconds < 1 {
		return fmt.Errorf("composed audio duration is invalid: %s", audioDuration)
	}
	key := episodeMediaObjectKey(sourceID, episodeID, jobID)
	if err := w.Storage.PutMedia(ctx, key, "audio/mpeg", audio.Bytes()); err != nil {
		return err
	}
	publicURL := w.Storage.PublicURL(key)
	tag, err := w.Pool.Exec(ctx, `
		UPDATE episodes
		SET status = 'published', audio_object_key = $2, audio_url = $3, audio_byte_size = $4,
		    audio_duration_seconds = $5, error = '', updated_at = now(), published_at = now()
		WHERE id = $1 AND active_job_id = $6
	`, episodeID, key, publicURL, audio.Len(), durationSeconds, jobID)
	if err != nil {
		publishErr := fmt.Errorf("publish episode: %w", err)
		verifyCtx, cancel := finalizeContext(ctx)
		defer cancel()
		var published bool
		verifyErr := w.Pool.QueryRow(verifyCtx, `
			SELECT status = 'published' AND audio_object_key = $2
			FROM episodes WHERE id = $1
		`, episodeID, key).Scan(&published)
		if verifyErr == nil && published {
			return nil
		}
		if verifyErr != nil {
			return errors.Join(publishErr, fmt.Errorf("verify episode publication: %w", verifyErr))
		}
		return w.deleteRejectedMediaObject(ctx, key, publishErr)
	}
	if tag.RowsAffected() == 0 {
		return w.deleteRejectedMediaObject(ctx, key, errEpisodeAttemptSuperseded)
	}
	return nil
}

func (w *ComposeEpisodeWorker) deleteRejectedMediaObject(ctx context.Context, key string, publicationErr error) error {
	cleanupCtx, cancel := finalizeContext(ctx)
	defer cancel()
	if err := w.Storage.DeleteMedia(cleanupCtx, key); err != nil {
		return errors.Join(publicationErr, fmt.Errorf("delete rejected media object: %w", err))
	}
	return publicationErr
}

func episodeMediaObjectKey(sourceID, episodeID string, jobID int64) string {
	return fmt.Sprintf("sources/%s/episodes/%s/jobs/%d.mp3", sourceID, episodeID, jobID)
}
