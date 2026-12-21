// Package jev submits a single probability question to Jev System One.
package jev

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/httpclient"
)

// Field order keeps the serialized screening cache key stable.
type Question struct {
	Criteria     map[string]string `json:"criteria"`
	Instructions string            `json:"instructions"`
	Type         string            `json:"type"`
}

func NewQuestion(instructions, yes, no string) Question {
	return Question{
		Type: "noul", Instructions: instructions,
		Criteria: map[string]string{"true": yes, "false": no},
	}
}

type Answer struct {
	Model       string
	Probability float64
}

// Ask returns only sanitized errors. The caller may log them on fallback.
func Ask(ctx context.Context, service config.LLMService, state, name string, question Question) (Answer, error) {
	timeout, err := time.ParseDuration(service.Timeout)
	if err != nil || timeout <= 0 {
		return Answer{}, fmt.Errorf("invalid Jev timeout")
	}
	payload := map[string]any{"model": service.Model, "state": state, "questions": map[string]Question{name: question}}
	body, err := json.Marshal(payload)
	if err != nil {
		return Answer{}, fmt.Errorf("encode Jev request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(service.BaseURL, "/")+"/systemone", bytes.NewReader(body))
	if err != nil {
		return Answer{}, fmt.Errorf("invalid Jev endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+service.APIKey)
	req.Header.Set("Content-Type", "application/json")
	client, err := httpclient.New(service.Proxy, timeout)
	if err != nil {
		return Answer{}, fmt.Errorf("invalid Jev proxy")
	}
	// Never forward the key to a redirect destination.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return Answer{}, fmt.Errorf("Jev connection failed or timed out")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Answer{}, fmt.Errorf("read Jev response failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct {
			Detail struct {
				ErrorType string `json:"error_type"`
			} `json:"detail"`
		}
		if resp.StatusCode == http.StatusBadRequest && json.Unmarshal(data, &failure) == nil && failure.Detail.ErrorType == "max_tokens_exceeded" {
			return Answer{}, fmt.Errorf("Jev input exceeds model token limit")
		}
		return Answer{}, fmt.Errorf("Jev HTTP %d", resp.StatusCode)
	}
	var response struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type string   `json:"type"`
			Noul *float64 `json:"noul"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return Answer{}, fmt.Errorf("invalid Jev response JSON")
	}
	answer, ok := response.Answers[name]
	if !ok || answer.Type != "noul" || answer.Noul == nil || *answer.Noul < 0 || *answer.Noul > 1 || strings.TrimSpace(response.Model) == "" {
		return Answer{}, fmt.Errorf("invalid Jev probability or model")
	}
	return Answer{Model: response.Model, Probability: *answer.Noul}, nil
}
