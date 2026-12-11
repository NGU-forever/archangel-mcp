package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/orchestrate"
)

const notFactMarkdown = "[NOT_FACT] 非游戏事实查询，请直接自然对话，勿引用本地知识库。"

// RenderAskMarkdown renders a compact Markdown fact sheet plus minimal
// structured metadata for MCP and HTTP callers.
func RenderAskMarkdown(res orchestrate.AskResult) (string, map[string]any) {
	return buildAskMarkdown(res)
}

// buildAskMarkdown renders a compact Markdown fact sheet plus minimal
// structured metadata. AUDIT_ALERTS is omitted entirely when verification_ok is
// true, so a clean answer pays zero audit tokens.
func buildAskMarkdown(res orchestrate.AskResult) (string, map[string]any) {
	meta := map[string]any{
		"ok":              res.OK,
		"status":          res.Status,
		"primary":         res.Primary,
		"verification_ok": res.Audit != nil && res.Audit.VerificationOK,
		"browser":         res.Browser,
	}
	if res.Status == orchestrate.StatusNotFact {
		return notFactMarkdown, meta
	}

	var b strings.Builder
	writeMarkdownHeader(&b, res)
	writeMarkdownFacts(&b, res)
	tips, warnings := splitMarkdownWarnings(res.AnswerBlocks.Warnings)
	writeTipsSection(&b, tips)
	writeWarnings(&b, warnings, res.Audit)
	writeAuditAlerts(&b, res.Audit)
	writeBrowserLine(&b, res.Browser)
	return strings.TrimSpace(b.String()), meta
}

func writeMarkdownHeader(b *strings.Builder, res orchestrate.AskResult) {
	headline := strings.TrimSpace(res.AnswerBlocks.Headline)
	if headline == "" {
		headline = res.Primary
	}
	if headline == "" {
		headline = "本地查询结果"
	}
	version := markdownSnapshotVersion(res)
	if version != "" {
		b.WriteString("### [快照 " + version + "] ")
	} else {
		b.WriteString("### ")
	}
	b.WriteString(markdownCell(headline))
	b.WriteString("\n")
}

func markdownSnapshotVersion(res orchestrate.AskResult) string {
	if v := stringField(res.Meta, "as_of"); v != "" {
		return v
	}
	return res.AnswerBlocks.Version
}

func writeMarkdownFacts(b *strings.Builder, res orchestrate.AskResult) {
	facts := res.AnswerBlocks.Facts
	if len(facts) == 0 {
		if draft := strings.TrimSpace(res.AnswerDraft); draft != "" {
			b.WriteString("\n")
			b.WriteString(draft)
			b.WriteString("\n")
		}
		return
	}
	b.WriteString("\n| 属性 | 数值 / 内容 |\n| :--- | :--- |\n")
	for _, fact := range facts {
		b.WriteString("| ")
		b.WriteString(markdownCell(fact.Label))
		b.WriteString(" | ")
		b.WriteString(markdownCell(fact.Value))
		b.WriteString(" |\n")
	}
}

func markdownCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\r\n", "<br>")
	s = strings.ReplaceAll(s, "\n", "<br>")
	return s
}

func splitMarkdownWarnings(in []string) (tips, warnings []string) {
	for _, w := range in {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if strings.HasPrefix(w, "本机 TIPS") {
			tips = append(tips, w)
			continue
		}
		warnings = append(warnings, w)
	}
	return tips, warnings
}

func writeTipsSection(b *strings.Builder, tips []string) {
	if len(tips) == 0 {
		return
	}
	b.WriteString("\n**个人避坑提示 (TIPS.md)**\n")
	for _, tip := range tips {
		b.WriteString("- ")
		b.WriteString(strings.TrimPrefix(tip, "本机 TIPS · "))
		b.WriteString("\n")
	}
}

func writeWarnings(b *strings.Builder, warnings []string, audit *orchestrate.AuditReport) {
	out := []string{}
	for _, w := range warnings {
		if warningCoveredByAudit(w, audit) {
			continue
		}
		out = append(out, w)
	}
	if len(out) == 0 {
		return
	}
	b.WriteString("\n> 注意：")
	b.WriteString(strings.Join(out, "；"))
	b.WriteString("\n")
}

