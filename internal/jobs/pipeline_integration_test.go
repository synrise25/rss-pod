package jobs

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/storage"
)

func TestPublishEpisodeWithSavedSegmentIntegration(t *testing.T) {
	pool := jobsTestPool(t)
	ctx := t.Context()
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	const audio = "../../web/demo.mp3"
	info, err := os.Stat(audio)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /feed", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<rss version="2.0"><channel><item><title>Test</title><description>Content</description></item></channel></rss>`)
	})
	mux.HandleFunc("POST /chat/completions", func(w http.ResponseWriter, r *http.Request) {
		writeCompletion(w, `{"title":"Generated","turns":[{"speaker_id":"host","text":"Hello"}]}`)
	})
	mux.HandleFunc("GET /private/saved.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, audio)
	})
	mux.HandleFunc("PUT /media/", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		w.Header().Set("ETag", `"published"`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	store, err := storage.New(config.StorageConfig{
		Endpoint: server.URL, Region: "us-east-1", ForcePathStyle: true,
		PrivateBucket: "private", MediaBucket: "media", PublicMediaBaseURL: "https://media.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := screeningTestConfig(server.URL)
	cfg.Sources[0].Enabled = true
	cfg.Sources[0].Feed.URL = server.URL + "/feed"
	cfg.Defaults = config.DefaultsConfig{
		Content: config.ContentConfig{Type: "rss-item"}, Limits: config.LimitsConfig{MaxFeedItemsPerRun: 1},
		LLM: []string{"cheap"}, Generation: config.GenerationConfig{DialogueProfile: "solo", PromptTemplate: "../../prompts/default-dialogue.tmpl"},
	}
	cfg.DialogueProfiles = map[string]config.DialogueProfile{"solo": {Speakers: []config.SpeakerConfig{{ID: "host", Voice: "edge:test"}}}}
	args := PollSourceArgs{SourceID: "test", RunID: uuid.NewString()}
	if _, err := pool.Exec(ctx, "INSERT INTO source_runs (id, source_id, status) VALUES ($1, $2, 'queued')", args.RunID, args.SourceID); err != nil {
		t.Fatal(err)
	}
	poller := PollSourceWorker{Pool: pool, Config: cfg, River: client}
	if err := poller.Work(ctx, &river.Job[PollSourceArgs]{Args: args, JobRow: &rivertype.JobRow{MaxAttempts: 5}}); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := pool.QueryRow(ctx, "SELECT id FROM episodes").Scan(&id); err != nil {
		t.Fatal(err)
	}
	next := func(kind string) *rivertype.JobRow {
		t.Helper()
		var job rivertype.JobRow
		if err := pool.QueryRow(ctx, `
			SELECT j.id, j.kind, j.max_attempts FROM episodes e JOIN river_job j ON j.id = e.active_job_id
			WHERE e.id = $1 AND j.args->>'episode_id' = e.id::text
		`, id).Scan(&job.ID, &job.Kind, &job.MaxAttempts); err != nil {
			t.Fatal(err)
		}
		if job.Kind != kind {
			t.Fatalf("next job = %s, want %s", job.Kind, kind)
		}
		return &job
	}
	resolve := ResolveContentWorker{Pool: pool, Config: cfg, River: client}
	if err := resolve.Work(ctx, &river.Job[ResolveContentArgs]{JobRow: next("resolve_content"), Args: ResolveContentArgs{EpisodeID: id}}); err != nil {
		t.Fatal(err)
	}
	script := GenerateScriptWorker{Pool: pool, Config: cfg, River: client}
	if err := script.Work(ctx, &river.Job[GenerateScriptArgs]{JobRow: next("generate_script"), Args: GenerateScriptArgs{EpisodeID: id}}); err != nil {
		t.Fatal(err)
	}
	// The first attempt already uploaded this turn. No TTS service is configured.
	if _, err := pool.Exec(ctx, `
		INSERT INTO audio_segments (episode_id, position, tts_service, object_key, byte_size)
		VALUES ($1, 0, 'edge', 'saved.mp3', $2)
	`, id, info.Size()); err != nil {
		t.Fatal(err)
	}
	tts := GenerateTTSWorker{Pool: pool, Config: cfg, River: client, Storage: store}
	if err := tts.Work(ctx, &river.Job[GenerateTTSArgs]{JobRow: next("generate_tts"), Args: GenerateTTSArgs{EpisodeID: id}}); err != nil {
		t.Fatal(err)
	}
	compose := ComposeEpisodeWorker{Pool: pool, Storage: store}
	job := next("compose_episode")
	if err := compose.Work(ctx, &river.Job[ComposeEpisodeArgs]{JobRow: job, Args: ComposeEpisodeArgs{EpisodeID: id}}); err != nil {
		t.Fatal(err)
	}
	var status, title, url string
	var size, duration int64
	if err := pool.QueryRow(ctx, `
		SELECT status, title, audio_url, audio_byte_size, audio_duration_seconds FROM episodes WHERE id = $1
	`, id).Scan(&status, &title, &url, &size, &duration); err != nil {
		t.Fatal(err)
	}
	wantURL := store.PublicURL(episodeMediaObjectKey("test", id, job.ID))
	if status != "published" || title != "Generated" || url != wantURL || size != info.Size() || duration != 30 {
		t.Fatalf("published episode = %q %q %q %d bytes %ds", status, title, url, size, duration)
	}
}
