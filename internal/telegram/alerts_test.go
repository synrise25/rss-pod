package telegram

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/synrise25/rss-pod/internal/config"
)

func captureBot(t *testing.T, messages chan<- string) *bot {
	t.Helper()
	b, err := newBot(config.TelegramConfig{BotToken: "123:fake", ChatID: "-100123"})
	if err != nil {
		t.Fatal(err)
	}
	b.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var payload struct{ Text string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		messages <- payload.Text
		return reply(200, `{"ok":true}`), nil
	})
	return b
}

func TestOnlyTerminalFailuresAreGroupedAndSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		messages := make(chan string, 16)
		n := notifier{bot: captureBot(t, messages), cfg: &config.Config{}}
		events := make(chan *river.Event, 16)
		go n.run(t.Context(), events)
		emit := func(id int64, kind river.EventKind, state rivertype.JobState, meta, args string) {
			events <- &river.Event{Kind: kind, Job: &rivertype.JobRow{
				ID: id, Kind: "generate_tts", State: state, Attempt: 3, MaxAttempts: 5,
				Metadata: []byte(meta), EncodedArgs: []byte(args),
				Errors: []rivertype.AttemptError{{Attempt: 2, Error: "HTTP 400"}, {Attempt: 3, Error: "Edge TTS: timeout at https://private.invalid/secret"}},
			}}
		}
		const args = `{"source_id":"test"}`
		emit(1, river.EventKindJobFailed, rivertype.JobStateRetryable, "", args)
		emit(2, river.EventKindJobFailed, rivertype.JobStateAvailable, "", args)
		emit(3, river.EventKindJobCancelled, rivertype.JobStateCancelled, `{}`, args)
		emit(4, river.EventKindJobCancelled, rivertype.JobStateCancelled, `{"rsspod_permanent_attempt":2}`, args)
		emit(5, river.EventKindJobCompleted, rivertype.JobStateCompleted, "", args)
		emit(6, river.EventKindJobCancelled, rivertype.JobStateCancelled, `{"rsspod_permanent_attempt":3}`, args)
		emit(7, river.EventKindJobCancelled, rivertype.JobStateCancelled, `{"rsspod_permanent_attempt":3}`, args)
		emit(7, river.EventKindJobCancelled, rivertype.JobStateCancelled, `{"rsspod_permanent_attempt":3}`, args)
		emit(8, river.EventKindJobFailed, rivertype.JobStateDiscarded, "", `{"source_id":"other"}`)
		synctest.Wait()
		if len(messages) != 0 {
			t.Fatal("sent before grouping window closed")
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if len(messages) != 2 {
			t.Fatalf("expected two groups, got %d", len(messages))
		}
		first, second := <-messages, <-messages
		for _, want := range []string{"语音合成失败", "共 2 个任务", "来源：test", "3/5", "#6、#7\n", "请求超时"} {
			if !strings.Contains(first, want) {
				t.Errorf("missing %q in %s", want, first)
			}
		}
		if !strings.Contains(second, "来源：other") || !strings.Contains(second, "#8") || strings.Contains(first+second, "secret") {
			t.Fatalf("unexpected messages: %s %s", first, second)
		}
		emit(9, river.EventKindJobFailed, rivertype.JobStateDiscarded, "", "invalid args")
		emit(10, river.EventKindJobFailed, rivertype.JobStateDiscarded, "", "{}")
		close(events)
		synctest.Wait()
		if len(messages) != 1 || !strings.Contains(<-messages, "#9、#10") {
			t.Fatal("closing the subscription must group and flush failures without source details")
		}
	})
}

func TestSlowSendDoesNotBlockRiverEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		messages := make(chan string, 2)
		b := captureBot(t, messages)
		transport := b.client.Transport
		release := make(chan struct{})
		b.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-release
			return transport.RoundTrip(r)
		})
		n := notifier{bot: b, cfg: &config.Config{}}
		events := make(chan *river.Event, 32)
		go n.run(t.Context(), events)
		emit := func(id int64, state rivertype.JobState) {
			events <- &river.Event{Kind: river.EventKindJobFailed, Job: &rivertype.JobRow{ID: id, State: state}}
		}
		emit(1, rivertype.JobStateDiscarded)
		synctest.Wait()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		for range 30 {
			emit(2, rivertype.JobStateRetryable)
		}
		emit(3, rivertype.JobStateDiscarded)
		synctest.Wait()
		if len(events) != 0 {
			t.Error("events not drained during a slow send")
		}
		close(events)
		close(release)
		synctest.Wait()
		if len(messages) != 2 || !strings.Contains(<-messages, "#1") || !strings.Contains(<-messages, "#3") {
			t.Fatal("expected both terminal failures in order")
		}
	})
}

func TestSafeAlertText(t *testing.T) {
	for _, errText := range []string{"fetch feed: http error: 503 Service Unavailable", "HTTP 503: secret response", "HTTP: 503\nCookie: secret"} {
		if got := failureReason([]rivertype.AttemptError{{Error: errText}}); got != "HTTP 503 Service Unavailable" {
			t.Errorf("unexpected diagnostic %q", got)
		}
	}
	for _, attempts := range [][]rivertype.AttemptError{nil, {{Error: "secret", Trace: "secret stack"}}, {{Error: "arbitrary secret"}}} {
		if got := failureReason(attempts); got == "" || strings.Contains(got, "secret") {
			t.Errorf("unsafe diagnostic %q", got)
		}
	}
	title := "示例\nhttps://test.invalid/?key=secret Cookie: secret"
	if got := label(title); strings.ContainsAny(got, "\r\n") || strings.Contains(got, "secret") {
		t.Errorf("unsafe label %q", got)
	}
	long := strings.Repeat("语", 5000)
	a := alert{groupKey: groupKey{kind: "compose_episode"}, title: long, ids: slices.Repeat([]int64{1234567890123456789}, 50)}
	if msg := a.message(long); len([]rune(msg)) > 4096 || !strings.Contains(msg, "语…") {
		t.Fatal("long titles should be truncated without breaking the alert")
	}
}
