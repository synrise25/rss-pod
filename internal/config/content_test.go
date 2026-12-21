package config

import (
	"strings"
	"testing"
	"time"
)

func TestCrawl4AIServiceDefaults(t *testing.T) {
	service := Crawl4AIService{}
	if got := service.EffectiveMode(); got != "md" {
		t.Fatalf("EffectiveMode() = %q, want md", got)
	}
	if got := service.EffectiveFilter(); got != "fit" {
		t.Fatalf("EffectiveFilter() = %q, want fit", got)
	}
	if got, err := service.TimeoutDuration(); err != nil || got != 45*time.Second {
		t.Fatalf("TimeoutDuration() = %s, %v, want 45s", got, err)
	}
}

func TestValidateCrawl4AIContent(t *testing.T) {
	content := ContentConfig{Type: "crawl4ai", URL: URLMappingConfig{From: "item.link"}}
	service := Crawl4AIService{BaseURL: "  http://crawl4ai:11235  ", Timeout: "45s"}
	if err := validateContent("test", content, ContentServices{Crawl4AI: service}); err != nil {
		t.Fatalf("valid Crawl4AI content rejected: %v", err)
	}

	tests := []struct {
		name    string
		mutate  func(*Crawl4AIService)
		wantErr string
	}{
		{name: "missing base URL", mutate: func(s *Crawl4AIService) { s.BaseURL = "" }, wantErr: "base_url must not be empty"},
		{name: "whitespace base URL", mutate: func(s *Crawl4AIService) { s.BaseURL = "   " }, wantErr: "base_url must not be empty"},
		{name: "invalid base URL", mutate: func(s *Crawl4AIService) { s.BaseURL = "crawl4ai:11235" }, wantErr: "absolute URL"},
		{name: "invalid timeout", mutate: func(s *Crawl4AIService) { s.Timeout = "never" }, wantErr: "timeout"},
		{name: "unsupported filter", mutate: func(s *Crawl4AIService) { s.Filter = "bm25" }, wantErr: "filter must be raw or fit"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invalid := service
			test.mutate(&invalid)
			err := validateContent("test", content, ContentServices{Crawl4AI: invalid})
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("validateContent() error = %v, want containing %q", err, test.wantErr)
			}
		})
	}

	content.URL.From = "feed.url"
	if err := validateContent("test", content, ContentServices{Crawl4AI: service}); err == nil || !strings.Contains(err.Error(), "url.from=item.link") {
		t.Fatalf("validateContent() error = %v, want item.link validation error", err)
	}
}

func TestContentServiceOverrides(t *testing.T) {
	text := func(value string) *string { return &value }

	jina := JinaContentConfig{
		BaseURL: text("https://source-jina.example.com"),
		APIKey:  text("source-key"),
		Proxy:   text(""),
		Timeout: text("10s"),
		Format:  text("html"),
	}.EffectiveService(JinaService{
		BaseURL: "https://global-jina.example.com", APIKey: "global-key", Proxy: "http://proxy.example.com", Timeout: "45s", Format: "markdown",
	})
	if jina.BaseURL != "https://source-jina.example.com" || jina.APIKey != "source-key" || jina.Proxy != "" || jina.Timeout != "10s" || jina.Format != "html" {
		t.Fatalf("Jina overrides = %#v", jina)
	}

	crawl4ai := Crawl4AIContentConfig{
		Mode: text("crawl"), Filter: text("raw"), Proxy: text(""),
	}.EffectiveService(Crawl4AIService{
		BaseURL: "https://crawl.example.com", APIToken: "token", Proxy: "http://proxy.example.com", Timeout: "45s", Mode: "md", Filter: "fit",
	})
	if crawl4ai.BaseURL != "https://crawl.example.com" || crawl4ai.APIToken != "token" || crawl4ai.Proxy != "" || crawl4ai.Timeout != "45s" || crawl4ai.EffectiveMode() != "crawl" || crawl4ai.EffectiveFilter() != "raw" {
		t.Fatalf("Crawl4AI overrides = %#v", crawl4ai)
	}
}

func TestValidateV2EXCrawlTransform(t *testing.T) {
	text := func(value string) *string { return &value }
	services := ContentServices{Crawl4AI: Crawl4AIService{BaseURL: "https://crawl.example.com"}}
	content := ContentConfig{
		Type:      "crawl4ai",
		URL:       URLMappingConfig{From: "item.link"},
		Crawl4AI:  Crawl4AIContentConfig{Mode: text("crawl")},
		Transform: ContentTransformConfig{Type: "v2ex-topic"},
	}
	if err := validateContent("v2ex", content, services); err != nil {
		t.Fatalf("valid V2EX transform rejected: %v", err)
	}

	content.Crawl4AI.Mode = text("md")
	if err := validateContent("v2ex", content, services); err == nil || !strings.Contains(err.Error(), "requires content.crawl4ai.mode=crawl") {
		t.Fatalf("validateContent() error = %v, want mode requirement", err)
	}

	content.Crawl4AI.Mode = text("browser")
	if err := validateContent("v2ex", content, services); err == nil || !strings.Contains(err.Error(), "mode must be md or crawl") {
		t.Fatalf("validateContent() error = %v, want supported mode validation", err)
	}

	content.Crawl4AI.Mode = text("crawl")
	content.Transform.Type = ""
	if err := validateContent("v2ex", content, services); err == nil || !strings.Contains(err.Error(), "requires content.transform.type") {
		t.Fatalf("validateContent() error = %v, want transform requirement", err)
	}
}

func TestValidateJinaContentRequiresItemLink(t *testing.T) {
	services := ContentServices{Jina: JinaService{BaseURL: "  https://r.jina.ai  ", Timeout: "45s"}}
	content := ContentConfig{Type: "jina", URL: URLMappingConfig{From: "item.link"}}
	if err := validateContent("test", content, services); err != nil {
		t.Fatalf("valid Jina content rejected: %v", err)
	}

	invalidServices := services
	invalidServices.Jina.BaseURL = "   "
	if err := validateContent("test", content, invalidServices); err == nil || !strings.Contains(err.Error(), "base_url must not be empty") {
		t.Fatalf("validateContent() error = %v, want empty base_url error", err)
	}
	invalidServices = services
	invalidServices.Jina.BaseURL = "r.jina.ai"
	if err := validateContent("test", content, invalidServices); err == nil || !strings.Contains(err.Error(), "absolute URL") {
		t.Fatalf("validateContent() error = %v, want absolute URL validation error", err)
	}
	invalidServices = services
	invalidServices.Jina.Timeout = "never"
	if err := validateContent("test", content, invalidServices); err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("validateContent() error = %v, want timeout validation error", err)
	}

	content.URL.From = "feed.url"
	if err := validateContent("test", content, services); err == nil || !strings.Contains(err.Error(), "url.from=item.link") {
		t.Fatalf("validateContent() error = %v, want item.link validation error", err)
	}
}
