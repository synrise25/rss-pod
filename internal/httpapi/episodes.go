package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/synrise25/rss-pod/internal/jobs"
)

type episode struct {
	Screening            json.RawMessage `json:"screening,omitempty"`
	ID                   uuid.UUID       `json:"id"`
	SourceID             string          `json:"source_id"`
	FeedItemID           int64           `json:"feed_item_id"`
	Title                string          `json:"title"`
	Status               string          `json:"status"`
	LLMService           string          `json:"llm_service,omitempty"`
	AudioURL             string          `json:"audio_url,omitempty"`
	AudioByteSize        int64           `json:"audio_byte_size,omitempty"`
	AudioDurationSeconds int64           `json:"audio_duration_seconds,omitempty"`
	Error                string          `json:"error,omitempty"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
	PublishedAt          *time.Time      `json:"published_at,omitempty"`
}

// Management responses include editorial decisions. The public player uses
// its own query and response type with only playback fields.
const selectEpisode = `
	SELECT id, source_id, feed_item_id, title, status, llm_service,
	       audio_url, audio_byte_size, audio_duration_seconds, error, created_at, updated_at, published_at,
	       COALESCE((
	           SELECT jsonb_build_object(
	               'decision', sc.decision, 'reason', sc.reason, 'llm_service', sc.llm_service,
	               'model', sc.model, 'created_at', sc.created_at, 'backend', sc.backend,
	               'service', sc.service, 'skip_probability', sc.skip_probability
	           )
	           FROM episode_screenings sc WHERE sc.episode_id = episodes.id
	       ), 'null'::jsonb) AS screening
	FROM episodes
`

func (s *Server) listEpisodes(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimit(w, r.URL.Query().Get("limit"), 50, 200)
	if !ok {
		return
	}
	sourceID := r.URL.Query().Get("source_id")
	status := r.URL.Query().Get("status")
	since, ok := parseOptionalRFC3339(w, r.URL.Query().Get("since"), "since")
	if !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), selectEpisode+`
		WHERE ($1 = '' OR source_id = $1)
		  AND ($2 = '' OR status = $2)
		  AND ($3::timestamptz IS NULL OR created_at >= $3)
		ORDER BY created_at DESC LIMIT $4
	`, sourceID, status, since, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	episodes, err := pgx.CollectRows(rows, pgx.RowToStructByName[episode])
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"episodes": episodes})
}

func (s *Server) getEpisode(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("episodeID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid episode ID")
		return
	}
	rows, err := s.pool.Query(r.Context(), selectEpisode+" WHERE id = $1", id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	value, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[episode])
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "episode not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var profileID, rate, volume, pitch string
	err = s.pool.QueryRow(r.Context(), `
		SELECT profile_id, rate, volume, pitch
		FROM episode_dialogues WHERE episode_id = $1
	`, id).Scan(&profileID, &rate, &volume, &pitch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dialogue := map[string]any{
		"profile_id": profileID, "rate": rate, "volume": volume, "pitch": pitch,
	}
	speakerRows, err := s.pool.Query(r.Context(), `
		SELECT position, speaker_id AS id, name, role, tts_service, voice
		FROM episode_speakers WHERE episode_id = $1 ORDER BY position
	`, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	speakers, err := pgx.CollectRows(speakerRows, pgx.RowToMap)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	turnRows, err := s.pool.Query(r.Context(), `
		SELECT position, speaker_id, text FROM script_turns WHERE episode_id = $1 ORDER BY position
	`, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	turns, err := pgx.CollectRows(turnRows, pgx.RowToMap)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"episode": value, "dialogue": dialogue, "speakers": speakers, "turns": turns,
	})
}

func (s *Server) retryEpisode(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("episodeID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid episode ID")
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback(r.Context())

	resumed, err := jobs.ResumeEpisode(r.Context(), tx, s.river, id.String(), s.config)
	if errors.Is(err, jobs.ErrEpisodeNotFound) {
		writeError(w, http.StatusNotFound, "episode not found")
		return
	}
	if errors.Is(err, jobs.ErrEpisodeNotRetryable) {
		writeError(w, http.StatusConflict, "only incomplete episodes without active jobs can be retried")
		return
	}
	if errors.Is(err, jobs.ErrEpisodeJobActive) {
		writeError(w, http.StatusConflict, jobs.ErrEpisodeJobActive.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"episode_id": id,
		"job_id":     resumed.JobID,
		"job_kind":   resumed.JobKind,
		"status":     "queued",
	})
}
