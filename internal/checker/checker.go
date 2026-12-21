package checker

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/synrise25/rss-pod/internal/config"
)

type Result struct {
	Name     string        `json:"name"`
	OK       bool          `json:"ok"`
	Detail   string        `json:"detail"`
	Duration time.Duration `json:"duration"`
}

func Run(ctx context.Context, cfg *config.Config) []Result {
	checks := []struct {
		name string
		fn   func(context.Context, *config.Config) (string, error)
	}{
		{name: "postgres", fn: checkPostgres},
		{name: "minio", fn: checkMinIO},
		{name: "public-media", fn: checkPublicMedia},
		{name: "rss", fn: checkRSS},
		{name: "jina", fn: checkJina},
		{name: "crawl4ai", fn: checkCrawl4AI},
		{name: "llm", fn: checkLLM},
		{name: "jev", fn: checkJev},
		{name: "tts", fn: checkTTS},
	}

	results := make([]Result, 0, len(checks))
	for _, check := range checks {
		started := time.Now()
		checkCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
		detail, err := check.fn(checkCtx, cfg)
		cancel()
		result := Result{Name: check.name, OK: err == nil, Detail: detail, Duration: time.Since(started)}
		if err != nil {
			result.Detail = err.Error()
		}
		results = append(results, result)
	}
	return results
}

func AllOK(results []Result) bool {
	for _, result := range results {
		if !result.OK {
			return false
		}
	}
	return true
}

func checkPostgres(ctx context.Context, cfg *config.Config) (string, error) {
	pool, err := pgxpool.New(ctx, cfg.Runtime.Database.URL())
	if err != nil {
		return "", fmt.Errorf("create pool: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return "", fmt.Errorf("ping: %w", err)
	}

	var database, user string
	var superuser bool
	err = pool.QueryRow(ctx, `
		SELECT current_database(), current_user, rolsuper
		FROM pg_roles
		WHERE rolname = current_user
	`).Scan(&database, &user, &superuser)
	if err != nil {
		return "", fmt.Errorf("inspect role: %w", err)
	}
	if superuser {
		return "", fmt.Errorf("connected as %s, but application role must not be superuser", user)
	}
	return fmt.Sprintf("database=%s user=%s superuser=false", database, user), nil
}
