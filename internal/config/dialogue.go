package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	EdgeTTSServiceName  = "edge"
	AzureTTSServiceName = "azure"
)

type TTSService struct {
	Proxy          string `yaml:"proxy"`
	ConnectTimeout string `yaml:"connect_timeout"`
	ReceiveTimeout string `yaml:"receive_timeout"`
	Endpoint       string `yaml:"endpoint"`
	Region         string `yaml:"region"`
	APIKey         string `yaml:"api_key"`
	OutputFormat   string `yaml:"output_format"`
}

func (c TTSService) AzureEndpoint() string {
	if endpoint := strings.TrimSpace(c.Endpoint); endpoint != "" {
		return endpoint
	}
	return fmt.Sprintf("https://%s.tts.speech.microsoft.com/cognitiveservices/v1", strings.TrimSpace(c.Region))
}

type DialogueProfile struct {
	Rate     string          `yaml:"rate" json:"rate"`
	Volume   string          `yaml:"volume" json:"volume"`
	Pitch    string          `yaml:"pitch" json:"pitch"`
	Speakers []SpeakerConfig `yaml:"speakers" json:"speakers"`
}

type SpeakerConfig struct {
	ID    string `yaml:"id" json:"id"`
	Name  string `yaml:"name" json:"name"`
	Role  string `yaml:"role" json:"role"`
	Voice string `yaml:"voice" json:"voice"`
}

type SpeakerVoice struct {
	Service string
	Voice   string
	Talker  string
}

func (v SpeakerVoice) IsMultiTalker() bool {
	return v.Talker != ""
}

func ParseSpeakerVoice(value string) (SpeakerVoice, error) {
	service, voice, _ := strings.Cut(value, ":")
	result := SpeakerVoice{Service: strings.TrimSpace(service), Voice: strings.TrimSpace(voice)}
	if result.Service == "" || result.Voice == "" {
		return SpeakerVoice{}, errors.New("must use service:voice format")
	}
	if !strings.Contains(strings.ToLower(result.Voice), "multitalker") {
		return result, nil
	}
	if result.Service != AzureTTSServiceName {
		return SpeakerVoice{}, errors.New("MultiTalker voices require the azure service")
	}
	talkerSeparator := strings.LastIndexByte(result.Voice, ':')
	if talkerSeparator <= 0 || talkerSeparator == len(result.Voice)-1 || !strings.Contains(result.Voice[:talkerSeparator], ":") {
		return SpeakerVoice{}, errors.New("MultiTalker voice must use service:voice:talker format")
	}
	result.Talker = strings.TrimSpace(result.Voice[talkerSeparator+1:])
	result.Voice = strings.TrimSpace(result.Voice[:talkerSeparator])
	if result.Voice == "" || !validTalkerID.MatchString(result.Talker) {
		return SpeakerVoice{}, errors.New("MultiTalker voice contains an invalid talker")
	}
	return result, nil
}

var validTalkerID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

func multiTalkerNames(voice string) []string {
	_, value, found := strings.Cut(strings.ToLower(voice), "multitalker-")
	if !found {
		return nil
	}
	value, _, _ = strings.Cut(value, ":")
	parts := strings.Split(value, "-")
	if len(parts) < 2 {
		return nil
	}
	return parts
}

