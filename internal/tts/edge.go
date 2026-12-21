package tts

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/edgetts"
)

func SynthesizeEdge(ctx context.Context, service config.TTSService, dialogue config.DialogueProfile, voice, text string) ([]byte, error) {
	connectTimeout, err := time.ParseDuration(service.ConnectTimeout)
	if err != nil {
		return nil, fmt.Errorf("%w: connect timeout: %w", edgetts.ErrInvalidConfig, err)
	}
	receiveTimeout, err := time.ParseDuration(service.ReceiveTimeout)
	if err != nil {
		return nil, fmt.Errorf("%w: receive timeout: %w", edgetts.ErrInvalidConfig, err)
	}
	ttsConfig := edgetts.TTSConfig{
		Voice: voice, Rate: dialogue.Rate, Volume: dialogue.Volume, Pitch: dialogue.Pitch,
		Boundary: edgetts.SentenceBoundary,
	}
	communicate, err := edgetts.NewCommunicate(text, ttsConfig,
		edgetts.WithConnectTimeout(connectTimeout),
		edgetts.WithReceiveTimeout(receiveTimeout),
		edgetts.WithProxy(strings.TrimSpace(service.Proxy)),
	)
	if err != nil {
		return nil, fmt.Errorf("invalid Edge TTS request: %w", err)
	}
	var audio bytes.Buffer
	if err := communicate.Stream(ctx, func(chunk edgetts.TTSChunk) error {
		if chunk.Type == edgetts.ChunkTypeAudio {
			audio.Write(chunk.Data)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("Edge TTS stream: %w", err)
	}
	if audio.Len() == 0 {
		return nil, fmt.Errorf("Edge TTS returned no audio")
	}
	return audio.Bytes(), nil
}
