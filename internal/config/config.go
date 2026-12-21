package config

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

const CurrentVersion = 7

type Config struct {
	Admin            AdminConfig                `yaml:"-" json:"-"`
	Version          int                        `yaml:"version"`
	Runtime          RuntimeConfig              `yaml:"runtime"`
	Notifications    NotificationsConfig        `yaml:"notifications" json:"-"`
	Services         ServicesConfig             `yaml:"services"`
	DialogueProfiles map[string]DialogueProfile `yaml:"dialogue_profiles"`
	Defaults         DefaultsConfig             `yaml:"defaults"`
	Sources          []SourceConfig             `yaml:"sources"`
}

type ServicesConfig struct {
	Jev     LLMService            `yaml:"jev"`
	Content ContentServices       `yaml:"content"`
	LLM     map[string]LLMService `yaml:"llm"`
	TTS     map[string]TTSService `yaml:"tts"`
}

type LLMService struct {
	Type    string `yaml:"type"`
	BaseURL string `yaml:"base_url"`
	APIKey  string `yaml:"api_key"`
	Model   string `yaml:"model"`
	Proxy   string `yaml:"proxy"`
	Timeout string `yaml:"timeout"`
}

type DefaultsConfig struct {
	Screening  ScreeningConfig  `yaml:"screening"`
	Schedule   ScheduleConfig   `yaml:"schedule"`
	LLM        []string         `yaml:"llm"`
	Generation GenerationConfig `yaml:"generation"`
	Content    ContentConfig    `yaml:"content"`
	Limits     LimitsConfig     `yaml:"limits"`
	Podcast    PodcastConfig    `yaml:"podcast"`
}

type ScheduleConfig struct {
	Timezone string `yaml:"timezone"`
	Cron     string `yaml:"cron"`
}

var scheduleParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

func (s ScheduleConfig) Parse() (cron.Schedule, error) {
	return scheduleParser.Parse(s.Cron)
}

type GenerationConfig struct {
	TargetDuration  string `yaml:"target_duration" json:"target_duration"`
	PromptTemplate  string `yaml:"prompt_template" json:"prompt_template"`
	DialogueProfile string `yaml:"dialogue_profile" json:"dialogue_profile"`
}

type LimitsConfig struct {
	MaxFeedItemsPerRun  int `yaml:"max_feed_items_per_run"`
	MaxDocumentsPerItem int `yaml:"max_documents_per_item"`
}

type PodcastConfig struct {
	MaxAge string `yaml:"max_age" json:"max_age"`
}

type SourceConfig struct {
	Screening  *ScreeningConfig  `yaml:"screening" json:"screening,omitempty"`
	ID         string            `yaml:"id" json:"id"`
	Name       string            `yaml:"name" json:"name"`
	Enabled    bool              `yaml:"enabled" json:"enabled"`
	Feed       FeedConfig        `yaml:"feed" json:"feed"`
	Schedule   ScheduleConfig    `yaml:"schedule" json:"schedule"`
	Content    *ContentConfig    `yaml:"content" json:"content,omitempty"`
	Generation *GenerationConfig `yaml:"generation" json:"generation,omitempty"`
	LLM        []string          `yaml:"llm" json:"llm,omitempty"`
	Limits     *LimitsConfig     `yaml:"limits" json:"limits,omitempty"`
	Podcast    *PodcastConfig    `yaml:"podcast" json:"podcast,omitempty"`
}

