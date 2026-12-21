package checker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/httpclient"
)

func checkRSS(ctx context.Context, cfg *config.Config) (string, error) {
	parser := gofeed.NewParser()
	parser.Client = httpclient.Direct(30 * time.Second)
	checked := 0
	items := 0
	for _, source := range cfg.Sources {
		if !source.Enabled {
			continue
		}
		feed, err := parser.ParseURLWithContext(source.Feed.URL, ctx)
		if err != nil {
			return "", fmt.Errorf("source %s: %w", source.ID, err)
		}
		if len(feed.Items) == 0 {
			return "", fmt.Errorf("source %s returned no items", source.ID)
		}
		checked++
		items += len(feed.Items)
	}
	return fmt.Sprintf("%d enabled feeds, %d items", checked, items), nil
}

func checkJina(ctx context.Context, cfg *config.Config) (string, error) {
	services := make(map[config.JinaService]struct{})
	for _, source := range cfg.Sources {
		if !source.Enabled {
			continue
		}
		content := cfg.EffectiveContent(source)
		if content.Type == "jina" {
			services[content.Jina.EffectiveService(cfg.Services.Content.Jina)] = struct{}{}
		}
	}
	var detail string
	for service := range services {
		var err error
		detail, err = checkJinaService(ctx, service)
		if err != nil {
			return "", err
		}
	}
	return contentCheckDetail(len(services), detail), nil
}

func checkJinaService(ctx context.Context, jina config.JinaService) (string, error) {
	baseURL := strings.TrimSpace(jina.BaseURL)
	if baseURL == "" {
		return "", fmt.Errorf("base_url is not configured")
	}
	timeout, err := jina.TimeoutDuration()
	if err != nil {
		return "", fmt.Errorf("timeout: %w", err)
	}
	requestURL := strings.TrimRight(baseURL, "/") + "/http://example.com"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return "", err
	}
	if jina.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+jina.APIKey)
	}
	client, err := httpclient.New(jina.Proxy, timeout)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if !bytes.Contains(bytes.ToLower(body), []byte("example domain")) {
		return "", fmt.Errorf("response did not contain expected content")
	}
	if strings.TrimSpace(jina.Proxy) != "" {
		return "content OK via configured proxy", nil
	}
	return "content OK via direct connection", nil
}

func checkCrawl4AI(ctx context.Context, cfg *config.Config) (string, error) {
	seen := make(map[config.Crawl4AIService]bool)
	var detail string
	for _, source := range cfg.Sources {
		if !source.Enabled {
			continue
		}
		content := cfg.EffectiveContent(source)
		if content.Type != "crawl4ai" {
			continue
		}
		service := content.Crawl4AI.EffectiveService(cfg.Services.Content.Crawl4AI)
		if seen[service] {
			continue
		}
		seen[service] = true
		var err error
		detail, err = checkCrawl4AIService(ctx, service)
		if err != nil {
			return "", fmt.Errorf("source %s mode=%s filter=%s: %w", source.ID, service.EffectiveMode(), service.EffectiveFilter(), err)
		}
	}
	return contentCheckDetail(len(seen), detail), nil
}

func contentCheckDetail(count int, detail string) string {
	switch count {
	case 0:
		return "not used"
	case 1:
		return detail
	default:
		return fmt.Sprintf("%d configurations OK", count)
	}
}

func checkCrawl4AIService(ctx context.Context, service config.Crawl4AIService) (string, error) {
	mode := service.EffectiveMode()
	baseURL := strings.TrimSpace(service.BaseURL)
	if baseURL == "" {
		return "", fmt.Errorf("base_url is not configured")
	}
	timeout, err := service.TimeoutDuration()
	if err != nil {
		return "", fmt.Errorf("timeout: %w", err)
	}
	var path string
	var payload []byte
	switch mode {
	case "crawl":
		path = "/crawl"
		payload, err = json.Marshal(struct {
			URLs []string `json:"urls"`
		}{URLs: []string{"https://example.com"}})
	case "md":
		path = "/md"
		payload, err = json.Marshal(struct {
			URL    string `json:"url"`
			Filter string `json:"f"`
		}{URL: "https://example.com", Filter: service.EffectiveFilter()})
	default:
		return "", fmt.Errorf("unsupported mode %q", mode)
	}
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if service.APIToken != "" {
		req.Header.Set("Authorization", "Bearer "+service.APIToken)
	}
	client, err := httpclient.New(service.Proxy, timeout)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if mode == "crawl" {
		var result struct {
			Success bool `json:"success"`
			Results []struct {
				Success bool   `json:"success"`
				HTML    string `json:"html"`
			} `json:"results"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
			return "", fmt.Errorf("response: %w", err)
		}
		if !result.Success {
			return "", fmt.Errorf("service reported an unsuccessful crawl")
		}
		if len(result.Results) != 1 {
			return "", fmt.Errorf("expected 1 crawl result, got %d", len(result.Results))
		}
		if !result.Results[0].Success {
			return "", fmt.Errorf("crawl result reported failure")
		}
		if strings.TrimSpace(result.Results[0].HTML) == "" {
			return "", fmt.Errorf("response contained empty HTML")
		}
		if !hasExampleDomainContent(result.Results[0].HTML) {
			return "", fmt.Errorf("HTML did not contain the example.com title or explanatory text")
		}
	} else {
		var result struct {
			Markdown string `json:"markdown"`
			Success  bool   `json:"success"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
			return "", fmt.Errorf("response: %w", err)
		}
		if !result.Success {
			return "", fmt.Errorf("service reported an unsuccessful crawl")
		}
		if strings.TrimSpace(result.Markdown) == "" {
			return "", fmt.Errorf("response contained empty Markdown")
		}
		if !hasExampleDomainContent(result.Markdown) {
			return "", fmt.Errorf("Markdown did not contain the example.com title or explanatory text")
		}
	}
	content := service.EffectiveFilter() + " Markdown content"
	if mode == "crawl" {
		content = "HTML content"
	}
	if strings.TrimSpace(service.Proxy) != "" {
		return content + " OK via configured proxy", nil
	}
	return content + " OK via direct connection", nil
}

func hasExampleDomainContent(content string) bool {
	// Markdown extraction may omit the heading and collapse spaces in the body.
	compact := strings.Join(strings.Fields(strings.ToLower(content)), "")
	return strings.Contains(compact, "exampledomain") || strings.Contains(compact, "thisdomainisforuseindocumentationexamples")
}
