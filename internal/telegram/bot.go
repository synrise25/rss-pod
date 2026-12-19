package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/synrise25/rss-pod/internal/config"
)

type bot struct {
	client   *http.Client
	endpoint string
	chatID   string
	retryAt  time.Time // Shared across messages by the single sender.
}

func newBot(cfg config.TelegramConfig) (*bot, error) {
	proxy, err := cfg.ProxyURL()
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // Never inherit HTTP_PROXY or HTTPS_PROXY.
	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}
	return &bot{
		client: &http.Client{
			Transport: transport,
			Timeout:   8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		endpoint: "https://api.telegram.org/bot" + url.PathEscape(strings.TrimSpace(cfg.BotToken)) + "/sendMessage",
		chatID:   strings.TrimSpace(cfg.ChatID),
	}, nil
}

func (b *bot) send(ctx context.Context, text string) error {
	payload, err := json.Marshal(map[string]any{
		"chat_id":              b.chatID,
		"text":                 text,
		"link_preview_options": map[string]bool{"is_disabled": true},
	})
	if err != nil {
		return err
	}
	// A previous message's cooldown must not consume this one's send budget.
	if err := waitForRetry(ctx, time.Until(b.retryAt)); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for attempt := 1; ; attempt++ {
		delay, err := b.post(ctx, payload, time.Duration(attempt)*time.Second)
		if err == nil || delay == 0 || attempt == 3 {
			return err
		}
		if err := waitForRetry(ctx, delay); err != nil {
			return err
		}
	}
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	if delay > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
	return ctx.Err()
}

// Never propagate the request URL (it contains the token), proxy errors, or
// Telegram's response text to logs. A zero delay means no further attempts.
func (b *bot) post(ctx context.Context, payload []byte, delay time.Duration) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, errors.New("invalid Telegram request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return delay, errors.New("Telegram connection failed or timed out")
	}
	defer resp.Body.Close()
	var result struct {
		OK         bool `json:"ok"`
		ErrorCode  int  `json:"error_code"`
		Parameters struct {
			RetryAfter int32 `json:"retry_after"`
		} `json:"parameters"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result)
	code := resp.StatusCode
	if code >= 200 && code < 300 {
		if decodeErr != nil {
			return delay, errors.New("invalid Telegram response")
		}
		if result.OK {
			return 0, nil
		}
		code = result.ErrorCode
	}
	switch {
	case code == http.StatusTooManyRequests:
		if seconds := result.Parameters.RetryAfter; seconds > 0 {
			delay = time.Duration(seconds) * time.Second
			b.retryAt = time.Now().Add(delay)
		}
	case code < 500:
		delay = 0
	}
	return delay, fmt.Errorf("Telegram sendMessage failed (code %d)", code)
}
