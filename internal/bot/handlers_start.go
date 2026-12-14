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
)

func (e *Engine) handleStart(ctx context.Context, ev *middleware.Event, payload string) error {
	_ = e.repo.UpsertUser(ctx, domain.User{
		ID:      ev.UserID,
		IsAdmin: e.cfg.IsAdmin(ev.UserID),
	})
	_ = e.broker.Publish(ctx, domain.AuditEvent{
		Type:      "user.started",
		UserID:    ev.UserID,
		ChatID:    ev.ChatID,
		Payload:   map[string]any{"start_param": payload},
		Timestamp: time.Now().UTC(),
	})

	if strings.EqualFold(strings.TrimSpace(payload), "lang") {
		return e.handleLang(ctx, ev)
	}

	if e.robuxSvc != nil {
		e.setAdminInputState(ev.UserID, "")
		if !e.isPanelAdmin(ev.UserID) {
			return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf(
				"%s <b>Доступ ограничен</b>\n\nЭтот бот — приватная админ-панель автовыдачи <code>robzi.store</code>.\nВаш Telegram ID: <code>%d</code>",
				rich.DefaultIcons.Lock.HTML(), ev.UserID,
			), nil)
		}
		body, kb := e.buildAdminDashboard(ctx, true)
		return e.SendHTML(ctx, ev.ChatID, body, kb)
	}

	rm, kb := e.buildStartView(ctx, ev.UserID, payload, ev.ChatID == ev.UserID)
	if e.cfg.StartPreviewURL != "" {
		opt := WebPreviewOptions{
			URL:        e.cfg.StartPreviewURL,
			AboveText:  e.cfg.StartPreviewAbove,
			SmallMedia: e.cfg.StartPreviewSmall,
		}
		if err := e.SendHTMLWithPreview(ctx, ev.ChatID, rm.RawFallbackHTML(), opt, kb); err == nil {
			return nil
		}
	}
	return e.SendRichMessage(ctx, ev.ChatID, rm, kb)
}

func (e *Engine) handleMiniAppShortcut(ctx context.Context, ev *middleware.Event) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.WebApp), rich.Plain(" "+i18n.T(lang, "miniapp.title"))).
		Paragraph(rich.Plain(i18n.T(lang, "miniapp.body"))).
		FallbackHTML(fmt.Sprintf("%s <b>%s</b>\n%s", rich.DefaultIcons.WebApp.HTML(), i18n.T(lang, "miniapp.title"), i18n.T(lang, "miniapp.body")))

	kb := rich.NewKeyboard().
		Row(e.miniAppButton(ev.ChatID == ev.UserID, i18n.T(lang, "btn.miniapp"), rich.StylePrimary))
	return e.SendRichMessage(ctx, ev.ChatID, rm, kb)
}

func (e *Engine) miniAppButton(isPrivate bool, label string, style rich.ButtonStyle) rich.InlineButton {
	if isPrivate {
		return rich.WebAppButton(label, e.cfg.WebAppPublicURL, style, rich.DefaultIcons.WebApp.ID)
	}
	target := e.cfg.WebAppPublicURL
	if u := e.BotUsername(); u != "" {
		target = fmt.Sprintf("https://t.me/%s?start=miniapp", u)
	}
	return rich.URLButton(label, target, style, rich.DefaultIcons.WebApp.ID)
}

func (e *Engine) buildStartView(ctx context.Context, userID int64, startParam string, isPrivate bool) (*rich.Message, *rich.Keyboard) {
	lang, _ := e.userLang(ctx, userID)
	stats, _ := e.repo.Stats(ctx)
	subtitle := i18n.T(lang, "start.subtitle")
	if startParam != "" {
		subtitle += " · " + startParam
	}

	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" "+i18n.T(lang, "start.title"))).
		Subtitle(rich.Plain(subtitle)).
		Paragraph(
			rich.Emoji(rich.DefaultIcons.Rocket),
			rich.Plain(" "+i18n.T(lang, "start.body")),
		).
		List(
			rich.Concat(rich.Emoji(rich.DefaultIcons.Check), rich.Plain(" "+i18n.T(lang, "start.users", stats.Users))),
			rich.Concat(rich.Emoji(rich.DefaultIcons.Group), rich.Plain(" "+i18n.T(lang, "start.groups", stats.ActiveChats))),
			rich.Concat(rich.Emoji(rich.DefaultIcons.Shield), rich.Plain(" "+i18n.T(lang, "start.stack", e.cfg.DBDriver, e.cfg.CacheDriver, e.cfg.BrokerDriver))),
		).
		Blockquote(
			true,
			rich.Plain(i18n.T(lang, "start.tip_caption")),
			rich.Plain(i18n.T(lang, "start.tip_body", e.BotUsername())),
		).
		FallbackHTML(fmt.Sprintf(
			"%s <b>%s</b>\n<i>%s</i>\n\n"+
				"%s %s\n\n"+
				"%s %s\n"+
				"%s %s\n"+
				"%s <code>%s</code>\n\n"+
				"<blockquote expandable>%s</blockquote>",
			rich.DefaultIcons.Sparkle.HTML(), i18n.T(lang, "start.title"),
			subtitle,
			rich.DefaultIcons.Rocket.HTML(), i18n.T(lang, "start.body"),
			rich.DefaultIcons.Check.HTML(), i18n.T(lang, "start.users", stats.Users),
			rich.DefaultIcons.Group.HTML(), i18n.T(lang, "start.groups", stats.ActiveChats),
			rich.DefaultIcons.Shield.HTML(), i18n.T(lang, "start.stack", e.cfg.DBDriver, e.cfg.CacheDriver, e.cfg.BrokerDriver),
			i18n.T(lang, "start.tip_body", e.BotUsername()),
		))

	// Restrained color hierarchy: 1 primary CTA, all secondary actions neutral with white iOS icons.
	kb := rich.NewKeyboard().
		Row(
			e.miniAppButton(isPrivate, i18n.T(lang, "btn.miniapp"), rich.StylePrimary),
		).
		Row(
			rich.NeutralCallback(i18n.T(lang, "btn.help"), "menu:help", rich.DefaultIcons.Help.ID),
			rich.NeutralCallback(i18n.T(lang, "btn.html_demo"), "demo:html", rich.DefaultIcons.Terminal.ID),
		)

	if isPrivate {
		info := i18n.Info(lang)
		kb.Row(
			rich.NeutralCallback(fmt.Sprintf("%s (%s)", i18n.T(lang, "btn.lang"), info.Flag), "menu:lang", rich.DefaultIcons.Settings.ID),
			rich.NeutralSwitchInline(
				i18n.T(lang, "btn.inline_any"),
				"card ",
				false,
				[]string{"inlineQueryPeerTypePM", "inlineQueryPeerTypeChat", "inlineQueryPeerTypeMegagroup"},
				rich.DefaultIcons.Search.ID,
			),
		)
	} else {
		kb.Row(
			rich.NeutralSwitchInline(
				i18n.T(lang, "btn.inline_any"),
				"card ",
				false,
				[]string{"inlineQueryPeerTypePM", "inlineQueryPeerTypeChat", "inlineQueryPeerTypeMegagroup"},
				rich.DefaultIcons.Search.ID,
			),
		)
	}

	return rm, kb.EnforceRestraint(1)
}
