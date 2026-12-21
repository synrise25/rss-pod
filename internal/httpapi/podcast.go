package httpapi

import (
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
)

type podcastRSS struct {
	XMLName xml.Name       `xml:"rss"`
	Version string         `xml:"version,attr"`
	Channel podcastChannel `xml:"channel"`
}

type podcastChannel struct {
	Title       string        `xml:"title"`
	Link        string        `xml:"link"`
	Description string        `xml:"description"`
	Items       []podcastItem `xml:"item"`
}

type podcastItem struct {
	Title       string           `xml:"title"`
	GUID        podcastGUID      `xml:"guid"`
	PubDate     string           `xml:"pubDate"`
	Description string           `xml:"description"`
	Enclosure   podcastEnclosure `xml:"enclosure"`
}

type podcastGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type podcastEnclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

func (s *Server) podcastFeed(w http.ResponseWriter, r *http.Request) {
	sourceID := r.PathValue("sourceID")
	source, ok := s.config.Source(sourceID)
	if !ok {
		writeError(w, http.StatusNotFound, "source not found")
		return
	}
	maxAge, _ := time.ParseDuration(s.config.EffectivePodcast(source).MaxAge)
	cutoff := time.Now().Add(-maxAge)
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, title, audio_url, audio_byte_size, published_at
		FROM episodes
		WHERE source_id = $1 AND status = 'published' AND audio_url <> '' AND hidden_at IS NULL
		  AND published_at >= $2
		ORDER BY published_at DESC NULLS LAST
		LIMIT 100
	`, sourceID, cutoff)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	items := make([]podcastItem, 0)
	for rows.Next() {
		var id uuid.UUID
		var title, audioURL string
		var byteSize int64
		var publishedAt *time.Time
		if err := rows.Scan(&id, &title, &audioURL, &byteSize, &publishedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		pubDate := ""
		if publishedAt != nil {
			pubDate = publishedAt.Format(time.RFC1123Z)
		}
		items = append(items, podcastItem{
			Title:       title,
			GUID:        podcastGUID{IsPermaLink: "false", Value: id.String()},
			PubDate:     pubDate,
			Description: title,
			Enclosure:   podcastEnclosure{URL: audioURL, Length: byteSize, Type: "audio/mpeg"},
		})
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	scheme := r.Header.Get("X-Forwarded-Proto")
	if scheme == "" {
		scheme = "http"
	}
	feedURL := fmt.Sprintf("%s://%s%s", scheme, r.Host, r.URL.Path)
	feed := podcastRSS{
		Version: "2.0",
		Channel: podcastChannel{
			Title:       source.Name,
			Link:        feedURL,
			Description: source.Name + " 自动生成的播客",
			Items:       items,
		},
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(xml.Header)); err != nil {
		slog.Error("write podcast XML header", "error", err)
		return
	}
	encoder := xml.NewEncoder(w)
	encoder.Indent("", "  ")
	if err := encoder.Encode(feed); err != nil {
		slog.Error("write podcast XML", "error", err)
	}
}
