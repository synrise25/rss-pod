package checker

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/edgetts"
	"github.com/synrise25/rss-pod/internal/tts"
)

func checkTTS(ctx context.Context, cfg *config.Config) (string, error) {
	used := make(map[string]struct{})
	for _, source := range cfg.Sources {
		if source.Enabled {
			used[cfg.EffectiveGeneration(source).DialogueProfile] = struct{}{}
		}
	}
	if len(used) == 0 {
		return "not used", nil
	}
	profileNames := slices.Sorted(maps.Keys(used))
	for _, profileName := range profileNames {
		dialogue, ok := cfg.DialogueProfiles[profileName]
		if !ok || len(dialogue.Speakers) == 0 {
			return "", fmt.Errorf("profile %q has no speakers", profileName)
		}
		voices := make([]config.SpeakerVoice, len(dialogue.Speakers))
		for i, speaker := range dialogue.Speakers {
			voice, err := config.ParseSpeakerVoice(speaker.Voice)
			if err != nil {
				return "", fmt.Errorf("profile %s voice for %s: %w", profileName, speaker.ID, err)
			}
			voices[i] = voice
		}
		if voices[0].IsMultiTalker() {
			service := cfg.Services.TTS[voices[0].Service]
			turns := make([]tts.MultiTalkerTurn, len(voices))
			for i, voice := range voices {
				turns[i] = tts.MultiTalkerTurn{Speaker: voice.Talker, Text: dialogue.Speakers[i].Name + "，播客服务检查。"}
			}
			if _, err := tts.SynthesizeAzureMultiTalker(ctx, service, voices[0].Voice, turns); err != nil {
				return "", fmt.Errorf("profile %s MultiTalker voice: %w", profileName, err)
			}
			continue
		}
		for i, speaker := range dialogue.Speakers {
			voice := voices[i]
			service := cfg.Services.TTS[voice.Service]
			switch voice.Service {
			case config.EdgeTTSServiceName:
				if err := checkEdgeTTSVoice(ctx, profileName, service, dialogue, speaker.ID, voice.Voice); err != nil {
					return "", err
				}
			case config.AzureTTSServiceName:
				if _, err := tts.SynthesizeAzure(ctx, service, voice.Voice, "播客服务检查。"); err != nil {
					return "", fmt.Errorf("profile %s voice for %s: %w", profileName, speaker.ID, err)
				}
			default:
				return "", fmt.Errorf("profile %s voice for %s uses unsupported TTS service %q", profileName, speaker.ID, voice.Service)
			}
		}
	}
	return strings.Join(profileNames, ", ") + " voices and synthesis OK", nil
}

func checkEdgeTTSVoice(ctx context.Context, profileName string, service config.TTSService, dialogue config.DialogueProfile, speakerID, voiceName string) error {
	voices, err := edgetts.ListVoices(ctx, service.Proxy)
	if err != nil {
		return fmt.Errorf("profile %s service %s list voices: %w", profileName, config.EdgeTTSServiceName, err)
	}
	if !slices.ContainsFunc(voices, func(v edgetts.Voice) bool { return v.ShortName == voiceName }) {
		return fmt.Errorf("profile %s voice for %s not found: %s", profileName, speakerID, voiceName)
	}
	if _, err := tts.SynthesizeEdge(ctx, service, dialogue, voiceName, "播客服务检查。"); err != nil {
		return fmt.Errorf("profile %s voice for %s: %w", profileName, speakerID, err)
	}
	return nil
}
