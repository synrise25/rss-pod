package config

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type ScreeningJevConfig struct {
	SkipThreshold *float64 `yaml:"skip_threshold" json:"skip_threshold,omitempty"`
}

func (c ScreeningJevConfig) Threshold() float64 {
	if c.SkipThreshold != nil {
		return *c.SkipThreshold
	}
	return 0.7
}

type ScreeningConfig struct {
	Services     []string           `yaml:"services" json:"services,omitempty"`
	Jev          ScreeningJevConfig `yaml:"jev" json:"jev"`
	Enabled      *bool              `yaml:"enabled" json:"enabled,omitempty"`
	Instructions *string            `yaml:"instructions" json:"instructions,omitempty"`
}

// Reject obsolete screening keys rather than silently inheriting another service chain.
func (c *ScreeningConfig) UnmarshalYAML(node *yaml.Node) error {
	type plain ScreeningConfig
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == "llm" {
			return fmt.Errorf("screening.llm is no longer supported; use screening.services with llm.<name> references")
		}
	}
	return node.Decode((*plain)(c))
}

func (c ScreeningConfig) IsEnabled() bool { return c.Enabled != nil && *c.Enabled }

// EffectiveScreening merges individual fields; explicit false and empty instructions override defaults.
func (c *Config) EffectiveScreening(source SourceConfig) ScreeningConfig {
	result := c.Defaults.Screening
	override := source.Screening
	if override == nil {
		return result
	}
	result.Enabled = cmp.Or(override.Enabled, result.Enabled)
	result.Instructions = cmp.Or(override.Instructions, result.Instructions)
	result.Jev.SkipThreshold = cmp.Or(override.Jev.SkipThreshold, result.Jev.SkipThreshold)
	if override.Services != nil {
		result.Services = override.Services
	}
	return result
}

func (c *Config) validateScreening(field string, screening ScreeningConfig) error {
	if !screening.IsEnabled() {
		return nil
	}
	threshold := screening.Jev.Threshold()
	if !(threshold > 0 && threshold <= 1) {
		return fmt.Errorf("%s.jev.skip_threshold must be in (0, 1]", field)
	}
	refs := screening.Services
	if len(refs) == 0 {
		return fmt.Errorf("%s requires at least one service", field)
	}
	seen := map[string]bool{}
	for _, ref := range refs {
		if seen[ref] {
			return fmt.Errorf("%s: duplicate service %q", field, ref)
		}
		seen[ref] = true
		var service LLMService
		switch {
		case ref == "jev":
			service = c.Services.Jev
		case strings.HasPrefix(ref, "llm."):
			name := strings.TrimPrefix(ref, "llm.")
			var ok bool
			service, ok = c.Services.LLM[name]
			if !ok {
				return fmt.Errorf("%s: unknown service %q", field, ref)
			}
			if service.Type != "openai_compatible" {
				return fmt.Errorf("%s: service %s requires openai_compatible type", field, ref)
			}
		default:
			return fmt.Errorf("%s: unknown service %q; use jev or llm.<name>", field, ref)
		}
		if strings.TrimSpace(service.Model) == "" {
			return fmt.Errorf("%s: service %s requires a model", field, ref)
		}
		if err := validateURL(field+" service "+ref+" base_url", service.BaseURL); err != nil {
			return err
		}
		if d, err := time.ParseDuration(service.Timeout); err != nil || d <= 0 {
			return fmt.Errorf("%s: service %s timeout must be a positive duration", field, ref)
		}
		if err := validateOptionalProxy(field+" service "+ref+" proxy", service.Proxy); err != nil {
			return err
		}
	}
	return nil
}
