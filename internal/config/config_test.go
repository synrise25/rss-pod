package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

func TestLoadExampleWithOnlyRSSAndEdgeEnabled(t *testing.T) {
	environment, err := godotenv.Read(filepath.Join("..", "..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range environment {
		t.Setenv(name, value)
	}
	t.Setenv("AZURE_SPEECH_KEY", "")
	t.Setenv("AZURE_SPEECH_REGION", "")
	data, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), "enabled: false\n    feed:", "enabled: true\n    feed:", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("unused Crawl4AI and Azure credentials should not prevent startup: %v", err)
	}
	if !cfg.Sources[0].Enabled || cfg.Sources[1].Enabled {
		t.Fatal("expected only the first RSS source to be enabled")
	}
	cfg.Sources[1].Enabled = true
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "azure api_key") {
		t.Fatalf("enabled Azure profile must require credentials: %v", err)
	}
	azure := cfg.Services.TTS[AzureTTSServiceName]
	azure.APIKey, azure.Region = "test-key", "southeastasia"
	cfg.Services.TTS[AzureTTSServiceName] = azure
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "crawl4ai.base_url") {
		t.Fatalf("enabled Crawl4AI source must require an endpoint: %v", err)
	}
	cfg.Services.Content.Crawl4AI.BaseURL = "https://crawl4ai.example.com"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("configured enabled source rejected: %v", err)
	}
}

func TestScreeningValidationOnlyUsesEnabledSources(t *testing.T) {
	for _, tc := range []struct {
		name      string
		data      string
		wantError bool
	}{
		{name: "disabled source", data: strings.Replace(minimalConfig, "enabled: true", "enabled: false", 1)},
		{name: "source disables inherited screening", data: strings.Replace(minimalConfig, "  - id: test\n", "  - id: test\n    screening: {enabled: false}\n", 1)},
		{name: "enabled source inherits invalid screening", data: minimalConfig, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := strings.Replace(tc.data, "defaults:\n", "defaults:\n  screening: {enabled: true, services: [jev]}\n", 1)
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if tc.wantError && (err == nil || !strings.Contains(err.Error(), "jev requires a model")) || !tc.wantError && err != nil {
				t.Fatalf("Load() error = %v, want error: %v", err, tc.wantError)
			}
		})
	}
}

func TestValidateOnlyEffectiveServiceProxies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(minimalConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Services.Content.Jina = JinaService{BaseURL: "https://jina.example.com", Proxy: "invalid-proxy"}
	cfg.Services.Content.Crawl4AI = Crawl4AIService{Proxy: "invalid-proxy"}
	cfg.Services.LLM["unused"] = LLMService{Proxy: "invalid-proxy"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("unused service proxies prevented startup: %v", err)
	}
	cfg.Defaults.Content = ContentConfig{Type: "jina", URL: URLMappingConfig{From: "item.link"}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "content.jina.proxy") {
		t.Fatalf("enabled source must validate its inherited Jina proxy: %v", err)
	}
	proxy := ""
	cfg.Sources[0].Content = &ContentConfig{Type: "jina", URL: URLMappingConfig{From: "item.link"}, Jina: JinaContentConfig{Proxy: &proxy}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid source proxy override should replace unused default: %v", err)
	}
	service := cfg.Services.LLM["one"]
	service.Proxy = "invalid-proxy"
	cfg.Services.LLM["one"] = service
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "services.llm one proxy") {
		t.Fatalf("enabled generation service must validate its proxy: %v", err)
	}
}

func TestValidateMalformedActiveVoiceHasProfileContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := strings.Replace(minimalConfig, "edge:voice-a", "invalid-voice", 1)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "dialogue_profiles.default.speakers[0].voice") {
		t.Fatalf("missing voice error context: %v", err)
	}
}

