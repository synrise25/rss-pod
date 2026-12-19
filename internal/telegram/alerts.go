// Package telegram sends best-effort alerts for terminal River job failures.
package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/jobs"
)

type notifier struct {
	bot  *bot
	pool *pgxpool.Pool
	cfg  *config.Config
	zone *time.Location
}

// Subscribe before starting workers, then stop after River to flush pending
// failures. Slow requests only occupy the sender, never a worker.
func Subscribe(client *river.Client[pgx.Tx], cfg *config.Config, pool *pgxpool.Pool) (func(), error) {
	b, err := newBot(cfg.Notifications.Telegram)
	if err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(cfg.Defaults.Schedule.Timezone)
	if err != nil {
		return nil, err
	}
	n := notifier{bot: b, pool: pool, cfg: cfg, zone: zone}
	return n.subscribe(client), nil
}

func (n *notifier) subscribe(client *river.Client[pgx.Tx]) func() {
	events, unsubscribe := client.Subscribe(river.EventKindJobFailed, river.EventKindJobCancelled)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer n.bot.client.CloseIdleConnections()
		n.run(ctx, events)
	}()
	return func() {
		unsubscribe()
		timer := time.AfterFunc(5*time.Second, cancel)
		<-done
		timer.Stop()
		cancel()
	}
}

func (n *notifier) run(ctx context.Context, events <-chan *river.Event) {
	// Keep draining River's lossy subscription even while Telegram is slow.
	batches := make(chan []*rivertype.JobRow, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for batch := range batches {
			n.flush(ctx, batch)
		}
	}()
	defer func() {
		close(batches)
		<-done
	}()

	var batch []*rivertype.JobRow
	var deadline <-chan time.Time
	enqueue := func() {
		if len(batch) == 0 {
			return
		}
		select {
		case batches <- batch:
		default:
			ids := make([]int64, len(batch))
			for i, job := range batch {
				ids[i] = job.ID
			}
			slog.Warn("Telegram alert queue full", "dropped_job_ids", ids)
		}
		batch, deadline = nil, nil
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				enqueue()
				return
			}
			if !jobs.IsTerminalFailure(event) {
				continue
			}
			if len(batch) == 0 {
				deadline = time.After(10 * time.Second)
			}
			batch = append(batch, event.Job)
			if len(batch) < 50 {
				continue
			}
		case <-deadline:
		}
		enqueue()
	}
}

type groupKey struct {
	sourceID, kind, reason, scheduled string
	attempt, maxAttempts              int
	permanent                         bool
}

type alert struct {
	groupKey
	title string
	ids   []int64
}

func (n *notifier) flush(ctx context.Context, batch []*rivertype.JobRow) {
	// Limit the total wait for optional details, even during a database outage.
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var groups []alert
	for _, job := range batch {
		if ctx.Err() != nil {
			return
		}
		a := n.describe(lookupCtx, job)
		idx := slices.IndexFunc(groups, func(g alert) bool { return g.groupKey == a.groupKey })
		if idx < 0 || a.sourceID == "" {
			groups = append(groups, a)
		} else if !slices.Contains(groups[idx].ids, job.ID) {
			groups[idx].ids = append(groups[idx].ids, job.ID)
		}
	}
	for _, group := range groups {
		if ctx.Err() != nil {
			return
		}
		source := group.sourceID
		if s, ok := n.cfg.Source(source); ok {
			source = s.Name
		}
		if err := n.bot.send(ctx, group.message(source)); err != nil {
			slog.Warn("Telegram alert not delivered", "job_ids", group.ids, "error", err)
		}
	}
}

func (n *notifier) describe(ctx context.Context, job *rivertype.JobRow) alert {
	a := alert{
		groupKey: groupKey{
			kind: job.Kind, attempt: job.Attempt, maxAttempts: job.MaxAttempts,
			permanent: job.State == rivertype.JobStateCancelled, reason: failureReason(job.Errors),
		},
		ids: []int64{job.ID},
	}
	var args struct {
		SourceID  string `json:"source_id"`
		RunID     string `json:"run_id"`
		EpisodeID string `json:"episode_id"`
	}
	if err := json.Unmarshal(job.EncodedArgs, &args); err != nil {
		return a
	}
	a.sourceID = args.SourceID
	if ctx.Err() != nil {
		return a
	}
	switch {
	case args.RunID != "":
		var scheduled *time.Time
		if err := n.pool.QueryRow(ctx, "SELECT scheduled_for FROM source_runs WHERE id=$1", args.RunID).Scan(&scheduled); err == nil && scheduled != nil {
			a.scheduled = scheduled.In(n.zone).Format("2006-01-02 15:04 MST")
		}
	case args.EpisodeID != "":
		_ = n.pool.QueryRow(ctx, "SELECT source_id, title FROM episodes WHERE id=$1", args.EpisodeID).Scan(&a.sourceID, &a.title)
	}
	return a
}

var stages = map[string]string{
	"schedule_sources": "来源调度",
	"poll_source":      "RSS 采集",
	"resolve_content":  "内容展开",
	"screen_content":   "内容筛选",
	"generate_script":  "脚本生成",
	"generate_tts":     "语音合成",
	"compose_episode":  "音频合成与发布",
	"cleanup_data":     "数据清理",
}

func (a alert) message(source string) string {
	stage := stages[a.kind]
	if stage == "" {
		stage = "任务"
	}
	var text strings.Builder
	fmt.Fprintf(&text, "🔴 rss-pod · %s失败", stage)
	if len(a.ids) > 1 {
		fmt.Fprintf(&text, "（共 %d 个任务）", len(a.ids))
	}
	if source != "" {
		fmt.Fprintf(&text, "\n来源：%s", label(source))
	}
	if a.scheduled != "" {
		fmt.Fprintf(&text, "\n计划时间：%s", a.scheduled)
	}
	if a.title != "" {
		if len(a.ids) > 1 {
			text.WriteString("\n节目示例：")
		} else {
			text.WriteString("\n节目：")
		}
		text.WriteString(label(a.title))
	}
	fmt.Fprintf(&text, "\n任务：%s\n尝试次数：%d/%d", label(a.kind), a.attempt, a.maxAttempts)
	if a.permanent {
		text.WriteString("（不可重试）")
	}
	text.WriteString("\nRiver Job：")
	for i, id := range a.ids {
		if i > 0 {
			text.WriteString("、")
		}
		fmt.Fprintf(&text, "#%d", id)
	}
	fmt.Fprintf(&text, "\n错误：%s", a.reason)
	return text.String()
}
