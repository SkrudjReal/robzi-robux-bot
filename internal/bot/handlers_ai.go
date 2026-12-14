package bot

import (
	"context"
	"fmt"
	"strings"

	"github.com/SkrudjReal/robzi-robux-bot/internal/ai"
	"github.com/SkrudjReal/robzi-robux-bot/internal/i18n"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
)

// handleAI streams a response from Codex OAuth or AGY OAuth inside an isolated
// per-chat HOME directory directly into Telegram Layer 236 Streaming RichMessage Drafts.
// Usage: /ai <prompt>  or  /ai agy <prompt>  or  /ai codex <prompt>
func (e *Engine) handleAI(ctx context.Context, ev *middleware.Event, args string) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	args = strings.TrimSpace(args)
	if args == "" {
		return e.SendHTML(ctx, ev.ChatID, rich.DefaultIcons.Sparkle.HTML()+" "+i18n.T(lang, "ai.usage"), nil)
	}
	if e.aiRunner == nil {
		return e.SendHTML(ctx, ev.ChatID, rich.DefaultIcons.Warning.HTML()+" "+i18n.T(lang, "ai.disabled"), nil)
	}

	backend := e.cfg.AIDefaultBackend
	prompt := args
	if strings.HasPrefix(strings.ToLower(args), "codex ") {
		backend = "codex"
		prompt = strings.TrimSpace(args[len("codex "):])
	} else if strings.HasPrefix(strings.ToLower(args), "agy ") {
		backend = "agy"
		prompt = strings.TrimSpace(args[len("agy "):])
	}

	profile := fmt.Sprintf("chat_%d", ev.ChatID)
	var (
		stream <-chan string
		err    error
		title  string
	)
	switch backend {
	case "agy":
		title = "AGY OAuth (Isolated HOME)"
		stream, err = e.aiRunner.StreamAGY(ctx, profile, prompt, nil)
	default:
		title = "Codex OAuth (Isolated HOME)"
		stream, err = e.aiRunner.StreamCodex(ctx, profile, prompt)
	}
	if err != nil {
		return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s <b>%s unavailable:</b> <code>%s</code>", rich.DefaultIcons.Warning.HTML(), title, err.Error()), nil)
	}

	_, err = e.StreamAIResponse(ctx, ev.ChatID, 0, title, stream, nil)
	return err
}

// handleDecide demonstrates calibrated Jev / Luna / Gemini / Laya decisions
// rendered inside a Bot API 10.2/10.3 RichMessage pageBlockTable.
func (e *Engine) handleDecide(ctx context.Context, ev *middleware.Event, text string) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	text = strings.TrimSpace(text)
	if text == "" {
		return e.SendHTML(ctx, ev.ChatID, rich.DefaultIcons.Terminal.HTML()+" "+i18n.T(lang, "decide.usage"), nil)
	}
	if e.decider == nil || !e.decider.Enabled() {
		return e.SendHTML(ctx, ev.ChatID, rich.DefaultIcons.Warning.HTML()+" "+i18n.T(lang, "decide.off"), nil)
	}

	ans, err := e.decider.Ask(ctx, "cmd_decide", text, []ai.Question{
		{
			Type:         "choice",
			Name:         "intent",
			Instructions: "Classify user message intent.",
			Choices: []ai.ChoiceOption{
				{Value: "question", Description: "Information request"},
				{Value: "task", Description: "Action or coding task"},
				{Value: "chat", Description: "Casual conversation"},
			},
		},
		{
			Type:         "predicate",
			Name:         "urgent",
			Instructions: "Is this request time-sensitive or urgent?",
		},
	})
	if err != nil {
		return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s Decision failed (fail-open): <code>%s</code>", rich.DefaultIcons.Warning.HTML(), err.Error()), nil)
	}

	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" Calibrated Decision")).
		Table("Judgment", true, true, true, [][]rich.TableCell{
			{{Text: rich.Bold(rich.Plain("Metric")), Header: true}, {Text: rich.Bold(rich.Plain("Value")), Header: true}},
			{{Text: rich.Plain("Provider")}, {Text: rich.Code(rich.Plain(e.cfg.AIDecisionProvider))}},
			{{Text: rich.Plain("Intent")}, {Text: rich.Bold(rich.Plain(ans["intent"].Choice))}},
			{{Text: rich.Plain("Urgent p")}, {Text: rich.Code(rich.Plain(fmt.Sprintf("%.2f", ans["urgent"].Probability)))}},
		}).
		FallbackHTML(fmt.Sprintf("%s <b>Decision (%s)</b>: intent=<code>%s</code>, urgent=%.2f",
			rich.DefaultIcons.Sparkle.HTML(), e.cfg.AIDecisionProvider, ans["intent"].Choice, ans["urgent"].Probability))

	return e.SendRichMessage(ctx, ev.ChatID, rm, nil)
}

// handleModels (/models [codex|agy|all] [refresh]) discovers live models from
// Codex CLI (app-server / models_cache.json) and Antigravity CLI (`agy models`).
func (e *Engine) handleModels(ctx context.Context, ev *middleware.Event, args string) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	if e.aiRunner == nil {
		return e.SendHTML(ctx, ev.ChatID, rich.DefaultIcons.Warning.HTML()+" "+i18n.T(lang, "ai.disabled"), nil)
	}
	provider := "all"
	refresh := false
	for _, tok := range strings.Fields(strings.ToLower(args)) {
		switch tok {
		case "codex", "agy", "all":
			provider = tok
		case "refresh", "reload":
			refresh = true
		}
	}

	models, err := e.aiRunner.ListModels(ctx, provider, refresh)
	if err != nil {
		return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s Model discovery failed: <code>%s</code>", rich.DefaultIcons.Warning.HTML(), err.Error()), nil)
	}

	rows := [][]rich.TableCell{
		{
			{Text: rich.Bold(rich.Plain("Provider")), Header: true},
			{Text: rich.Bold(rich.Plain("Model ID")), Header: true},
		},
	}
	limit := len(models)
	if limit > 20 {
		limit = 20
	}
	for _, m := range models[:limit] {
		rows = append(rows, []rich.TableCell{
			{Text: rich.Plain(m.Provider)},
			{Text: rich.Code(rich.Plain(m.ID))},
		})
	}

	title := i18n.T(lang, "models.title")
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" "+title)).
		Paragraph(
			rich.Plain("Defaults (medium): Codex="),
			rich.Code(rich.Plain(e.aiRunner.DefaultCodexModel())),
			rich.Plain(" · AGY="),
			rich.Code(rich.Plain(e.aiRunner.DefaultAGYModel())),
		).
		Table(fmt.Sprintf("Models (%d)", len(models)), true, true, true, rows).
		FallbackHTML(fmt.Sprintf("%s Discovered <b>%d</b> CLI models (Codex=<code>%s</code>, AGY=<code>%s</code>)",
			rich.DefaultIcons.Sparkle.HTML(), len(models), e.aiRunner.DefaultCodexModel(), e.aiRunner.DefaultAGYModel()))
	return e.SendRichMessage(ctx, ev.ChatID, rm, nil)
}
