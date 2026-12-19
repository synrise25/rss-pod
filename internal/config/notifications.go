package config

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

type NotificationsConfig struct {
	Telegram TelegramConfig `yaml:"telegram"`
}

type TelegramConfig struct {
	Enabled  bool   `yaml:"enabled"`
	BotToken string `yaml:"bot_token" json:"-"`
	ChatID   string `yaml:"chat_id" json:"-"`
	Proxy    string `yaml:"proxy" json:"-"`
}

func (c TelegramConfig) Validate() error {
	if !c.Enabled {
		return nil
	}
	if strings.TrimSpace(c.BotToken) == "" {
		return errors.New("notifications.telegram.bot_token is required when enabled")
	}
	if strings.TrimSpace(c.ChatID) == "" {
		return errors.New("notifications.telegram.chat_id is required when enabled")
	}
	_, err := c.ProxyURL()
	return err
}

func (c TelegramConfig) ProxyURL() (*url.URL, error) {
	value := strings.TrimSpace(c.Proxy)
	if value == "" {
		return nil, nil
	}
	// Parse errors can contain the full URL, including proxy credentials.
	invalid := errors.New("notifications.telegram.proxy must be empty or a valid HTTP, HTTPS, SOCKS5 or SOCKS5H proxy URL")
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, invalid
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, invalid
	}
	if port := u.Port(); port != "" {
		if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
			return nil, invalid
		}
	}
	return u, nil
}
