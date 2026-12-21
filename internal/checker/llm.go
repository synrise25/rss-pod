package checker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/httpclient"
	"github.com/synrise25/rss-pod/internal/jev"
)

func checkLLM(ctx context.Context, cfg *config.Config) (string, error) {
	used := make(map[string]struct{})
	for _, source := range cfg.Sources {
		if !source.Enabled {
			continue
		}
		for _, name := range cfg.EffectiveLLM(source) {
			used[name] = struct{}{}
		}
		screening := cfg.EffectiveScreening(source)
		if screening.IsEnabled() {
			for _, ref := range screening.Services {
				if name, ok := strings.CutPrefix(ref, "llm."); ok {
					used[name] = struct{}{}
				}
			}
		}
	}
	if len(used) == 0 {
		return "not used", nil
	}
	names := slices.Sorted(maps.Keys(used))
	for _, name := range names {
		service, ok := cfg.Services.LLM[name]
		if !ok {
			return "", fmt.Errorf("unknown LLM service %q", name)
		}
		timeout, err := time.ParseDuration(service.Timeout)
		if err != nil {
			return "", fmt.Errorf("%s timeout: %w", name, err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(service.BaseURL, "/")+"/models", nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+service.APIKey)
		client, err := httpclient.New(service.Proxy, timeout)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		type model struct {
			ID string `json:"id"`
		}
		var payload struct {
			Data []model `json:"data"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("%s models endpoint returned HTTP %d", name, resp.StatusCode)
		}
		if decodeErr != nil {
			return "", fmt.Errorf("%s models response: %w", name, decodeErr)
		}
		if !slices.ContainsFunc(payload.Data, func(m model) bool { return m.ID == service.Model }) {
			return "", fmt.Errorf("%s configured model %q not found", name, service.Model)
		}
	}
	return strings.Join(names, ", ") + " authentication and models OK", nil
}

func checkJev(ctx context.Context, cfg *config.Config) (string, error) {
	for _, source := range cfg.Sources {
		if !source.Enabled {
			continue
		}
		screening := cfg.EffectiveScreening(source)
		if !screening.IsEnabled() || !slices.Contains(screening.Services, "jev") {
			continue
		}
		question := jev.NewQuestion("Is this a service check?", "A service check.", "Other content.")
		if _, err := jev.Ask(ctx, cfg.Services.Jev, "rss-pod service check", "check", question); err != nil {
			return "", err
		}
		return "authentication and inference OK", nil
	}
	return "not used", nil
}
