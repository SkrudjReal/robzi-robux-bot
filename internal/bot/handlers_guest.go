package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/ai"
	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/i-execute/GTG/tl"
)

// handleGuestQuery serves Bot API 10.0 Guest Mode queries (updateBotGuestChatQuery#cdd4093d)
// mirroring inline commands without requiring the bot to be added to the group/channel:
//   - "@bot card <text>"   -> styled Layer 236 RichMessage card
//   - "@bot chat"          -> bot stats & invite button
//   - "@bot help"          -> Guest Mode + Inline command guide
//   - "@bot decide <text>" -> calibrated AI decision rendered in pageBlockTable
//   - "@bot <prompt>"      -> context-aware guest reply (inspects reference_messages)
//
// Prerequisite: enable Guest Mode in @BotFather (Bot Settings -> Guest Mode) or via
// Bot API 10.5 bots.setBotSettings (BOT_AUTO_CONFIGURE_SETTINGS=true).
func (e *Engine) handleGuestQuery(ctx context.Context, ev *middleware.Event) error {
	query := stripBotMention(ev.Text, e.BotUsername())
	refCount := 0
	if refs, ok := ev.Raw.Fields["reference_messages"].([]any); ok {
		refCount = len(refs)
	}

	_ = e.broker.Publish(ctx, domain.AuditEvent{
		Type:      "guest.queried",
		UserID:    ev.UserID,
		ChatID:    ev.ChatID,
		Payload:   map[string]any{"query": query, "references": refCount},
		Timestamp: time.Now().UTC(),
	})

	lower := strings.ToLower(query)
	var result tl.Dynamic

	switch {
	case strings.HasPrefix(lower, "card"):
		body := strings.TrimSpace(query[len("card"):])
		if body == "" {
			body = "RichMessage card delivered via Bot API 10.0 Guest Mode (bot did not join this chat)."
		}
		result = e.guestRichResult("guest-card", "Guest RichMessage Card", body)

	case strings.HasPrefix(lower, "chat"):
		result = e.inlineChatCard(ctx, "guestChat")

	case strings.HasPrefix(lower, "help"):
		result = e.guestHelpResult()

	case strings.HasPrefix(lower, "decide "):
		result = e.guestDecideResult(ctx, strings.TrimSpace(query[len("decide "):]))

	default:
		body := query
		if body == "" {
			body = fmt.Sprintf("Guest Mode active! Try @%s card <text>, @%s chat, @%s decide <text>, or @%s help.",
				e.BotUsername(), e.BotUsername(), e.BotUsername(), e.BotUsername())
		} else if refCount > 0 {
			body = fmt.Sprintf("%s\n\nContext attached: %d referenced message(s).", body, refCount)
		}
		result = e.guestRichResult("guest-reply", "Guest Mode Reply", body)
	}

	_, err := e.managed.Call(ctx, tl.Dynamic{
		Name: "messages.setBotGuestChatResult",
		Fields: map[string]any{
			"query_id": ev.QueryID,
			"result":   result,
		},
	})
	return err
}

func (e *Engine) guestRichResult(id, title, body string) tl.Dynamic {
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" "+title)).
		Paragraph(rich.Plain(body))

	kb := rich.NewKeyboard().
		Row(
			rich.URLButton("Open Bot", fmt.Sprintf("https://t.me/%s?start=guest", e.BotUsername()), rich.StylePrimary, rich.DefaultIcons.WebApp.ID),
			rich.SwitchInlineButton("Try Inline", "card ", false, nil, rich.StyleDefault, rich.DefaultIcons.Search.ID),
		)

	return tl.Dynamic{
		Name: "inputBotInlineResult",
		Fields: map[string]any{
			"flags":       int32((1 << 1) | (1 << 2)),
			"id":          id,
			"type":        "article",
			"title":       title,
			"description": body,
			"send_message": tl.Dynamic{
				Name: "inputBotInlineMessageRichMessage",
				Fields: map[string]any{
					"flags":        int32(1 << 2),
					"reply_markup": kb.BuildTL(),
					"rich_message": rm.BuildTL(),
				},
			},
		},
	}
}

func (e *Engine) guestHelpResult() tl.Dynamic {
	botHandle := e.BotUsername()
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Terminal), rich.Plain(" Guest Mode Commands")).
		List(
			rich.Concat(rich.Code(rich.Plain("@"+botHandle+" card <text>")), rich.Plain(" — RichMessage card without joining chat")),
			rich.Concat(rich.Code(rich.Plain("@"+botHandle+" chat")), rich.Plain(" — Bot & group statistics")),
			rich.Concat(rich.Code(rich.Plain("@"+botHandle+" decide <text>")), rich.Plain(" — Calibrated AI decision table")),
			rich.Concat(rich.Code(rich.Plain("@"+botHandle+" help")), rich.Plain(" — Guest Mode reference")),
		)

	return tl.Dynamic{
		Name: "inputBotInlineResult",
		Fields: map[string]any{
			"flags":       int32((1 << 1) | (1 << 2)),
			"id":          "guest-help",
			"type":        "article",
			"title":       "Guest Mode Guide",
			"description": "card · chat · decide · help",
			"send_message": tl.Dynamic{
				Name: "inputBotInlineMessageRichMessage",
				Fields: map[string]any{
					"flags":        int32(0),
					"rich_message": rm.BuildTL(),
				},
			},
		},
	}
}

