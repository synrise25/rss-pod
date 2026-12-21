package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/synrise25/rss-pod/internal/jobs"
)

func (s *Server) listSources(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sources": s.config.Sources})
}

func (s *Server) pollSource(w http.ResponseWriter, r *http.Request) {
	sourceID := r.PathValue("sourceID")
	source, ok := s.config.Source(sourceID)
	if !ok {
		writeError(w, http.StatusNotFound, "source not found")
		return
	}
	if !source.Enabled {
		writeError(w, http.StatusConflict, "source is disabled")
		return
	}
	limit, ok := parseLimit(w, r.URL.Query().Get("limit"), 0, s.config.EffectiveLimits(source).MaxFeedItemsPerRun)
	if !ok {
		return
	}
	resumeIncomplete := false
	if value := r.URL.Query().Get("resume_incomplete"); value != "" {
		if value != "true" && value != "false" {
			writeError(w, http.StatusBadRequest, "resume_incomplete must be true or false")
			return
		}
		resumeIncomplete = value == "true"
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback(r.Context())
	queued, err := jobs.EnqueuePoll(r.Context(), tx, s.river, sourceID, limit, resumeIncomplete)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": queued.RunID, "job_id": queued.JobID, "status": "queued"})
}

type sourceRun struct {
	ID            uuid.UUID  `json:"id"`
	SourceID      string     `json:"source_id"`
	Status        string     `json:"status"`
	ItemsFound    int        `json:"items_found"`
	ItemsNew      int        `json:"items_new"`
	ItemsExisting int        `json:"items_existing"`
	Error         string     `json:"error,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("runID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid run ID")
		return
	}
	var run sourceRun
	err = s.pool.QueryRow(r.Context(), `
		SELECT id, source_id, status, items_found, items_new, items_existing,
		       error, created_at, started_at, completed_at
		FROM source_runs WHERE id = $1
	`, id).Scan(
		&run.ID, &run.SourceID, &run.Status, &run.ItemsFound, &run.ItemsNew,
		&run.ItemsExisting, &run.Error, &run.CreatedAt, &run.StartedAt, &run.CompletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, run)
}

type feedItem struct {
	ID           int64      `json:"id"`
	SourceID     string     `json:"source_id"`
	ExternalID   string     `json:"external_id"`
	Title        string     `json:"title"`
	Link         string     `json:"link"`
	PublishedAt  *time.Time `json:"published_at,omitempty"`
	DiscoveredAt time.Time  `json:"discovered_at"`
}

func (s *Server) listFeedItems(w http.ResponseWriter, r *http.Request) {
	limit, ok := parseLimit(w, r.URL.Query().Get("limit"), 50, 200)
	if !ok {
		return
	}
	sourceID := r.URL.Query().Get("source_id")
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, source_id, external_id, title, link, published_at, discovered_at
		FROM feed_items
		WHERE ($1 = '' OR source_id = $1)
		ORDER BY published_at DESC NULLS LAST, discovered_at DESC
		LIMIT $2
	`, sourceID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[feedItem])
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