func TestLoadCurrentConfig(t *testing.T) {
	t.Setenv("DATABASE_HOST", "127.0.0.1")
	t.Setenv("DATABASE_USER", "rsspod")
	t.Setenv("DATABASE_PASSWORD", "secret")
	t.Setenv("S3_ENDPOINT", "http://127.0.0.1:9000")
	t.Setenv("S3_ACCESS_KEY_ID", "access")
	t.Setenv("S3_SECRET_ACCESS_KEY", "secret")
	t.Setenv("PUBLIC_MEDIA_BASE_URL", "http://127.0.0.1:9000/rsspod-media")
	t.Setenv("JINA_API_KEY", "")
	t.Setenv("JINA_PROXY", "")
	t.Setenv("CRAWL4AI_BASE_URL", "http://127.0.0.1:11235")
	t.Setenv("CRAWL4AI_API_TOKEN", "")
	t.Setenv("CRAWL4AI_PROXY", "")
	t.Setenv("LLM_DEEPSEEK_BASE_URL", "http://127.0.0.1:8080/v1")
	t.Setenv("LLM_DEEPSEEK_API_KEY", "secret")
	t.Setenv("LLM_DEEPSEEK_MODEL", "model-a")
	t.Setenv("LLM_DEEPSEEK_PROXY", "")
	t.Setenv("LLM_GEMINI_BASE_URL", "http://127.0.0.1:8081/v1")
	t.Setenv("LLM_GEMINI_API_KEY", "secret")
	t.Setenv("LLM_GEMINI_MODEL", "model-b")
	t.Setenv("LLM_GEMINI_PROXY", "")
	t.Setenv("JEV_BASE_URL", "http://127.0.0.1:8082/v1")
	t.Setenv("JEV_API_KEY", "test-jev-key")
	t.Setenv("JEV_MODEL", "test-jev-model")
	t.Setenv("EDGE_TTS_PROXY", "")
	t.Setenv("AZURE_SPEECH_REGION", "southeastasia")
	t.Setenv("AZURE_SPEECH_KEY", "speech-key")
	t.Setenv("AZURE_SPEECH_PROXY", "")

	path := filepath.Join("..", "..", "config.example.yaml")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := cfg.Services.Jev; got.BaseURL != "http://127.0.0.1:8082/v1" || got.APIKey != "test-jev-key" || got.Model != "test-jev-model" || got.Timeout != "30s" {
		t.Fatal("Jev connection settings must resolve from environment and timeout must remain 30s in YAML")
	}
	if cfg.Defaults.Content.Type != "rss-item" {
		t.Fatalf("default content type = %q", cfg.Defaults.Content.Type)
	}
	if got := cfg.Services.Content.Crawl4AI; got.EffectiveMode() != "md" || got.EffectiveFilter() != "fit" {
		t.Fatalf("Crawl4AI service = %#v", got)
	}
	zhihu, ok := cfg.Source("zhihu-topic")
	if !ok || zhihu.Content == nil || zhihu.Content.Type != "derived-rss" {
		t.Fatalf("zhihu content was not decoded: %#v", zhihu.Content)
	}
	v2ex, ok := cfg.Source("v2ex-hot")
	if !ok {
		t.Fatal("v2ex source not found")
	}
	if got := cfg.EffectiveGeneration(v2ex); got.TargetDuration != "3m" || got.PromptTemplate == "" || got.DialogueProfile != "v2ex-commentary" {
		t.Fatalf("effective generation = %#v", got)
	}
	if got := cfg.DialogueProfiles[cfg.EffectiveGeneration(v2ex).DialogueProfile].Speakers[0]; got.Name != "小雅" || !strings.Contains(got.Role, "科技播客主持人") || got.Voice != "azure:zh-CN-Multitalker-Xiaochen-Yunhan:DragonHDLatestNeural:xiaochen" {
		t.Fatalf("v2ex speaker = %#v", got)
	}
	if got := cfg.DialogueProfiles[cfg.EffectiveGeneration(zhihu).DialogueProfile].Speakers[0]; got.Name != "小雅" || !strings.Contains(got.Role, "中文互联网观察") {
		t.Fatalf("zhihu speaker = %#v", got)
	}
	if got := cfg.DialogueProfiles[cfg.Defaults.Generation.DialogueProfile]; cfg.Defaults.Generation.DialogueProfile != "general-dialogue" || !strings.HasPrefix(got.Speakers[0].Voice, "edge:") || !strings.Contains(got.Speakers[0].Role, "普通听众") {
		t.Fatalf("default dialogue profile = %#v", got)
	}
	if got := cfg.Services.TTS[EdgeTTSServiceName]; got.ConnectTimeout != "20s" || got.ReceiveTimeout != "120s" {
		t.Fatalf("edge TTS timeouts = %#v", got)
	}
	if got := cfg.Services.TTS[AzureTTSServiceName]; got.AzureEndpoint() != "https://southeastasia.tts.speech.microsoft.com/cognitiveservices/v1" || got.OutputFormat != "audio-24khz-48kbitrate-mono-mp3" {
		t.Fatalf("azure TTS service = %#v", got)
	}
	if v2ex.Content == nil || v2ex.Content.Crawl4AI.EffectiveService(cfg.Services.Content.Crawl4AI).EffectiveMode() != "crawl" || v2ex.Content.Transform.Type != "v2ex-topic" {
		t.Fatalf("v2ex content = %#v", v2ex.Content)
	}
	if got := cfg.EffectiveLimits(v2ex).MaxDocumentsPerItem; got != 20 {
		t.Fatalf("effective max documents = %d", got)
	}
	if got := cfg.EffectivePodcast(v2ex).MaxAge; got != "72h" {
		t.Fatalf("effective podcast max age = %q", got)
	}
}

func TestLoadDoesNotInterpolateEnvironmentIntoYAML(t *testing.T) {
	t.Setenv("TEST_PASSWORD", "colon: # still a scalar")
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := strings.ReplaceAll(minimalConfig, "PASSWORD", "env://TEST_PASSWORD")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Runtime.Database.Password != "colon: # still a scalar" {
		t.Fatalf("password = %q", cfg.Runtime.Database.Password)
	}
}

