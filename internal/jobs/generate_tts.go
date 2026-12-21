package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/edgetts"
	"github.com/synrise25/rss-pod/internal/storage"
	"github.com/synrise25/rss-pod/internal/tts"
)

type GenerateTTSWorker struct {
	river.WorkerDefaults[GenerateTTSArgs]
	Pool    *pgxpool.Pool
	Config  *config.Config
	Storage *storage.Client
	River   *river.Client[pgx.Tx]
}

var errArtifactPublicationUnknown = errors.New("artifact publication outcome is unknown")

type scriptTurn struct {
	Position   int
	SpeakerID  string
	TTSService string
	Voice      string
	Talker     string
	Text       string
}

func (w *GenerateTTSWorker) Work(ctx context.Context, job *river.Job[GenerateTTSArgs]) error {
	return runEpisodeAttempt(ctx, w.Pool, job.Args.EpisodeID, job.JobRow, generatingTTS, w.generate)
}

func (w *GenerateTTSWorker) generate(ctx context.Context, episodeID string, jobID int64) error {
	dialogue, err := w.loadDialogue(ctx, episodeID)
	if err != nil {
		return err
	}
	turns, err := w.loadTurns(ctx, episodeID)
	if err != nil {
		return err
	}
	existing, err := w.loadExistingSegments(ctx, episodeID)
	if err != nil {
		return err
	}
	if turns[0].Talker != "" {
		err = w.generateMultiTalker(ctx, episodeID, jobID, turns, existing)
	} else {
		err = w.generateSingleTalker(ctx, episodeID, jobID, dialogue, turns, existing)
	}
	if err != nil {
		return err
	}

	tx, err := w.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin TTS completion transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockEpisodeAttempt(ctx, tx, episodeID, jobID); err != nil {
		return err
	}
	inserted, err := w.River.InsertTx(ctx, tx, ComposeEpisodeArgs{EpisodeID: episodeID}, nil)
	if err != nil {
		return fmt.Errorf("enqueue episode composition: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE episodes
		SET status = 'composing', error = '', active_job_id = $3, updated_at = now()
		WHERE id = $1 AND active_job_id = $2
	`, episodeID, jobID, inserted.Job.ID)
	if err != nil {
		return fmt.Errorf("mark episode composing: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errEpisodeAttemptSuperseded
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit TTS completion: %w", err)
	}
	return nil
}

func (w *GenerateTTSWorker) generateSingleTalker(ctx context.Context, episodeID string, jobID int64, dialogue config.DialogueProfile, turns []scriptTurn, existing map[int]bool) error {
	for _, turn := range turns {
		if turn.Talker != "" {
			return permanent("episode mixes MultiTalker and single-talker voices")
		}
		if existing[turn.Position] {
			continue
		}
		service, ok := w.Config.Services.TTS[turn.TTSService]
		if !ok {
			return permanent("episode speaker %s references unknown TTS service %q", turn.SpeakerID, turn.TTSService)
		}
		audio, err := synthesizeTurn(ctx, turn.TTSService, service, dialogue, turn.Voice, turn.Text)
		if err != nil {
			return err
		}
		key := audioSegmentObjectKey(episodeID, jobID, turn.Position)
		if err := w.Storage.PutPrivate(ctx, key, "audio/mpeg", audio); err != nil {
			return err
		}
		if err := storeAudioSegment(ctx, w.Pool, episodeID, jobID, turn.Position, turn.TTSService, key, len(audio)); err != nil {
			return deleteRejectedPrivateObject(ctx, w.Storage, key, fmt.Errorf("store audio segment: %w", err))
		}
	}
	return nil
}

func (w *GenerateTTSWorker) generateMultiTalker(ctx context.Context, episodeID string, jobID int64, turns []scriptTurn, existing map[int]bool) error {
	const position = 0
	serviceName := turns[0].TTSService
	voiceName := turns[0].Voice
	azureTurns := make([]tts.MultiTalkerTurn, len(turns))
	for i, turn := range turns {
		if turn.Talker == "" {
			return permanent("episode mixes MultiTalker and single-talker voices")
		}
		if turn.TTSService != serviceName || !strings.EqualFold(turn.Voice, voiceName) {
			return permanent("episode MultiTalker turns must use the same TTS service and voice model")
		}
		azureTurns[i] = tts.MultiTalkerTurn{Speaker: turn.Talker, Text: turn.Text}
	}
	if serviceName != config.AzureTTSServiceName {
		return permanent("MultiTalker voice requires the Azure TTS service")
	}
	if existing[position] {
		return nil
	}
	service, ok := w.Config.Services.TTS[serviceName]
	if !ok {
		return permanent("episode references unknown TTS service %q", serviceName)
	}
	audio, err := tts.SynthesizeAzureMultiTalker(ctx, service, voiceName, azureTurns)
	if err != nil {
		return classifyAzureError(err)
	}
	key := audioSegmentObjectKey(episodeID, jobID, position)
	if err := w.Storage.PutPrivate(ctx, key, "audio/mpeg", audio); err != nil {
		return err
	}
	if err := storeAudioSegment(ctx, w.Pool, episodeID, jobID, position, serviceName, key, len(audio)); err != nil {
		return deleteRejectedPrivateObject(ctx, w.Storage, key, fmt.Errorf("store MultiTalker audio segment: %w", err))
	}
	return nil
}

func audioSegmentObjectKey(episodeID string, jobID int64, position int) string {
	return fmt.Sprintf("episodes/%s/jobs/%d/segments/%04d.mp3", episodeID, jobID, position)
}

func storeAudioSegment(
	ctx context.Context,
	pool *pgxpool.Pool,
	episodeID string,
	jobID int64,
	position int,
	serviceName string,
	key string,
	byteSize int,
) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockEpisodeAttempt(ctx, tx, episodeID, jobID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audio_segments (episode_id, position, tts_service, object_key, byte_size)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (episode_id, position) DO UPDATE SET
		    tts_service = EXCLUDED.tts_service,
		    object_key = EXCLUDED.object_key,
		    byte_size = EXCLUDED.byte_size,
		    created_at = now()
	`, episodeID, position, serviceName, key, byteSize); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		verifyCtx, cancel := finalizeContext(ctx)
		defer cancel()
		var published bool
		verifyErr := pool.QueryRow(verifyCtx, `
			SELECT EXISTS (
				SELECT 1 FROM audio_segments
				WHERE episode_id = $1 AND position = $2 AND object_key = $3
			)
		`, episodeID, position, key).Scan(&published)
		if verifyErr == nil && published {
			return nil
		}
		if verifyErr != nil {
			return errors.Join(err, fmt.Errorf("%w: verify audio segment publication: %v", errArtifactPublicationUnknown, verifyErr))
		}
		return err
	}
	return nil
}