func (c *Config) validateTTSServices() error {
	used := make(map[string]bool)
	for _, source := range c.Sources {
		if !source.Enabled {
			continue
		}
		profileName := c.EffectiveGeneration(source).DialogueProfile
		profile := c.DialogueProfiles[profileName]
		for i, speaker := range profile.Speakers {
			voice, err := ParseSpeakerVoice(speaker.Voice)
			if err != nil {
				return fmt.Errorf("dialogue_profiles.%s.speakers[%d].voice %w", profileName, i, err)
			}
			used[voice.Service] = true
		}
	}
	if len(c.Services.TTS) == 0 {
		return errors.New("services.tts must contain at least one service")
	}
	for name, service := range c.Services.TTS {
		switch name {
		case EdgeTTSServiceName:
		case AzureTTSServiceName:
			if used[name] && strings.TrimSpace(service.APIKey) == "" {
				return errors.New("services.tts azure api_key must not be empty")
			}
			if used[name] && strings.TrimSpace(service.Endpoint) == "" && strings.TrimSpace(service.Region) == "" {
				return errors.New("services.tts azure region must not be empty when endpoint is not set")
			}
			if strings.TrimSpace(service.Endpoint) != "" {
				if err := validateURL("services.tts azure endpoint", service.Endpoint); err != nil {
					return err
				}
				endpoint, _ := url.Parse(service.Endpoint)
				if strings.TrimRight(endpoint.Path, "/") != "/cognitiveservices/v1" {
					return errors.New("services.tts azure endpoint must be the complete Speech synthesis endpoint ending in /cognitiveservices/v1")
				}
			}
			if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(service.OutputFormat)), "-mp3") {
				return errors.New("services.tts azure output_format must be an MP3 format")
			}
		default:
			return fmt.Errorf("services.tts contains unsupported service %q; supported services are %q and %q", name, EdgeTTSServiceName, AzureTTSServiceName)
		}
		if err := validateOptionalProxy("services.tts "+name+" proxy", service.Proxy); err != nil {
			return err
		}
		for _, timeoutConfig := range []struct {
			field string
			value string
		}{
			{field: "connect_timeout", value: service.ConnectTimeout},
			{field: "receive_timeout", value: service.ReceiveTimeout},
		} {
			timeout, err := time.ParseDuration(timeoutConfig.value)
			if err != nil || timeout <= 0 {
				return fmt.Errorf("services.tts %s %s must be a positive duration", name, timeoutConfig.field)
			}
		}
	}
	return nil
}

func (c *Config) validateDialogueProfile(name string, profile DialogueProfile) error {
	field := "dialogue_profiles." + name
	if strings.TrimSpace(name) == "" {
		return errors.New("dialogue profile name must not be empty")
	}
	if profile.Rate == "" || profile.Volume == "" || profile.Pitch == "" {
		return fmt.Errorf("%s rate, volume and pitch must not be empty", field)
	}
	if len(profile.Speakers) < 1 {
		return fmt.Errorf("%s.speakers must contain at least one speaker", field)
	}
	seen := make(map[string]struct{}, len(profile.Speakers))
	var voices []SpeakerVoice
	for i, speaker := range profile.Speakers {
		if strings.TrimSpace(speaker.ID) == "" || strings.TrimSpace(speaker.Name) == "" ||
			strings.TrimSpace(speaker.Role) == "" || strings.TrimSpace(speaker.Voice) == "" {
			return fmt.Errorf("%s.speakers[%d] id, name, role and voice must not be empty", field, i)
		}
		if _, ok := seen[speaker.ID]; ok {
			return fmt.Errorf("%s contains duplicate speaker id %q", field, speaker.ID)
		}
		voice, err := ParseSpeakerVoice(speaker.Voice)
		if err != nil {
			return fmt.Errorf("%s.speakers[%d].voice %w", field, i, err)
		}
		if _, ok := c.Services.TTS[voice.Service]; !ok {
			return fmt.Errorf("%s.speakers[%d].voice references unknown TTS service %q", field, i, voice.Service)
		}
		voices = append(voices, voice)
		seen[speaker.ID] = struct{}{}
	}
	if err := validateMultiTalkerProfile(voices); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	return nil
}

func validateMultiTalkerProfile(voices []SpeakerVoice) error {
	var model string
	talkers := make(map[string]struct{})
	for _, voice := range voices {
		if !voice.IsMultiTalker() {
			continue
		}
		if model == "" {
			model = voice.Voice
		} else if !strings.EqualFold(model, voice.Voice) {
			return errors.New("all speakers in a MultiTalker profile must use the same voice model")
		}
		talker := strings.ToLower(voice.Talker)
		if _, exists := talkers[talker]; exists {
			return fmt.Errorf("MultiTalker talker %q is assigned more than once", voice.Talker)
		}
		talkers[talker] = struct{}{}
	}
	if len(talkers) == 0 {
		return nil
	}
	if len(talkers) != len(voices) {
		return errors.New("MultiTalker and single-talker voices cannot be mixed in one profile")
	}
	if len(talkers) < 2 {
		return errors.New("a MultiTalker profile requires at least two speakers")
	}
	allowed := multiTalkerNames(model)
	if len(allowed) == 0 {
		return nil
	}
	for talker := range talkers {
		if !slices.Contains(allowed, talker) {
			return fmt.Errorf("talker %q is not part of MultiTalker voice %q", talker, model)
		}
	}
	return nil
}
