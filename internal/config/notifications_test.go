package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadTelegram(t *testing.T) {
	t.Setenv("TEST_CHAT", "-100123")
	t.Setenv("TEST_TOKEN", "123:example-token")
	t.Setenv("TEST_PROXY", "socks5://user:secret@localhost:1080")
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, test := range []struct {
		name, fields string
		wantErr      string
		wantProxy    string
	}{
		{"disabled", "enabled: false\n    bot_token: env://RSSPOD_UNUSED_TOKEN\n    proxy: invalid", "", ""},
		{"no token", "enabled: true\n    chat_id: 123", "bot_token", ""},
		{"missing chat", "enabled: true\n    bot_token: env://TEST_TOKEN\n    chat_id: '  '", "chat_id", ""},
		{"omitted proxy", "enabled: true\n    bot_token: env://TEST_TOKEN\n    chat_id: -100123", "", ""},
		{"blank proxy", "enabled: true\n    bot_token: env://TEST_TOKEN\n    chat_id: env://TEST_CHAT\n    proxy: '  '", "", ""},
		{"unset proxy", "enabled: true\n    bot_token: env://TEST_TOKEN\n    chat_id: env://TEST_CHAT\n    proxy: env://RSSPOD_UNUSED_PROXY", "", ""},
		{"merged proxy", "enabled: true\n    bot_token: env://TEST_TOKEN\n    chat_id: env://TEST_CHAT\n    <<: {proxy: 'env://RSSPOD_UNUSED_PROXY'}", "", ""},
		{"with proxy", "enabled: true\n    bot_token: env://TEST_TOKEN\n    chat_id: env://TEST_CHAT\n    proxy: env://TEST_PROXY", "", os.Getenv("TEST_PROXY")},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := minimalConfig + "\nnotifications:\n  telegram:\n    " + test.fields + "\n"
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), "notifications.telegram."+test.wantErr) {
					t.Fatalf("Load() = %v, want missing %s", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.Notifications.Telegram
			if test.name == "disabled" {
				if got.Enabled {
					t.Fatal("unexpectedly enabled")
				}
				return
			}
			if !got.Enabled || got.BotToken != os.Getenv("TEST_TOKEN") || got.ChatID != "-100123" || strings.TrimSpace(got.Proxy) != test.wantProxy {
				t.Fatal("Telegram settings did not resolve")
			}
			encoded, err := json.Marshal(cfg)
			if err != nil || strings.Contains(string(encoded), "example-token") || strings.Contains(string(encoded), "user:secret") {
				t.Fatal("configuration JSON must omit Telegram credentials")
			}
		})
	}
}

func TestTelegramDoesNotRelaxOtherEnvironmentReferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := strings.Replace(minimalConfig, "PASSWORD", "env://RSSPOD_MISSING_REQUIRED_PASSWORD", 1)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "RSSPOD_MISSING_REQUIRED_PASSWORD") {
		t.Fatalf("missing database variable should fail: %v", err)
	}
}

func TestTelegramProxySharedWithService(t *testing.T) {
	for _, test := range []struct{ name, telegram, service string }{
		{"scalar", "{proxy: &shared env://RSSPOD_SHARED_PROXY}", "proxy: *shared"},
		{"merge", "&shared {proxy: env://RSSPOD_SHARED_PROXY}", "<<: *shared"},
		{"merged and reused", "{<<: [&shared {proxy: env://RSSPOD_SHARED_PROXY}, *shared]}", "<<: *shared"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			data := "notifications:\n  telegram: " + test.telegram + "\n" +
				strings.Replace(minimalConfig, `proxy: ""`, test.service, 1)
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "RSSPOD_SHARED_PROXY") {
				t.Fatalf("missing shared proxy should fail: %v", err)
			}
			const proxy = "http://localhost:1080"
			t.Setenv("RSSPOD_SHARED_PROXY", proxy)
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Notifications.Telegram.Proxy != proxy || cfg.Services.LLM["one"].Proxy != proxy {
				t.Fatal("expected both services to use the shared proxy")
			}
		})
	}
}

func TestTelegramProxyValidation(t *testing.T) {
	for _, value := range []string{"", "  ", "http://localhost:1234", " https://user:pass@proxy.example.com ", "socks5://localhost:1080", "socks5h://[::1]:1080"} {
		if _, err := (TelegramConfig{Proxy: value}).ProxyURL(); err != nil {
			t.Errorf("valid proxy %q: %v", value, err)
		}
	}
	for _, value := range []string{"localhost:1234", "http://", "ftp://proxy.example.com", "http://:1080", "http://proxy.example.com:65536", "http://user:secret@localhost:bad"} {
		if _, err := (TelegramConfig{Proxy: value}).ProxyURL(); err == nil || !strings.Contains(err.Error(), "notifications.telegram.proxy") || strings.Contains(err.Error(), "secret") {
			t.Errorf("invalid proxy %q: %v", value, err)
		}
	}
}