type FeedConfig struct {
	URL string `yaml:"url" json:"url"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := resolveEnvironment(&document); err != nil {
		return nil, err
	}

	var cfg Config
	if err := document.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	cfg.Admin = AdminConfig{TOTPSecret: os.Getenv("RSS_POD_ADMIN_TOTP_SECRET")}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) Validate() error {
	if err := c.Admin.Validate(); err != nil {
		return err
	}
	if err := c.Notifications.Telegram.Validate(); err != nil {
		return err
	}
	if c.Version != CurrentVersion {
		return fmt.Errorf("unsupported config version %d (expected %d)", c.Version, CurrentVersion)
	}
	if err := c.Runtime.validate(); err != nil {
		return err
	}
	if _, err := time.LoadLocation(c.Defaults.Schedule.Timezone); err != nil {
		return fmt.Errorf("defaults.schedule.timezone: %w", err)
	}
	if err := c.validateTTSServices(); err != nil {
		return err
	}
	if len(c.DialogueProfiles) == 0 {
		return errors.New("dialogue_profiles must contain at least one profile")
	}
	for name, profile := range c.DialogueProfiles {
		if err := c.validateDialogueProfile(name, profile); err != nil {
			return err
		}
	}
	if err := c.validateGeneration("defaults.generation", c.Defaults.Generation); err != nil {
		return err
	}
	if c.Defaults.Limits.MaxFeedItemsPerRun < 1 || c.Defaults.Limits.MaxDocumentsPerItem < 1 {
		return errors.New("defaults limits must be positive")
	}
	if maxAge, err := time.ParseDuration(c.Defaults.Podcast.MaxAge); err != nil || maxAge <= 0 {
		return errors.New("defaults.podcast.max_age must be a positive duration")
	}
	if err := c.validateLLMReferences("defaults.llm", c.Defaults.LLM); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(c.Sources))
	for i, source := range c.Sources {
		if source.ID == "" || source.Name == "" {
			return fmt.Errorf("sources[%d] id and name must not be empty", i)
		}
		if _, ok := seen[source.ID]; ok {
			return fmt.Errorf("duplicate source id %q", source.ID)
		}
		seen[source.ID] = struct{}{}
		if err := c.validateSource(source); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateSource(source SourceConfig) error {
	if _, err := source.Schedule.Parse(); err != nil {
		return fmt.Errorf("source %s schedule.cron: %w", source.ID, err)
	}
	if err := validateURL("source "+source.ID+" feed.url", source.Feed.URL); err != nil {
		return err
	}
	if source.Enabled {
		if err := validateContent(source.ID, c.EffectiveContent(source), c.Services.Content); err != nil {
			return err
		}
	}
	if len(source.LLM) > 0 {
		if err := c.validateLLMReferences("source "+source.ID+" llm", source.LLM); err != nil {
			return err
		}
	}
	if source.Enabled {
		for _, name := range c.EffectiveLLM(source) {
			if err := validateOptionalProxy("services.llm "+name+" proxy", c.Services.LLM[name].Proxy); err != nil {
				return err
			}
		}
	}
	if err := c.validateGeneration("source "+source.ID+" generation", c.EffectiveGeneration(source)); err != nil {
		return err
	}
	if source.Enabled {
		if err := c.validateScreening("source "+source.ID+" screening", c.EffectiveScreening(source)); err != nil {
			return err
		}
	}
	if source.Podcast != nil {
		if maxAge, err := time.ParseDuration(c.EffectivePodcast(source).MaxAge); err != nil || maxAge <= 0 {
			return fmt.Errorf("source %s podcast.max_age must be a positive duration", source.ID)
		}
	}
	return nil
}

func (c *Config) validateGeneration(field string, generation GenerationConfig) error {
	if strings.TrimSpace(generation.TargetDuration) == "" {
		return fmt.Errorf("%s.target_duration must not be empty", field)
	}
	if strings.TrimSpace(generation.PromptTemplate) == "" {
		return fmt.Errorf("%s.prompt_template must not be empty", field)
	}
	if strings.TrimSpace(generation.DialogueProfile) == "" {
		return fmt.Errorf("%s.dialogue_profile must not be empty", field)
	}
	if _, ok := c.DialogueProfiles[generation.DialogueProfile]; !ok {
		return fmt.Errorf("%s references unknown dialogue profile %q", field, generation.DialogueProfile)
	}
	return nil
}

func validateOptionalProxy(field, value string) error {
	value = strings.TrimSpace(value)
	if value != "" && !isAbsoluteURL(value) {
		return fmt.Errorf("%s must be empty or an absolute URL", field)
	}
	return nil
}

func (c *Config) validateLLMReferences(field string, names []string) error {
	if len(names) == 0 {
		return fmt.Errorf("%s must contain at least one service", field)
	}
	for _, name := range names {
		if _, ok := c.Services.LLM[name]; !ok {
			return fmt.Errorf("%s references unknown service %q", field, name)
		}
	}
	return nil
}

func isAbsoluteURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme != "" && u.Host != ""
}

func validateURL(field, value string) error {
	if !isAbsoluteURL(value) {
		return fmt.Errorf("%s must be an absolute URL", field)
	}
	return nil
}

func (c *Config) Source(id string) (SourceConfig, bool) {
	for _, source := range c.Sources {
		if source.ID == id {
			return source, true
		}
	}
	return SourceConfig{}, false
}

func (c *Config) EffectiveGeneration(source SourceConfig) GenerationConfig {
	defaults := c.Defaults.Generation
	if source.Generation == nil {
		return defaults
	}
	return GenerationConfig{
		TargetDuration:  cmp.Or(source.Generation.TargetDuration, defaults.TargetDuration),
		PromptTemplate:  cmp.Or(source.Generation.PromptTemplate, defaults.PromptTemplate),
		DialogueProfile: cmp.Or(source.Generation.DialogueProfile, defaults.DialogueProfile),
	}
}

func (c *Config) EffectiveLLM(source SourceConfig) []string {
	if len(source.LLM) > 0 {
		return source.LLM
	}
	return c.Defaults.LLM
}

func (c *Config) EffectiveLimits(source SourceConfig) LimitsConfig {
	result := c.Defaults.Limits
	if source.Limits == nil {
		return result
	}
	if source.Limits.MaxFeedItemsPerRun > 0 {
		result.MaxFeedItemsPerRun = source.Limits.MaxFeedItemsPerRun
	}
	if source.Limits.MaxDocumentsPerItem > 0 {
		result.MaxDocumentsPerItem = source.Limits.MaxDocumentsPerItem
	}
	return result
}

func (c *Config) EffectivePodcast(source SourceConfig) PodcastConfig {
	result := c.Defaults.Podcast
	if source.Podcast != nil && source.Podcast.MaxAge != "" {
		result.MaxAge = source.Podcast.MaxAge
	}
	return result
}