func deleteRejectedPrivateObject(ctx context.Context, client *storage.Client, key string, publicationErr error) error {
	if errors.Is(publicationErr, errArtifactPublicationUnknown) {
		return publicationErr
	}
	cleanupCtx, cancel := finalizeContext(ctx)
	defer cancel()
	if err := client.DeletePrivate(cleanupCtx, key); err != nil {
		return errors.Join(publicationErr, fmt.Errorf("delete rejected private object: %w", err))
	}
	return publicationErr
}

func (w *GenerateTTSWorker) loadDialogue(ctx context.Context, episodeID string) (config.DialogueProfile, error) {
	var dialogue config.DialogueProfile
	err := w.Pool.QueryRow(ctx, `
		SELECT rate, volume, pitch
		FROM episode_dialogues WHERE episode_id = $1
	`, episodeID).Scan(&dialogue.Rate, &dialogue.Volume, &dialogue.Pitch)
	if errors.Is(err, pgx.ErrNoRows) {
		return config.DialogueProfile{}, permanent("episode has no dialogue snapshot")
	}
	if err != nil {
		return config.DialogueProfile{}, fmt.Errorf("load episode dialogue: %w", err)
	}
	return dialogue, nil
}

func (w *GenerateTTSWorker) loadTurns(ctx context.Context, episodeID string) ([]scriptTurn, error) {
	rows, err := w.Pool.Query(ctx, `
		SELECT turn.position, turn.speaker_id, speaker.tts_service, speaker.voice, turn.text
		FROM script_turns AS turn
		JOIN episode_speakers AS speaker
		  ON speaker.episode_id = turn.episode_id AND speaker.speaker_id = turn.speaker_id
		WHERE turn.episode_id = $1
		ORDER BY turn.position
	`, episodeID)
	if err != nil {
		return nil, fmt.Errorf("query script turns: %w", err)
	}
	defer rows.Close()
	var turns []scriptTurn
	for rows.Next() {
		var turn scriptTurn
		if err := rows.Scan(&turn.Position, &turn.SpeakerID, &turn.TTSService, &turn.Voice, &turn.Text); err != nil {
			return nil, err
		}
		voice, err := config.ParseSpeakerVoice(turn.TTSService + ":" + turn.Voice)
		if err != nil {
			return nil, permanent("episode speaker %s has invalid voice: %w", turn.SpeakerID, err)
		}
		turn.Voice = voice.Voice
		turn.Talker = voice.Talker
		turns = append(turns, turn)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(turns) == 0 {
		return nil, permanent("episode has no script turns")
	}
	return turns, nil
}

func (w *GenerateTTSWorker) loadExistingSegments(ctx context.Context, episodeID string) (map[int]bool, error) {
	rows, err := w.Pool.Query(ctx, `SELECT position FROM audio_segments WHERE episode_id = $1`, episodeID)
	if err != nil {
		return nil, err
	}
	result := make(map[int]bool)
	var position int
	_, err = pgx.ForEachRow(rows, []any{&position}, func() error {
		result[position] = true
		return nil
	})
	return result, err
}

func synthesizeTurn(ctx context.Context, serviceName string, service config.TTSService, dialogue config.DialogueProfile, voice, text string) ([]byte, error) {
	switch serviceName {
	case config.EdgeTTSServiceName:
		audio, err := tts.SynthesizeEdge(ctx, service, dialogue, voice, text)
		if errors.Is(err, edgetts.ErrInvalidConfig) {
			return nil, permanent("%w", err)
		}
		return audio, err
	case config.AzureTTSServiceName:
		audio, err := tts.SynthesizeAzure(ctx, service, voice, text)
		if err == nil {
			return audio, nil
		}
		return nil, classifyAzureError(err)
	default:
		return nil, permanent("unsupported TTS service %q", serviceName)
	}
}

func classifyAzureError(err error) error {
	if responseErr, ok := errors.AsType[*tts.ResponseError](err); ok && !responseErr.Retryable() {
		return permanent("Azure TTS request rejected: %w", err)
	}
	return fmt.Errorf("Azure TTS: %w", err)
}
