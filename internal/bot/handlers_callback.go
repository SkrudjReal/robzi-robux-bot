package bot

import (
	"context"
	"fmt"
	"strings"

	"github.com/SkrudjReal/robzi-robux-bot/internal/i18n"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
)

func (e *Engine) handleCallback(ctx context.Context, ev *middleware.Event) error {
	if e.robuxSvc != nil {
		if handled, err := e.handleAdminCallback(ctx, ev); handled {
			return err
		}
	}
	lang, _ := e.userLang(ctx, ev.UserID)

	if strings.HasPrefix(ev.Data, "lang:set:") {
		if ev.ChatID != ev.UserID {
			return e.AnswerCallback(ctx, ev.QueryID, i18n.T(lang, "lang.pm_only"), true)
		}
		choice := strings.TrimPrefix(ev.Data, "lang:set:")
		eff, isAuto := e.setUserLang(ctx, ev.UserID, choice)
		info := i18n.Info(eff)
		toast := i18n.T(eff, "lang.toast_saved", info.Flag, info.Name)
		if isAuto {
			toast = i18n.T(eff, "lang.toast_auto", info.Flag, info.Name)
		}
		_ = e.AnswerCallback(ctx, ev.QueryID, toast, false)
		rm, kb := e.buildLangView(ctx, ev.UserID)
		return e.EditRichMessage(ctx, ev.ChatID, ev.MessageID, rm, kb)
	}

	switch ev.Data {
	case "menu:start":
		rm, kb := e.buildStartView(ctx, ev.UserID, "", ev.ChatID == ev.UserID)
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		if e.cfg.StartPreviewURL != "" {
			opt := WebPreviewOptions{
				URL:        e.cfg.StartPreviewURL,
				AboveText:  e.cfg.StartPreviewAbove,
				SmallMedia: e.cfg.StartPreviewSmall,
			}
			if err := e.EditHTMLWithPreview(ctx, ev.ChatID, ev.MessageID, rm.RawFallbackHTML(), opt, kb); err == nil {
				return nil
			}
		}
		return e.EditRichMessage(ctx, ev.ChatID, ev.MessageID, rm, kb)

	case "menu:help":
		rm, kb := e.buildHelpView(ctx, ev.UserID, ev.ChatID == ev.UserID)
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		return e.EditRichMessage(ctx, ev.ChatID, ev.MessageID, rm, kb)

	case "menu:lang":
		if ev.ChatID != ev.UserID {
			return e.AnswerCallback(ctx, ev.QueryID, i18n.T(lang, "lang.pm_only"), true)
		}
		rm, kb := e.buildLangView(ctx, ev.UserID)
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		return e.EditRichMessage(ctx, ev.ChatID, ev.MessageID, rm, kb)

	case "demo:html":
		_ = e.AnswerCallback(ctx, ev.QueryID, i18n.T(lang, "cb.html_toast"), false)
		htmlDemo := fmt.Sprintf(
			"%s <b>HTML + Premium Emoji Demo</b>\n\n"+
				"%s Works with <code>&lt;tg-emoji&gt;</code> converted directly into MTProto <code>messageEntityCustomEmoji</code>.\n"+
				"<tg-spoiler>Spoiler text rendered via MTProto entities</tg-spoiler>\n"+
				"<blockquote expandable>%s Expandable blockquote with custom emoji inside!</blockquote>",
			rich.DefaultIcons.Sparkle.HTML(),
			rich.DefaultIcons.Check.HTML(),
			rich.DefaultIcons.Rocket.HTML(),
		)
		kb := rich.NewKeyboard().
			Row(rich.CallbackButton(i18n.T(lang, "btn.back_start"), "menu:start", rich.StylePrimary, rich.DefaultIcons.Rocket.ID))
		return e.SendHTML(ctx, ev.ChatID, htmlDemo, kb)

	case "menu:close":
		_ = e.AnswerCallback(ctx, ev.QueryID, i18n.T(lang, "cb.closed"), false)
		return e.DeleteMessages(ctx, ev.ChatID, []int32{ev.MessageID})

	default:
		return e.AnswerCallback(ctx, ev.QueryID, i18n.T(lang, "cb.unknown"), true)
	}
}
