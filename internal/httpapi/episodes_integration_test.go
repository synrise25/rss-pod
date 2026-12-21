package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/google/uuid"
)

func TestManagementEpisodeResponsesIntegration(t *testing.T) {
	pool := adminTestPool(t)
	mux := newManagementMux(&Server{pool: pool})
	get := func(path string) map[string]any {
		t.Helper()
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil))
		var data map[string]any
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &data) != nil {
			t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
		}
		return data
	}
	for path, key := range map[string]string{"episodes": "episodes", "feed-items": "items"} {
		if !reflect.DeepEqual(get(path)[key], []any{}) {
			t.Errorf("%s must return an empty array", path)
		}
	}
	id := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		WITH item AS (
			INSERT INTO feed_items(source_id, external_id, title) VALUES ('news','one','First') RETURNING id
		), episode AS (
			INSERT INTO episodes(id, source_id, feed_item_id, title, status)
			SELECT $1, 'news', id, 'First', 'script_ready' FROM item RETURNING id
		), dialogue AS (
			INSERT INTO episode_dialogues(episode_id, profile_id, rate, volume, pitch)
			SELECT id, 'pair', '+0%', '+0%', '+0Hz' FROM episode
		), speaker AS (
			INSERT INTO episode_speakers(episode_id, position, speaker_id, name, role, tts_service, voice)
			SELECT id, 0, 'host', 'Ann', 'Host', 'edge', 'voice' FROM episode
		)
		INSERT INTO script_turns(episode_id, position, speaker_id, text)
		SELECT id, 0, 'host', 'Welcome' FROM episode
	`, id); err != nil {
		t.Fatal(err)
	}
	detail := get("episodes/" + id)
	list := get("episodes?source_id=news&since=2000-01-01T00:00:00Z&limit=1")
	if !reflect.DeepEqual(list["episodes"], []any{detail["episode"]}) {
		t.Fatalf("episode fields differ: list=%v detail=%v", list, detail)
	}
	for key, want := range map[string]any{
		"speakers": []any{map[string]any{"id": "host", "name": "Ann", "position": 0.0, "role": "Host", "tts_service": "edge", "voice": "voice"}},
		"turns":    []any{map[string]any{"position": 0.0, "speaker_id": "host", "text": "Welcome"}},
	} {
		if !reflect.DeepEqual(detail[key], want) {
			t.Errorf("%s = %v, want %v", key, detail[key], want)
		}
	}
}
