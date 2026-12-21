package jobs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/synrise25/rss-pod/internal/config"
)

func TestFetchDerivedRSSCompactsMetadataAndLimitedItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
  <title>测试&amp;频道</title>
  <link>https://example.com/channel</link>
  <description><![CDATA[<p>关注 <strong>AI</strong> 的每日动态。</p>]]></description>
  <item><title>空内容</title><link>https://example.com/empty</link></item>
  <item><title>第一篇</title><link>https://example.com/1</link><description>第一篇正文</description></item>
  <item><title>第二篇</title><link>https://example.com/2</link><description>第二篇正文</description></item>
</channel></rss>`))
	}))
	defer server.Close()

	worker := ResolveContentWorker{Config: &config.Config{
		Defaults: config.DefaultsConfig{Limits: config.LimitsConfig{MaxDocumentsPerItem: 1}},
	}}
	documents, err := worker.fetchDerivedRSS(
		context.Background(),
		config.SourceConfig{},
		config.ContentConfig{URL: config.URLMappingConfig{
			From: "item.link", Regex: `^https://example\.com/(?P<id>\d+)$`, Template: server.URL,
		}},
		"https://example.com/42",
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 2 {
		t.Fatalf("document count = %d, want channel metadata plus one limited item", len(documents))
	}
	channel := documents[0]
	if channel.Title != "测试&频道" || channel.SourceURL != "" || channel.Content != "关注 AI 的每日动态。" {
		t.Errorf("channel document = %#v", channel)
	}
	if documents[1].Title != "" || documents[1].SourceURL != "" || documents[1].Content != "第一篇正文" {
		t.Errorf("item document = %#v", documents[1])
	}
}

func TestFetchDerivedRSSDoesNotUseChannelMetadataWithoutUsableItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel>
<title>只有频道信息</title><description>不能代替正文</description>
<item><title>空内容</title></item></channel></rss>`))
	}))
	defer server.Close()

	worker := ResolveContentWorker{Config: &config.Config{
		Defaults: config.DefaultsConfig{Limits: config.LimitsConfig{MaxDocumentsPerItem: 1}},
	}}
	documents, err := worker.fetchDerivedRSS(
		context.Background(),
		config.SourceConfig{},
		config.ContentConfig{URL: config.URLMappingConfig{From: "item.link", Regex: `.*`, Template: server.URL}},
		"https://example.com/42",
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 0 {
		t.Fatalf("documents = %#v, want none", documents)
	}
}

func TestFetchDerivedRSSCompactsAtomFeed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>讨论主题</title>
  <subtitle type="html">&lt;p&gt;社区背景&lt;/p&gt;</subtitle>
  <link rel="alternate" href="https://example.com/thread"/>
  <entry>
    <id>comment-1</id><title>作者甲 on 讨论主题</title>
    <link href="https://example.com/thread/1"/>
    <content type="html">&lt;p&gt;第一条评论&lt;/p&gt;</content>
  </entry>
  <entry>
    <id>comment-2</id><title>作者乙 on 讨论主题</title>
    <link href="https://example.com/thread/2"/>
    <summary type="html">&lt;p&gt;第二条摘要&lt;/p&gt;</summary>
  </entry>
</feed>`))
	}))
	defer server.Close()

	worker := ResolveContentWorker{Config: &config.Config{
		Defaults: config.DefaultsConfig{Limits: config.LimitsConfig{MaxDocumentsPerItem: 2}},
	}}
	documents, err := worker.fetchDerivedRSS(
		context.Background(),
		config.SourceConfig{},
		config.ContentConfig{URL: config.URLMappingConfig{From: "item.link", Regex: `.*`, Template: server.URL}},
		"https://example.com/thread",
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 3 {
		t.Fatalf("document count = %d, want feed metadata plus two entries", len(documents))
	}
	if got := documents[0]; got.Title != "讨论主题" || got.SourceURL != "" || got.Content != "社区背景" {
		t.Errorf("feed document = %#v", got)
	}
	for index, want := range []string{"第一条评论", "第二条摘要"} {
		got := documents[index+1]
		if got.Title != "" || got.SourceURL != "" || got.Content != want {
			t.Errorf("entry document %d = %#v, want content %q without title/source", index, got, want)
		}
	}
}

func TestFetchJinaRejectsMissingBaseURL(t *testing.T) {
	worker := ResolveContentWorker{Config: &config.Config{}}
	_, err := worker.fetchJina(context.Background(), "https://example.com", config.ContentConfig{Type: "jina"})
	if err == nil || !strings.Contains(err.Error(), "base_url is not configured") {
		t.Fatalf("fetchJina() error = %v", err)
	}
	var permanentErr *permanentError
	if !errors.As(err, &permanentErr) {
		t.Fatalf("fetchJina() error is retryable: %v", err)
	}
}

func TestHTMLToText(t *testing.T) {
	input := `<article><h1>标题</h1><p>第一段 <strong>重点</strong></p><script>不可见</script><p>第二段&amp;结尾</p></article>`
	got := htmlToText(input)
	if strings.Contains(got, "不可见") {
		t.Fatalf("script content was retained: %q", got)
	}
	for _, want := range []string{"标题", "第一段 重点", "第二段&结尾"} {
		if !strings.Contains(got, want) {
			t.Errorf("htmlToText() = %q, missing %q", got, want)
		}
	}
}