func TestHTTPManagementAddressDefaultsToLoopback(t *testing.T) {
	if got := (HTTPConfig{}).ManagementAddress(); got != "127.0.0.1:8081" {
		t.Fatalf("ManagementAddress() = %q, want 127.0.0.1:8081", got)
	}
}

func TestValidateLoopbackListen(t *testing.T) {
	for _, address := range []string{"127.0.0.1:8081", "127.10.20.30:9000", "localhost:8081", "[::1]:8081"} {
		if err := validateLoopbackListen(address); err != nil {
			t.Errorf("validateLoopbackListen(%q) error = %v", address, err)
		}
	}
	for _, address := range []string{":8081", "0.0.0.0:8081", "192.168.1.2:8081", "[::]:8081", "localhost:0"} {
		if err := validateLoopbackListen(address); err == nil {
			t.Errorf("validateLoopbackListen(%q) unexpectedly succeeded", address)
		}
	}
}

func TestValidateOptionalProxy(t *testing.T) {
	for _, value := range []string{"", "   ", "http://127.0.0.1:4090", "  socks5://localhost:1080  "} {
		if err := validateOptionalProxy("proxy", value); err != nil {
			t.Errorf("validateOptionalProxy(%q) error = %v", value, err)
		}
	}
	for _, value := range []string{"localhost:4090", "://broken"} {
		if err := validateOptionalProxy("proxy", value); err == nil {
			t.Errorf("validateOptionalProxy(%q) unexpectedly succeeded", value)
		}
	}
}

func TestRuntimeTimeoutDefaults(t *testing.T) {
	jobTimeout, err := (JobsConfig{}).TimeoutDuration()
	if err != nil {
		t.Fatal(err)
	}
	if jobTimeout != DefaultJobTimeout {
		t.Fatalf("default job timeout = %s, want %s", jobTimeout, DefaultJobTimeout)
	}
	jobFetchPollInterval, err := (JobsConfig{}).FetchPollIntervalDuration()
	if err != nil {
		t.Fatal(err)
	}
	if jobFetchPollInterval != DefaultJobFetchPollInterval {
		t.Fatalf("default job fetch poll interval = %s, want %s", jobFetchPollInterval, DefaultJobFetchPollInterval)
	}

	storageTimeout, err := (StorageConfig{}).TimeoutDuration()
	if err != nil {
		t.Fatal(err)
	}
	if storageTimeout != DefaultStorageOperationTimeout {
		t.Fatalf("default storage timeout = %s, want %s", storageTimeout, DefaultStorageOperationTimeout)
	}
}

func TestRuntimeTimeoutValidation(t *testing.T) {
	for _, value := range []string{"0s", "-1s", "invalid"} {
		if _, err := (JobsConfig{Timeout: value}).TimeoutDuration(); err == nil {
			t.Errorf("JobsConfig timeout %q unexpectedly succeeded", value)
		}
		if _, err := (JobsConfig{FetchPollInterval: value}).FetchPollIntervalDuration(); err == nil {
			t.Errorf("JobsConfig fetch poll interval %q unexpectedly succeeded", value)
		}
		if _, err := (StorageConfig{Timeout: value}).TimeoutDuration(); err == nil {
			t.Errorf("StorageConfig timeout %q unexpectedly succeeded", value)
		}
	}
	if _, err := (JobsConfig{FetchPollInterval: "50ms"}).FetchPollIntervalDuration(); err == nil {
		t.Error("JobsConfig fetch poll interval below River fetch cooldown unexpectedly succeeded")
	}
}

const minimalConfig = `
version: 7
runtime:
  http: {listen: ":8080"}
  database: {type: postgres, host: localhost, port: 5432, name: rsspod, user: app, password: PASSWORD, ssl_mode: disable}
  jobs:
    type: river
    queues: {source: {concurrency: 1}}
  storage:
    type: s3
    endpoint: http://localhost:9000
    region: us-east-1
    access_key: access
    secret_key: secret
    private_bucket: private
    media_bucket: media
    force_path_style: true
    public_media_base_url: http://localhost:9000/media
services:
  content: {jina: {base_url: https://r.jina.ai}}
  llm: {one: {type: openai_compatible, base_url: http://localhost:8000/v1, api_key: key, model: model, proxy: "", timeout: 1s}}
  tts: {edge: {proxy: "", connect_timeout: 1s, receive_timeout: 2s}}
dialogue_profiles:
  default:
    rate: "+0%"
    volume: "+0%"
    pitch: "+0Hz"
    speakers:
      - {id: host, name: Host, role: Friendly host, voice: edge:voice-a}
      - {id: guest, name: Guest, role: Critical guest, voice: edge:voice-b}
defaults:
  schedule: {timezone: Asia/Shanghai}
  llm: [one]
  generation:
    target_duration: 3m
    prompt_template: prompt.tmpl
    dialogue_profile: default
  content: {type: rss-item}
  limits: {max_feed_items_per_run: 10, max_documents_per_item: 10}
  podcast: {max_age: 72h}
sources:
  - id: test
    name: Test
    enabled: true
    feed: {url: http://localhost/feed.xml}
    schedule: {cron: "0 0 * * *"}
`
