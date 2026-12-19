package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/synrise25/rss-pod/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func reply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestBotProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://inherited.invalid")
	for _, proxy := range []string{"", "   ", " http://localhost:8080 ", "socks5://localhost:1080"} {
		b, err := newBot(config.TelegramConfig{Proxy: proxy})
		if err != nil {
			t.Fatal(err)
		}
		transport := b.client.Transport.(*http.Transport)
		if strings.TrimSpace(proxy) == "" {
			if transport.Proxy != nil {
				t.Fatal("empty proxy must bypass environment proxies")
			}
			continue
		}
		got, err := transport.Proxy(httptest.NewRequest(http.MethodPost, b.endpoint, nil))
		if err != nil || got.String() != strings.TrimSpace(proxy) {
			t.Errorf("proxy = %v, %v, want %s", got, err, proxy)
		}
	}
	if _, err := newBot(config.TelegramConfig{Proxy: "malformed"}); err == nil {
		t.Fatal("invalid proxy must not fall back to a direct connection")
	}
}

func TestBotSendMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/bot123:fake/sendMessage" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected request")
		}
		var data struct {
			ChatID  string `json:"chat_id"`
			Text    string `json:"text"`
			Preview struct {
				Disabled bool `json:"is_disabled"`
			} `json:"link_preview_options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data.ChatID != "-100123" || data.Text != "采集失败" || !data.Preview.Disabled {
			t.Errorf("unexpected message: %+v, %v", data, err)
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	b, err := newBot(config.TelegramConfig{BotToken: " 123:fake ", ChatID: " -100123 "})
	if err != nil {
		t.Fatal(err)
	}
	b.endpoint = strings.Replace(b.endpoint, "https://api.telegram.org", server.URL, 1)
	if err := b.send(t.Context(), "采集失败"); err != nil {
		t.Fatal(err)
	}
}

func TestBotUsesConfiguredProxyForHTTPS(t *testing.T) {
	connect := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connect <- r.Method + " " + r.Host
		http.Error(w, "proxy rejected request", http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	b, err := newBot(config.TelegramConfig{Proxy: proxy.URL})
	if err != nil {
		t.Fatal(err)
	}
	b.endpoint = "https://127.0.0.1:1/bot123:secret/sendMessage"
	if _, err := b.post(t.Context(), nil, time.Second); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected proxy error: %v", err)
	}
	if len(connect) != 1 || <-connect != "CONNECT 127.0.0.1:1" {
		t.Fatal("expected HTTPS tunnel through the configured proxy")
	}
}

func TestBotRetryAndRedaction(t *testing.T) {
	for _, test := range []struct {
		name     string
		code     int
		body     string
		attempts int
		duration time.Duration
	}{
		{"rate limited", 429, `{"ok":false,"parameters":{"retry_after":4}}`, 3, 8 * time.Second},
		{"unavailable", 503, "secret response", 3, 3 * time.Second},
		{"network", 0, "", 3, 3 * time.Second},
		{"bad token", 401, `{"ok":false,"description":"secret"}`, 1, 0},
		{"API rejection", 200, `{"ok":false,"error_code":403,"description":"secret"}`, 1, 0},
		{"malformed response", 200, "secret", 3, 3 * time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, err := newBot(config.TelegramConfig{BotToken: "1:secret"})
				if err != nil {
					t.Fatal(err)
				}
				var calls int
				b.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if test.code == 0 {
						return nil, errors.New("secret proxy URL")
					}
					return reply(test.code, test.body), nil
				})
				start := time.Now()
				err = b.send(t.Context(), "test")
				if err == nil || strings.Contains(err.Error(), "secret") || calls != test.attempts || time.Since(start) != test.duration {
					t.Fatalf("attempts=%d duration=%v err=%v", calls, time.Since(start), err)
				}
			})
		})
	}
}

func TestBotRespectsCooldownAcrossMessages(t *testing.T) {
	for _, test := range []struct {
		name       string
		body       string
		rejections int
		elapsed    time.Duration
	}{
		{"last attempt", `{"parameters":{"retry_after":4}}`, 3, 12 * time.Second},
		{"send timed out", `{"parameters":{"retry_after":45}}`, 1, 45 * time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, err := newBot(config.TelegramConfig{})
				if err != nil {
					t.Fatal(err)
				}
				var calls int
				b.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if calls <= test.rejections {
						return reply(429, test.body), nil
					}
					return reply(200, `{"ok":true}`), nil
				})
				start := time.Now()
				if err := b.send(t.Context(), "first"); err == nil || calls != test.rejections {
					t.Fatalf("first send: calls=%d err=%v", calls, err)
				}
				if err := b.send(t.Context(), "second"); err != nil || time.Since(start) != test.elapsed {
					t.Fatalf("second send: elapsed=%v err=%v", time.Since(start), err)
				}
			})
		})
	}
}

func TestBotCancelBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b, err := newBot(config.TelegramConfig{})
	if err != nil {
		t.Fatal(err)
	}
	b.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		cancel()
		return reply(503, ""), nil
	})
	if err := b.send(ctx, "test"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
