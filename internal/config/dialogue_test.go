package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRejectsUnknownTTSService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := strings.Replace(minimalConfig, "tts: {edge:", "tts: {chrome:", 1)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), `unsupported service "chrome"`) {
		t.Fatalf("Load() error = %v, want unsupported chrome service", err)
	}
}

func TestLoadRejectsInvalidTTSTimeouts(t *testing.T) {
	for _, test := range []struct {
		field string
		old   string
		new   string
	}{
		{field: "connect_timeout", old: "connect_timeout: 1s", new: "connect_timeout: 0s"},
		{field: "receive_timeout", old: "receive_timeout: 2s", new: "receive_timeout: invalid"},
	} {
		t.Run(test.field, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			data := strings.Replace(minimalConfig, test.old, test.new, 1)
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), test.field) {
				t.Fatalf("Load() error = %v, want %s validation error", err, test.field)
			}
		})
	}
}

func TestValidateAzureTTSEndpoint(t *testing.T) {
	service := TTSService{
		Endpoint:       "https://southeastasia.tts.speech.microsoft.com/cognitiveservices/v1",
		APIKey:         "speech-key",
		OutputFormat:   "audio-24khz-48kbitrate-mono-mp3",
		ConnectTimeout: "1s",
		ReceiveTimeout: "2s",
	}
	cfg := Config{Services: ServicesConfig{TTS: map[string]TTSService{AzureTTSServiceName: service}}}
	if err := cfg.validateTTSServices(); err != nil {
		t.Fatalf("valid Azure endpoint rejected: %v", err)
	}
	service.Endpoint = "https://southeastasia.api.cognitive.microsoft.com/"
	cfg.Services.TTS[AzureTTSServiceName] = service
	if err := cfg.validateTTSServices(); err == nil || !strings.Contains(err.Error(), "/cognitiveservices/v1") {
		t.Fatalf("generic Cognitive Services endpoint error = %v", err)
	}
}

func TestParseSpeakerVoiceSplitsOnlyServicePrefix(t *testing.T) {
	voice, err := ParseSpeakerVoice("azure:zh-CN-Xiaoxiao2:DragonHDFlashLatestNeural")
	if err != nil {
		t.Fatal(err)
	}
	if voice.Service != "azure" || voice.Voice != "zh-CN-Xiaoxiao2:DragonHDFlashLatestNeural" || voice.Talker != "" {
		t.Fatalf("ParseSpeakerVoice() = %#v", voice)
	}
	for _, value := range []string{"", "edge", ":voice", "edge:"} {
		if _, err := ParseSpeakerVoice(value); err == nil {
			t.Errorf("ParseSpeakerVoice(%q) unexpectedly succeeded", value)
		}
	}
}

func TestParseSpeakerVoiceMultiTalker(t *testing.T) {
	voice, err := ParseSpeakerVoice("azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:xiaochen")
	if err != nil {
		t.Fatal(err)
	}
	if voice.Service != "azure" || voice.Voice != "zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural" || voice.Talker != "xiaochen" || !voice.IsMultiTalker() {
		t.Fatalf("ParseSpeakerVoice() = %#v", voice)
	}
	for _, value := range []string{
		"azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural",
		"edge:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:xiaochen",
		"azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:bad talker",
	} {
		if _, err := ParseSpeakerVoice(value); err == nil {
			t.Errorf("ParseSpeakerVoice(%q) unexpectedly succeeded", value)
		}
	}
}

func TestValidateDialogueProfileAllowsMixedTTS(t *testing.T) {
	cfg := Config{Services: ServicesConfig{TTS: map[string]TTSService{
		EdgeTTSServiceName:  {},
		AzureTTSServiceName: {},
	}}}
	profile := DialogueProfile{
		Rate: "+0%", Volume: "+0%", Pitch: "+0Hz",
		Speakers: []SpeakerConfig{
			{ID: "host", Name: "Host", Role: "Host role", Voice: "edge:voice-a"},
			{ID: "guest", Name: "Guest", Role: "Guest role", Voice: "azure:voice:b"},
		},
	}
	if err := cfg.validateDialogueProfile("mixed", profile); err != nil {
		t.Fatalf("mixed TTS profile rejected: %v", err)
	}
}

func TestValidateDialogueProfileMultiTalker(t *testing.T) {
	cfg := Config{Services: ServicesConfig{TTS: map[string]TTSService{AzureTTSServiceName: {}}}}
	valid := DialogueProfile{
		Rate: "+0%", Volume: "+0%", Pitch: "+0Hz",
		Speakers: []SpeakerConfig{
			{ID: "host", Name: "Host", Role: "Host role", Voice: "azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:xiaochen"},
			{ID: "guest", Name: "Guest", Role: "Guest role", Voice: "azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:yunhan"},
		},
	}
	if err := cfg.validateDialogueProfile("multi", valid); err != nil {
		t.Fatalf("valid MultiTalker profile rejected: %v", err)
	}

	tests := []struct {
		name  string
		voice string
	}{
		{name: "mixed", voice: "azure:zh-CN-Xiaoxiao2:DragonHDFlashLatestNeural"},
		{name: "different-model", voice: "azure:en-US-MultiTalker-Ava-Andrew:DragonHDLatestNeural:andrew"},
		{name: "duplicate-talker", voice: "azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:xiaochen"},
		{name: "unknown-talker", voice: "azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:other"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			profile := valid
			profile.Speakers = append([]SpeakerConfig(nil), valid.Speakers...)
			profile.Speakers[1].Voice = test.voice
			if err := cfg.validateDialogueProfile("multi", profile); err == nil {
				t.Fatal("invalid MultiTalker profile unexpectedly accepted")
			}
		})
	}
}
