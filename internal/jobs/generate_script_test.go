package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/synrise25/rss-pod/internal/config"
)

func TestCallLLMRetryClassification(t *testing.T) {
	speakers := []config.SpeakerConfig{{ID: "host"}}
	tests := []struct {
		name          string
		status        int
		response      string
		wantRetryable bool
		wantError     string
	}{
		{
			name:          "unknown speaker is retryable",
			status:        http.StatusOK,
			response:      `{"choices":[{"message":{"content":"{\"title\":\"一期\",\"turns\":[{\"speaker_id\":\"xiaowang\",\"text\":\"内容\"}]}"}}]}`,
			wantRetryable: true,
			wantError:     `unknown speaker "xiaowang"`,
		},
		{
			name:          "malformed completion is retryable",
			status:        http.StatusOK,
			response:      `not json`,
			wantRetryable: true,
			wantError:     "decode completion",
		},
		{
			name:          "bad request is permanent",
			status:        http.StatusBadRequest,
			response:      `{"error":"invalid model"}`,
			wantRetryable: false,
			wantError:     "HTTP 400",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.response))
			}))
			defer server.Close()

			service := config.LLMService{
				BaseURL: server.URL,
				APIKey:  "test-key",
				Model:   "test-model",
				Timeout: "1s",
			}
			_, _, retryable, err := callLLM(context.Background(), service, "system", "user", speakers)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("callLLM() error = %v, want containing %q", err, test.wantError)
			}
			if retryable != test.wantRetryable {
				t.Fatalf("callLLM() retryable = %t, want %t", retryable, test.wantRetryable)
			}
		})
	}
}

func TestRenderDocumentsReportsTruncation(t *testing.T) {
	documents := []llmDocument{{Position: 0, Title: "长文", SourceURL: "https://example.com", Content: strings.Repeat("字", 120_001)}}
	content, stats := renderDocuments(documents)
	if !stats.Truncated || stats.IncludedDocuments != 1 || stats.InputRunes <= stats.LimitRunes {
		t.Fatalf("stats = %#v", stats)
	}
	if got := len([]rune(content)); got > stats.LimitRunes {
		t.Fatalf("rendered runes = %d, limit = %d", got, stats.LimitRunes)
	}
}

func TestRenderDocumentsOmitsEmptyMetadataLines(t *testing.T) {
	documents := []llmDocument{{Position: 0, Content: "正文"}}
	content, stats := renderDocuments(documents)
	if want := "## 资料 1\n\n正文"; content != want {
		t.Fatalf("renderDocuments() = %q, want %q", content, want)
	}
	if stats.Truncated || stats.IncludedDocuments != 1 {
		t.Fatalf("stats = %#v", stats)
	}
}

func TestRenderDocumentsTrimsMetadata(t *testing.T) {
	documents := []llmDocument{{
		Position: 0, Title: "  标题\n", SourceURL: " https://example.com/article \t", Content: "正文",
	}}
	content, _ := renderDocuments(documents)
	if want := "## 资料 1\n标题：标题\n来源：https://example.com/article\n\n正文"; content != want {
		t.Fatalf("renderDocuments() = %q, want %q", content, want)
	}
}

func TestRenderPromptParameters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt.tmpl")
	if err := os.WriteFile(path, []byte(`为 {{ source.name }} 生成 {{ speaker_count }} 人、约 {{ generation.target_duration }} 的对话。\n{{ speakers }}`), 0o600); err != nil {
		t.Fatal(err)
	}
	generation := config.GenerationConfig{
		TargetDuration: "15m",
	}
	speakers := []config.SpeakerConfig{
		{ID: "host", Name: "主持人", Role: "负责提问和串场", Voice: "voice-a"},
		{ID: "guest", Name: "嘉宾", Role: "负责分析和评论", Voice: "voice-b"},
	}
	got, err := renderPrompt(path, config.SourceConfig{Name: "测试源"}, generation, speakers)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"测试源", "2 人", "15m", "- host（主持人）：负责提问和串场", "- guest（嘉宾）：负责分析和评论", `"speaker_id":"host"`} {
		if !strings.Contains(got, want) {
			t.Errorf("renderPrompt() missing %q in %q", want, got)
		}
	}
}

func TestExtractJSONObjectFromFence(t *testing.T) {
	input := "说明如下：\n```json\n{\"title\":\"一期\",\"turns\":[]}\n```\n"
	got := string(extractJSONObject(input))
	want := `{"title":"一期","turns":[]}`
	if got != want {
		t.Fatalf("extractJSONObject() = %q, want %q", got, want)
	}
}

func TestValidateScript(t *testing.T) {
	speakers := []config.SpeakerConfig{{ID: "host"}, {ID: "guest"}}
	valid := generatedScript{Turns: []generatedTurn{{SpeakerID: "host", Text: "你好"}, {SpeakerID: "guest", Text: "你好"}}}
	if err := validateScript(valid, speakers); err != nil {
		t.Fatalf("valid script rejected: %v", err)
	}
	invalid := generatedScript{Turns: []generatedTurn{{SpeakerID: "other", Text: "你好"}}}
	if err := validateScript(invalid, speakers); err == nil {
		t.Fatal("script with unknown speaker was accepted")
	}
}