func warningCoveredByAudit(w string, audit *orchestrate.AuditReport) bool {
	if audit == nil {
		return false
	}
	lower := strings.ToLower(w)
	if audit.FreshnessGate.Stale && (strings.Contains(w, "stale") || strings.Contains(w, "快照可能过时")) {
		return true
	}
	if len(audit.FilterAudit.RelaxedOrDropped) > 0 && strings.Contains(lower, "filter_relaxed") {
		return true
	}
	if len(audit.ClaimGaps) > 0 && strings.Contains(w, "本地未收录") {
		return true
	}
	return false
}

func writeAuditAlerts(b *strings.Builder, audit *orchestrate.AuditReport) {
	if audit == nil || audit.VerificationOK {
		return
	}
	lines := auditAlertLines(audit)
	if len(lines) == 0 {
		return
	}
	b.WriteString("\n⚠️ **AUDIT_ALERTS**（宿主成文必读）\n")
	for _, line := range lines {
		b.WriteString("- ")
		b.WriteString(line)
		b.WriteString("\n")
	}
}

func auditAlertLines(audit *orchestrate.AuditReport) []string {
	lines := []string{}
	lines = append(lines, ambiguousAlertLines(audit.BoundEntities)...)
	if len(audit.FilterAudit.RelaxedOrDropped) > 0 {
		line := "`filter_relaxed`: 已放宽/丢弃 " + strings.Join(audit.FilterAudit.RelaxedOrDropped, ", ")
		if audit.FilterAudit.Reason != "" {
			line += "（" + audit.FilterAudit.Reason + "）"
		}
		lines = append(lines, line)
	}
	for _, gap := range audit.ClaimGaps {
		lines = append(lines, "`claim_gap`: "+gap)
	}
	lines = append(lines, freshnessAlertLine(audit)...)
	lines = append(lines, nextCallAlertLines(audit.NextCalls)...)
	lines = append(lines, verifySourceAlertLines(audit.VerifySources)...)
	return lines
}

func ambiguousAlertLines(bindings []orchestrate.EntityBindingAudit) []string {
	out := []string{}
	for _, binding := range bindings {
		if len(binding.AmbiguousCandidates) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("`ambiguous_entity`: %q 命中 %s；请先向用户确认候选",
			binding.RawTerm, strings.Join(binding.AmbiguousCandidates, " / ")))
	}
	return out
}

func freshnessAlertLine(audit *orchestrate.AuditReport) []string {
	fg := audit.FreshnessGate
	if !fg.NeedsLiveVerify {
		return nil
	}
	msg := "`stale_price`: 本地快照"
	if fg.GameVersion != "" {
		msg += " " + fg.GameVersion
	}
	if len(fg.StaleSources) > 0 {
		msg += "（来源 " + strings.Join(fg.StaleSources, ", ") + "）"
	}
	msg += " 可能落后当前 Live，请标明“快照参考价”"
	return []string{msg}
}

func nextCallAlertLines(hints []orchestrate.NextCallHint) []string {
	out := []string{}
	for _, hint := range hints {
		args, _ := json.Marshal(hint.Args)
		out = append(out, fmt.Sprintf("`next_call`: %s %s — %s", hint.Tool, string(args), hint.Reason))
	}
	return out
}

func verifySourceAlertLines(sources []orchestrate.VerifySourceHint) []string {
	out := []string{}
	for _, src := range sources {
		line := "`verify_source`: [" + src.SiteName + "](" + src.URL + ")"
		if src.SearchTerm != "" {
			line += "（搜索词：`" + src.SearchTerm + "`）"
		}
		out = append(out, line)
	}
	return out
}

func writeBrowserLine(b *strings.Builder, gate orchestrate.BrowserGate) {
	if !gate.Needed {
		return
	}
	site := gate.Site
	if site == "" {
		site = gate.StartURL
	}
	line := "\n> 浏览器门禁：" + site
	if gate.WaitConfirm {
		line += "（需用户确认后再打开）"
	}
	if gate.LeaveOpen {
		line += "（摘要后保留页面）"
	}
	b.WriteString(line + "\n")
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}
