package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/i18n"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/i-execute/GTG/tl"
)

// handleInlineQuery serves structured inline commands across PMs, groups, and channels:
//   - "@bot"               -> interactive catalog (Rich card, Chat info, Help, Mini App)
//   - "@bot card <text>"   -> sends a styled Layer 236 RichMessage card with Premium Emoji
//   - "@bot chat"          -> group-friendly status & invite card
//   - "@bot help"          -> quick inline command reference
func (e *Engine) handleInlineQuery(ctx context.Context, ev *middleware.Event) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	query := strings.TrimSpace(ev.Text)
	peerType := ""
	if pt, ok := ev.Raw.Fields["peer_type"].(tl.Dynamic); ok {
		peerType = pt.Name
	}

	_ = e.broker.Publish(ctx, domain.AuditEvent{
		Type:      "inline.queried",
		UserID:    ev.UserID,
		Payload:   map[string]any{"query": query, "peer_type": peerType},
		Timestamp: time.Now().UTC(),
	})

	lower := strings.ToLower(query)
	var results []any

	switch {
	case strings.HasPrefix(lower, "card"):
		body := strings.TrimSpace(query[len("card"):])
		if body == "" {
			body = "Custom RichMessage sent via inline mode!"
		}
		results = append(results, e.inlineRichCard(lang, "card-custom", i18n.T(lang, "inline.card_scope"), body, peerType))

	case strings.HasPrefix(lower, "chat"):
		results = append(results, e.inlineChatCard(ctx, peerType))

	case strings.HasPrefix(lower, "help"):
		results = append(results, e.inlineHelpCard())

	default:
		// Default catalog — tailored to whether the user invoked inline in a group or PM.
		if query != "" {
			results = append(results, e.inlineRichCard(lang, "card-quick", i18n.T(lang, "inline.card_scope")+": "+query, query, peerType))
		}
		results = append(results,
			e.inlineRichCard(lang, "card-demo", "Demo RichMessage + Premium Emoji", "Native MTProto Layer 236 RichMessage card.", peerType),
			e.inlineChatCard(ctx, peerType),
			e.inlineHelpCard(),
		)
	}

	flags := int32(1 << 4) // switch_webview
	_, err := e.managed.Call(ctx, tl.Dynamic{
		Name: "messages.setInlineBotResults",
		Fields: map[string]any{
			"flags":      flags,
			"query_id":   ev.QueryID,
			"results":    results,
			"cache_time": int32(15),
			"switch_webview": tl.Dynamic{
				Name: "inlineBotWebView",
				Fields: map[string]any{
					"text": i18n.T(lang, "btn.miniapp"),
					"url":  e.cfg.WebAppPublicURL,
				},
			},
		},
	})
	return err
}

func (e *Engine) inlineRichCard(lang, id, title, body, peerType string) tl.Dynamic {
	scopeLabel := i18n.T(lang, "inline.card_scope")
	if peerType == "inlineQueryPeerTypeChat" || peerType == "inlineQueryPeerTypeMegagroup" {
		scopeLabel = i18n.T(lang, "inline.group_scope")
	}
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" "+scopeLabel)).
		Paragraph(rich.Plain(body))

	// Note: Telegram rejects keyboardButtonWebView inside inline result reply_markup
	// (RPC 400 BUTTON_TYPE_INVALID). Mini App launch for inline queries is attached
	// via switch_webview in messages.setInlineBotResults above; inside the card use URLButton.
	kb := rich.NewKeyboard().
		Row(
			rich.URLButton(i18n.T(lang, "btn.open_bot"), fmt.Sprintf("https://t.me/%s?start=inline", e.BotUsername()), rich.StylePrimary, rich.DefaultIcons.WebApp.ID),
			rich.SwitchInlineButton(i18n.T(lang, "btn.send_another"), "card ", true, nil, rich.StyleDefault, rich.DefaultIcons.Search.ID),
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

func (e *Engine) inlineChatCard(ctx context.Context, peerType string) tl.Dynamic {
	stats, _ := e.repo.Stats(ctx)
	htmlBody := fmt.Sprintf(
		"%s <b>GTG Bot — Chat Overview</b>\n%s Active groups in DB: <b>%d</b> · Users: <b>%d</b>\nContext: <code>%s</code>",
		rich.DefaultIcons.Group.HTML(),
		rich.DefaultIcons.Check.HTML(),
		stats.ActiveChats, stats.Users, peerType,
	)
	text, ents, _ := rich.ParseHTML(htmlBody)
	msgFlags := int32(1 << 2)
	msgFields := map[string]any{
		"message": text,
		"reply_markup": rich.NewKeyboard().
			Row(rich.URLButton("Add Bot to Group", fmt.Sprintf("https://t.me/%s?startgroup=welcome", e.BotUsername()), rich.StyleSuccess, rich.DefaultIcons.Group.ID)).
			BuildTL(),
	}
	if len(ents) > 0 {
		msgFlags |= 1 << 1
		msgFields["entities"] = ents
	}
	msgFields["flags"] = msgFlags

	return tl.Dynamic{
		Name: "inputBotInlineResult",
		Fields: map[string]any{
			"flags":       int32((1 << 1) | (1 << 2)),
			"id":          "chat-overview",
			"type":        "article",
			"title":       "Share Bot & Group Stats",
			"description": fmt.Sprintf("Active groups: %d · Users: %d", stats.ActiveChats, stats.Users),
			"send_message": tl.Dynamic{
				Name:   "inputBotInlineMessageText",
				Fields: msgFields,
			},
		},
	}
}

func (e *Engine) inlineHelpCard() tl.Dynamic {
	botHandle := e.BotUsername()
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Terminal), rich.Plain(" Inline Commands")).
		List(
			rich.Concat(rich.Code(rich.Plain("@"+botHandle+" card <text>")), rich.Plain(" — RichMessage card")),
			rich.Concat(rich.Code(rich.Plain("@"+botHandle+" chat")), rich.Plain(" — Group stats & invite button")),
			rich.Concat(rich.Code(rich.Plain("@"+botHandle+" help")), rich.Plain(" — Inline usage guide")),
		)

	return tl.Dynamic{
		Name: "inputBotInlineResult",
		Fields: map[string]any{
			"flags":       int32((1 << 1) | (1 << 2)),
			"id":          "inline-help",
			"type":        "article",
			"title":       "Inline Commands Guide",
			"description": "card <text> · chat · help",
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