func (e *Engine) guestDecideResult(ctx context.Context, text string) tl.Dynamic {
	if e.decider == nil || !e.decider.Enabled() || text == "" {
		return e.guestRichResult("guest-decide-off", "Guest Decision", "Set AI_DECISION_PROVIDER=luna|jev|gemini|laya to classify messages in Guest Mode.")
	}
	ans, err := e.decider.Ask(ctx, "guest_decide", text, []ai.Question{
		{
			Type:         "choice",
			Name:         "intent",
			Instructions: "Classify user message intent.",
			Choices: []ai.ChoiceOption{
				{Value: "question", Description: "Question"},
				{Value: "task", Description: "Action or task"},
				{Value: "chat", Description: "Casual chat"},
			},
		},
		{
			Type:         "predicate",
			Name:         "urgent",
			Instructions: "Is this request urgent?",
		},
	})
	if err != nil {
		return e.guestRichResult("guest-decide-err", "Guest Decision Error", err.Error())
	}

	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" Guest Mode Decision")).
		Table("Judgment", true, true, true, [][]rich.TableCell{
			{{Text: rich.Bold(rich.Plain("Metric")), Header: true}, {Text: rich.Bold(rich.Plain("Value")), Header: true}},
			{{Text: rich.Plain("Intent")}, {Text: rich.Bold(rich.Plain(ans["intent"].Choice))}},
			{{Text: rich.Plain("Urgent p")}, {Text: rich.Code(rich.Plain(fmt.Sprintf("%.2f", ans["urgent"].Probability)))}},
		})

	return tl.Dynamic{
		Name: "inputBotInlineResult",
		Fields: map[string]any{
			"flags":       int32((1 << 1) | (1 << 2)),
			"id":          "guest-decide",
			"type":        "article",
			"title":       "Calibrated Decision",
			"description": ans["intent"].Choice,
			"send_message": tl.Dynamic{
				Name: "inputBotInlineMessageRichMessage",
				Fields: map[string]any{
					"flags":        int32(0),
					"rich_message": rm.BuildTL(),
				},
			},
		},
	}
}

// handleGuestInfo (/guest) reports live Inline Mode and Guest Mode status from
// Telegram user flags and shows how to enable them in @BotFather or Bot API 10.5.
func (e *Engine) handleGuestInfo(ctx context.Context, ev *middleware.Event) error {
	botHandle := e.BotUsername()
	inlineState := "OFF (enable /setinline in @BotFather)"
	if e.InlineEnabled() {
		inlineState = "ON"
	}
	guestState := "OFF (enable Guest Mode in @BotFather -> Bot Settings)"
	if e.GuestChatEnabled() {
		guestState = "ON"
	}

	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Shield), rich.Plain(" Inline & Guest Mode Status")).
		Table("Bot Capabilities", true, true, true, [][]rich.TableCell{
			{{Text: rich.Bold(rich.Plain("Feature")), Header: true}, {Text: rich.Bold(rich.Plain("Status")), Header: true}},
			{{Text: rich.Plain("Inline Mode")}, {Text: rich.Code(rich.Plain(inlineState))}},
			{{Text: rich.Plain("Guest Mode (10.0)")}, {Text: rich.Code(rich.Plain(guestState))}},
		}).
		Paragraph(
			rich.Plain("In any chat (even without adding the bot), mention "),
			rich.Code(rich.Plain("@"+botHandle+" card Hello")),
			rich.Plain(" or "),
			rich.Code(rich.Plain("@"+botHandle+" help")),
			rich.Plain("."),
		).
		Blockquote(
			true,
			rich.Plain("Setup in @BotFather"),
			rich.Plain("1. Run /setinline in @BotFather to enable Inline Mode.\n2. Enable Guest Mode in @BotFather -> Bot Settings (or set BOT_AUTO_CONFIGURE_SETTINGS=true for Bot API 10.5 bots.setBotSettings)."),
		).
		FallbackHTML(fmt.Sprintf(
			"%s <b>Inline &amp; Guest Mode</b>\n• Inline Mode: <code>%s</code>\n• Guest Mode: <code>%s</code>\n\nEnable <code>/setinline</code> and <b>Guest Mode</b> in <b>@BotFather</b>.",
			rich.DefaultIcons.Shield.HTML(), inlineState, guestState,
		))

	kb := rich.NewKeyboard().
		Row(
			rich.SwitchInlineButton("Test Inline Mode", "card Hello!", false, nil, rich.StylePrimary, rich.DefaultIcons.Search.ID),
			rich.CallbackButton("Help", "menu:help", rich.StyleDefault, rich.DefaultIcons.Terminal.ID),
		)
	return e.SendRichMessage(ctx, ev.ChatID, rm, kb)
}

func stripBotMention(text, botUsername string) string {
	text = strings.TrimSpace(text)
	if botUsername == "" {
		return text
	}
	mention := "@" + strings.ToLower(botUsername)
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, mention) {
		return strings.TrimSpace(text[len(mention):])
	}
	return text
}
