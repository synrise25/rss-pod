package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/synrise25/rss-pod/internal/config"
)

type Server struct {
	config         *config.Config
	pool           *pgxpool.Pool
	river          *river.Client[pgx.Tx]
	playerHTTP     *http.Server
	managementHTTP *http.Server
}

func New(cfg *config.Config, pool *pgxpool.Pool, riverClient *river.Client[pgx.Tx]) *Server {
	s := &Server{config: cfg, pool: pool, river: riverClient}
	player := newPlayerServer(cfg, pool)
	s.playerHTTP = newHTTPServer(cfg.Runtime.HTTP.Listen, newPlayerMux(player, newAdminServer(cfg.Admin, pool, player)))
	s.managementHTTP = newHTTPServer(cfg.Runtime.HTTP.ManagementAddress(), newManagementMux(s))
	return s
}

func newPlayerMux(player *playerServer, admins ...*adminServer) *http.ServeMux {
	mux := http.NewServeMux()
	for _, admin := range admins {
		if admin != nil {
			admin.register(mux)
		}
	}
	mux.HandleFunc("GET /api/v1/player/sources", player.listSources)
	mux.HandleFunc("GET /api/v1/player/episodes", player.listEpisodes)
	mux.HandleFunc("GET /api/v1/player/notice", player.notice)
	mux.Handle("GET /", playerWebHandler())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	return mux
}

func newManagementMux(s *Server) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /api/v1/sources", s.listSources)
	mux.HandleFunc("POST /api/v1/sources/{sourceID}/poll", s.pollSource)
	mux.HandleFunc("GET /api/v1/sources/{sourceID}/podcast.xml", s.podcastFeed)
	mux.HandleFunc("GET /api/v1/runs/{runID}", s.getRun)
	mux.HandleFunc("GET /api/v1/feed-items", s.listFeedItems)
	mux.HandleFunc("GET /api/v1/episodes", s.listEpisodes)
	mux.HandleFunc("GET /api/v1/episodes/{episodeID}", s.getEpisode)
	mux.HandleFunc("POST /api/v1/episodes/{episodeID}/retry", s.retryEpisode)
	return mux
}

func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           requestLogger(handler),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func (s *Server) Run(ctx context.Context) error {
	servers := []struct {
		name string
		http *http.Server
	}{
		{name: "player", http: s.playerHTTP},
		{name: "management", http: s.managementHTTP},
	}
	errCh := make(chan error, len(servers))
	for _, server := range servers {
		go func() {
			slog.Info("HTTP server listening", "role", server.name, "address", server.http.Addr)
			err := server.http.ListenAndServe()
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			if err != nil {
				err = fmt.Errorf("%s HTTP server: %w", server.name, err)
			}
			errCh <- err
		}()
	}

	select {
	case <-ctx.Done():
		return s.shutdown()
	case err := <-errCh:
		return errors.Join(err, s.shutdown())
	}
}

func (s *Server) shutdown() error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return errors.Join(
		s.playerHTTP.Shutdown(shutdownCtx),
		s.managementHTTP.Shutdown(shutdownCtx),
	)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.pool.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write response", "error", err)
	}
}

func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		slog.Info("HTTP request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(started))
	})
}
func parseOptionalRFC3339(w http.ResponseWriter, value, field string) (*time.Time, bool) {
	if value == "" {
		return nil, true
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		writeError(w, http.StatusBadRequest, field+" must be an RFC3339 timestamp")
		return nil, false
	}
	return &parsed, true
}

func parseLimit(w http.ResponseWriter, value string, fallback, maximum int) (int, bool) {
	if value == "" {
		return fallback, true
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > maximum {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", maximum))
		return 0, false
	}
	return limit, true
}
