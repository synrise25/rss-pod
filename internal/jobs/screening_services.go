package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/jev"
)

const jevScreeningQuestion = `
应按能否提炼出足够可讲述或可讨论的节目素材判断，包括故事、幽默反差和生活共鸣，不要求技术分析。如果大部分内容都是推广、邀请码互助或拉新，且少量零散讨论不足以支撑播客，仍应跳过。
问题：是否有充分依据跳过这份资料，不为它生成播客？`

// Explicit chains fall through on provider failures, never on a valid decision.
func screenContent(ctx context.Context, cfg *config.Config, input screeningInput) (screeningResult, error) {
	var failures []string
	for _, ref := range input.Chain {
		if err := ctx.Err(); err != nil {
			return screeningResult{}, err
		}
		var result screeningResult
		var err error
		if ref == "jev" {
			result, err = screenWithJev(ctx, cfg.Services.Jev, input)
		} else if name, ok := strings.CutPrefix(ref, "llm."); ok {
			result, err = screenWithLLM(ctx, cfg.Services.LLM[name], input)
			if err == nil {
				result.Backend = "llm"
				result.Service = ref
				result.Model = cfg.Services.LLM[name].Model
			}
		} else {
			return screeningResult{}, permanent("unknown screening service %q", ref)
		}
		if err == nil {
			return result, nil
		}
		if err := ctx.Err(); err != nil {
			return screeningResult{}, err
		}
		// Do not include response bodies, endpoints or credentials in errors/logs.
		reason := safeScreeningError(ref, err)
		failures = append(failures, ref+": "+reason)
		slog.WarnContext(ctx, "screening service failed", "service", ref, "error", reason)
	}
	return screeningResult{}, fmt.Errorf("all screening services failed: %s", strings.Join(failures, "; "))
}

func safeScreeningError(ref string, err error) string {
	if ref == "jev" {
		return err.Error()
	}
	return "LLM request failed or returned an invalid decision"
}

func screenWithJev(ctx context.Context, service config.LLMService, input screeningInput) (screeningResult, error) {
	answer, err := jev.Ask(ctx, service, input.User, "skip", input.JevQuestion)
	if err != nil {
		return screeningResult{}, err
	}
	result := screeningResult{Decision: "allow", Backend: "jev", Service: "jev", Model: answer.Model, SkipProbability: &answer.Probability}
	action := "保留"
	if answer.Probability >= input.SkipThreshold {
		result.Decision = "skip"
		action = "跳过"
	}
	result.Reason = fmt.Sprintf("Jev 判定%s：跳过概率 %.1f%%，阈值 %.1f%%。", action, answer.Probability*100, input.SkipThreshold*100)
	return result, nil
}

func jevQuestion(instructions string) jev.Question {
	return jev.NewQuestion(instructions,
		"缺乏足够可讲述或可讨论的素材，或命中补充选题要求的明确排除条件，有充分依据跳过。",
		"有足够的信息、故事、幽默或讨论素材，且未命中明确排除条件；或没有充分依据跳过。",
	)
}
