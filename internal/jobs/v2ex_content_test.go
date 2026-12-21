package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/synrise25/rss-pod/internal/config"
)

func TestFetchV2EXTopicIncludesAllPagesAndReplyThanks(t *testing.T) {
	const page1 = `<!doctype html><html><body>
<h1>一个 V2EX 主题</h1>
<div class="topic_content"><p>原帖第一段</p><p>原帖第二段</p></div>
<a href="?p=1" class="page_current">1</a><a href="?p=2" class="page_normal">2</a>
<div id="r_101" class="cell"><a href="/member/alice">alice</a><span class="no">#1</span><div class="reply_content">第一条回复</div><span><img src="/static/img/heart_20250818.png"> 7</span></div>
<div id="r_102" class="cell"><a href="/member/bob">bob</a><span class="no">#2</span><div class="reply_content">第二条回复 <a href="https://www.v2ex.com/t/12345?p=100">用户链接</a></div></div>
</body></html>`
	const page2 = `<!doctype html><html><body>
<h1>一个 V2EX 主题</h1>
<div id="r_102" class="cell"><a href="/member/bob">bob</a><span class="no">#2</span><div class="reply_content">重复回复</div></div>
<div id="r_103" class="cell"><a href="/member/carol">carol</a><span class="no">#3</span><div class="reply_content">第三条回复</div><span><img alt="❤️"> 2</span></div>
</body></html>`

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/crawl" {
			t.Errorf("path = %q, want /crawl", r.URL.Path)
		}
		var request struct {
			URLs []string `json:"urls"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		var html string
		switch requests {
		case 1:
			if len(request.URLs) != 1 || request.URLs[0] != "https://www.v2ex.com/t/12345?p=1" {
				t.Errorf("first URLs = %#v", request.URLs)
			}
			html = page1
		case 2:
			if len(request.URLs) != 1 || request.URLs[0] != "https://www.v2ex.com/t/12345?p=2" {
				t.Errorf("second URLs = %#v", request.URLs)
			}
			html = page2
		default:
			t.Errorf("unexpected request %d", requests)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"results": []map[string]any{{"url": request.URLs[0], "success": true, "html": html, "markdown": map[string]string{}}},
		})
	}))
	defer server.Close()

	mode := "crawl"
	worker := ResolveContentWorker{Config: &config.Config{Services: config.ServicesConfig{
		Content: config.ContentServices{Crawl4AI: config.Crawl4AIService{BaseURL: server.URL}},
	}}}
	content := config.ContentConfig{
		Type:      "crawl4ai",
		Crawl4AI:  config.Crawl4AIContentConfig{Mode: &mode},
		Transform: config.ContentTransformConfig{Type: "v2ex-topic"},
	}
	got, err := worker.fetchCrawl4AI(context.Background(), "https://www.v2ex.com/t/12345?p=2#reply3", content)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# 一个 V2EX 主题", "原帖第一段\n原帖第二段", "## 回复（共 3 条）", "### #1 · alice · 感谢 7", "第一条回复", "### #2 · bob", "第二条回复", "### #3 · carol · 感谢 2", "第三条回复"} {
		if !strings.Contains(got, want) {
			t.Errorf("content missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "重复回复") || strings.Contains(got, "bob · 感谢") {
		t.Errorf("content retained duplicate or invented thanks:\n%s", got)
	}
	if requests != 2 {
		t.Fatalf("request count = %d, want 2", requests)
	}
}

func TestV2EXTransformRejectsNonV2EXURL(t *testing.T) {
	_, _, err := normalizeV2EXTopicURL("https://example.com/t/123")
	if err == nil || !strings.Contains(err.Error(), "not v2ex.com") {
		t.Fatalf("normalizeV2EXTopicURL() error = %v", err)
	}
}
