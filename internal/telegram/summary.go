package telegram

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/riverqueue/river/rivertype"
)

var (
	httpCode  = regexp.MustCompile(`(?i)\bhttp(?: error)?[ :]+([1-5][0-9]{2})\b`)
	sensitive = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://\S+|(?:authorization|cookie|password|token|api[_-]?key|secret)\s*[:=].*|\bbearer\s+\S+`)
)

func label(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	value = sensitive.ReplaceAllString(value, "[已隐藏]")
	runes := []rune(value)
	if len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return value
}

// River errors may include signed URLs, response bodies, credentials or
// generated content. Only send known diagnostics, never the raw error or trace.
func failureReason(attempts []rivertype.AttemptError) string {
	const unknown = "请在 River 中查看错误详情"
	if len(attempts) == 0 {
		return unknown
	}
	last := attempts[len(attempts)-1]
	if last.Trace != "" {
		return "任务发生 panic，请在 River 中查看堆栈"
	}
	if match := httpCode.FindStringSubmatch(last.Error); match != nil {
		code, _ := strconv.Atoi(match[1])
		return strings.TrimSpace(fmt.Sprintf("HTTP %d %s", code, http.StatusText(code)))
	}
	msg := strings.ToLower(last.Error)
	for _, cause := range []struct{ match, summary string }{
		{"timeout", "请求超时"},
		{"timed out", "请求超时"},
		{"deadline exceeded", "超过执行时限"},
		{"connection refused", "连接被拒绝"},
		{"connection reset", "连接被重置"},
		{"no such host", "DNS 解析失败"},
		{"certificate", "证书验证失败"},
		{"no usable content", "RSS 条目没有可用内容"},
		{"no documents", "未找到可用文档"},
		{"empty content", "内容服务返回空内容"},
		{"unknown source", "找不到来源配置"},
		{" is disabled", "来源或服务已停用"},
		{"all screening services failed", "所有筛选服务均失败"},
		{"all llm services failed", "所有模型均未能生成可用脚本"},
		{"no audio", "没有可用音频"},
		{"fetch derived feed", "派生 RSS 抓取失败"},
		{"fetch feed", "RSS 抓取失败"},
		{"edge tts", "Edge TTS 请求失败"},
		{"azure tts", "Azure TTS 请求失败"},
		{"crawl4ai", "Crawl4AI 请求失败"},
		{"sqlstate", "数据库操作失败"},
	} {
		if strings.Contains(msg, cause.match) {
			return cause.summary
		}
	}
	return unknown
}
