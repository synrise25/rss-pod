package config

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"text/template"
	"time"
)

type ContentServices struct {
	Jina     JinaService     `yaml:"jina"`
	Crawl4AI Crawl4AIService `yaml:"crawl4ai"`
}

type JinaService struct {
	BaseURL string `yaml:"base_url"`
	APIKey  string `yaml:"api_key"`
	Proxy   string `yaml:"proxy"`
	Timeout string `yaml:"timeout"`
	Format  string `yaml:"format"`
}

func contentTimeout(value string) (time.Duration, error) {
	return optionalDuration(value, 45*time.Second)
}

func (s JinaService) TimeoutDuration() (time.Duration, error) {
	return contentTimeout(s.Timeout)
}

type Crawl4AIService struct {
	BaseURL  string `yaml:"base_url"`
	APIToken string `yaml:"api_token"`
	Proxy    string `yaml:"proxy"`
	Timeout  string `yaml:"timeout"`
	Mode     string `yaml:"mode"`
	Filter   string `yaml:"filter"`
}

func (s Crawl4AIService) EffectiveMode() string {
	return cmp.Or(strings.ToLower(strings.TrimSpace(s.Mode)), "md")
}

func (s Crawl4AIService) EffectiveFilter() string {
	return cmp.Or(strings.ToLower(strings.TrimSpace(s.Filter)), "fit")
}

func (s Crawl4AIService) TimeoutDuration() (time.Duration, error) {
	return contentTimeout(s.Timeout)
}

type ContentConfig struct {
	Type      string                 `yaml:"type"`
	URL       URLMappingConfig       `yaml:"url"`
	Jina      JinaContentConfig      `yaml:"jina"`
	Crawl4AI  Crawl4AIContentConfig  `yaml:"crawl4ai"`
	Transform ContentTransformConfig `yaml:"transform"`
}

type JinaContentConfig struct {
	BaseURL *string `yaml:"base_url"`
	APIKey  *string `yaml:"api_key"`
	Proxy   *string `yaml:"proxy"`
	Timeout *string `yaml:"timeout"`
	Format  *string `yaml:"format"`
}

func (c JinaContentConfig) EffectiveService(service JinaService) JinaService {
	service.BaseURL = overrideString(service.BaseURL, c.BaseURL)
	service.APIKey = overrideString(service.APIKey, c.APIKey)
	service.Proxy = overrideString(service.Proxy, c.Proxy)
	service.Timeout = overrideString(service.Timeout, c.Timeout)
	service.Format = overrideString(service.Format, c.Format)
	return service
}

type Crawl4AIContentConfig struct {
	Mode     *string `yaml:"mode"`
	BaseURL  *string `yaml:"base_url"`
	APIToken *string `yaml:"api_token"`
	Proxy    *string `yaml:"proxy"`
	Timeout  *string `yaml:"timeout"`
	Filter   *string `yaml:"filter"`
}

func (c Crawl4AIContentConfig) EffectiveService(service Crawl4AIService) Crawl4AIService {
	service.BaseURL = overrideString(service.BaseURL, c.BaseURL)
	service.APIToken = overrideString(service.APIToken, c.APIToken)
	service.Proxy = overrideString(service.Proxy, c.Proxy)
	service.Timeout = overrideString(service.Timeout, c.Timeout)
	service.Mode = overrideString(service.Mode, c.Mode)
	service.Filter = overrideString(service.Filter, c.Filter)
	return service
}

func overrideString(fallback string, override *string) string {
	if override == nil {
		return fallback
	}
	return *override
}

type ContentTransformConfig struct {
	Type string `yaml:"type"`
}

type URLMappingConfig struct {
	From     string `yaml:"from"`
	Regex    string `yaml:"regex"`
	Template string `yaml:"template"`
}

func (c *Config) EffectiveContent(source SourceConfig) ContentConfig {
	if source.Content != nil {
		return *source.Content
	}
	return c.Defaults.Content
}

func validateContentEndpoint(field, baseURL, timeout string) error {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return fmt.Errorf("%s.base_url must not be empty", field)
	}
	if err := validateURL(field+".base_url", baseURL); err != nil {
		return err
	}
	if _, err := contentTimeout(timeout); err != nil {
		return fmt.Errorf("%s.timeout %w", field, err)
	}
	return nil
}

func validateContent(sourceID string, content ContentConfig, services ContentServices) error {
	transform := strings.ToLower(strings.TrimSpace(content.Transform.Type))
	if transform != "" && content.Type != "crawl4ai" {
		return fmt.Errorf("source %s content.transform is supported only by crawl4ai", sourceID)
	}
	switch content.Type {
	case "rss-item":
		return nil
	case "jina":
		service := content.Jina.EffectiveService(services.Jina)
		field := "source " + sourceID + " content.jina"
		if err := validateContentEndpoint(field, service.BaseURL, service.Timeout); err != nil {
			return err
		}
		if err := validateOptionalProxy(field+".proxy", service.Proxy); err != nil {
			return err
		}
		if content.URL.From != "item.link" {
			return fmt.Errorf("source %s jina currently supports only url.from=item.link", sourceID)
		}
	case "crawl4ai":
		service := content.Crawl4AI.EffectiveService(services.Crawl4AI)
		field := "source " + sourceID + " content.crawl4ai"
		if err := validateContentEndpoint(field, service.BaseURL, service.Timeout); err != nil {
			return err
		}
		mode := service.EffectiveMode()
		if mode != "md" && mode != "crawl" {
			return fmt.Errorf("source %s content.crawl4ai.mode must be md or crawl", sourceID)
		}
		if filter := service.EffectiveFilter(); filter != "raw" && filter != "fit" {
			return fmt.Errorf("source %s content.crawl4ai.filter must be raw or fit", sourceID)
		}
		if err := validateOptionalProxy(field+".proxy", service.Proxy); err != nil {
			return err
		}
		if content.URL.From != "item.link" {
			return fmt.Errorf("source %s crawl4ai currently supports only url.from=item.link", sourceID)
		}
		if transform != "" && transform != "v2ex-topic" {
			return fmt.Errorf("source %s has unsupported content.transform.type %q", sourceID, content.Transform.Type)
		}
		if mode == "crawl" && transform == "" {
			return fmt.Errorf("source %s content.crawl4ai.mode=crawl requires content.transform.type", sourceID)
		}
		if transform == "v2ex-topic" && mode != "crawl" {
			return fmt.Errorf("source %s content.transform.type v2ex-topic requires content.crawl4ai.mode=crawl", sourceID)
		}
	case "derived-rss":
		if content.URL.Regex == "" || content.URL.Template == "" {
			return fmt.Errorf("source %s derived-rss requires url.regex and url.template", sourceID)
		}
		if _, err := regexp.Compile(content.URL.Regex); err != nil {
			return fmt.Errorf("source %s content.url.regex: %w", sourceID, err)
		}
		if _, err := template.New("url").Parse(content.URL.Template); err != nil {
			return fmt.Errorf("source %s content.url.template: %w", sourceID, err)
		}
	default:
		return fmt.Errorf("source %s has unsupported content.type %q", sourceID, content.Type)
	}
	if content.URL.From == "" {
		return fmt.Errorf("source %s content.url.from must not be empty", sourceID)
	}
	return nil
}
