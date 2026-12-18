package telegram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/database"
	"github.com/synrise25/rss-pod/internal/jobs"
)

func TestRiverAlertsIntegration(t *testing.T) {
	dsn := os.Getenv("RSS_POD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set RSS_POD_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	db, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "alerts_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	db.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private upstream error", 503)
	}))
	defer feed.Close()
	cfg := &config.Config{Sources: []config.SourceConfig{{ID: "test", Name: "测试来源", Enabled: true, Feed: config.FeedConfig{URL: feed.URL}}}}
	cfg.Defaults.Content.Type = "rss-item"
	workers := river.NewWorkers()
	river.AddWorker(workers, &jobs.PollSourceWorker{Pool: pool, Config: cfg})
	river.AddWorker(workers, &jobs.ResolveContentWorker{Pool: pool, Config: cfg})
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Workers: workers, TestOnly: true, PollOnly: true, Schema: schema,
		Queues: map[string]river.QueueConfig{"source": {MaxWorkers: 1}, "content": {MaxWorkers: 1}},
		Hooks:  []rivertype.Hook{river.HookWorkEndFunc(jobs.MarkPermanentFailure)},
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, episodeID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO source_runs(id,source_id,status,scheduled_for)
		VALUES ($1,'test','queued','2026-01-01 14:50:00+00')
	`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		WITH item AS (INSERT INTO feed_items(source_id,external_id,title) VALUES('test','1','Test') RETURNING id)
		INSERT INTO episodes(id,source_id,feed_item_id,title,status) SELECT $1,'test',id,'空内容测试','queued' FROM item
	`, episodeID); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Insert(ctx, jobs.PollSourceArgs{SourceID: "test", RunID: runID}, &river.InsertOpts{MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	// The first episode attempt is permanent. The second has been superseded
	// by the first owner and must not trigger a second alert.
	for range 2 {
		if _, err := client.Insert(ctx, jobs.ResolveContentArgs{EpisodeID: episodeID}, nil); err != nil {
			t.Fatal(err)
		}
	}
	events, unsubscribe := client.Subscribe(river.EventKindJobFailed, river.EventKindJobCancelled)
	defer unsubscribe()
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	messages := make(chan string, 3)
	n := notifier{bot: captureBot(t, messages), pool: pool, cfg: cfg, zone: zone}
	func() {
		stop := n.subscribe(client)
		defer stop()
		if err := client.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer client.Stop(context.Background())
		for range 3 {
			select {
			case <-events:
			case <-ctx.Done():
				t.Fatal("timed out waiting for River events")
			}
		}
	}()
	if len(messages) != 2 {
		t.Fatalf("expected two alerts, got %d", len(messages))
	}
	got := <-messages + "\n" + <-messages
	if strings.Contains(got, "共 2 个任务") || strings.Contains(got, "private") {
		t.Fatalf("unexpected alerts: %s", got)
	}
	for _, want := range []string{"RSS 采集失败", "HTTP 503", "2026-01-01 22:50", "测试来源", "空内容测试", "没有可用内容", "1/5（不可重试）", "1/1"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}
