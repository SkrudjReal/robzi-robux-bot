package bot

import (
	"context"
	"fmt"
	"strings"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/i18n"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
)

const langAuto = "auto"

// userLang resolves the effective UI language for userID:
//  1. Explicit global preference set by the user in PM (cached + DB)
//  2. Auto-detected Telegram interface lang_code from MTProto updates
//  3. Fallback to English ("en")
func (e *Engine) userLang(ctx context.Context, userID int64) (code string, isAuto bool) {
	if userID != 0 {
		e.mu.RLock()
		pref, hasPref := e.userPrefLang[userID]
		tgLang := e.userTGLang[userID]
		e.mu.RUnlock()

		if !hasPref && e.repo != nil {
			if u, ok, err := e.repo.GetUser(ctx, userID); err == nil && ok && u.LanguageCode != "" {
				pref = u.LanguageCode
				hasPref = true
				e.mu.Lock()
				e.userPrefLang[userID] = pref
				e.mu.Unlock()
			}
		}
		if hasPref && pref != "" && pref != langAuto && i18n.IsSupported(pref) {
			return i18n.Normalize(pref), false
		}
		if tgLang != "" {
			return i18n.Normalize(tgLang), true
		}
	}
	return i18n.DefaultLang, true
}

func (e *Engine) setUserLang(ctx context.Context, userID int64, choice string) (effective string, isAuto bool) {
	choice = strings.ToLower(strings.TrimSpace(choice))
	if choice != langAuto && !i18n.IsSupported(choice) {
		choice = langAuto
	}
	e.mu.Lock()
	e.userPrefLang[userID] = choice
	tgLang := e.userTGLang[userID]
	e.mu.Unlock()

	if e.repo != nil && userID != 0 {
		_ = e.repo.UpsertUser(ctx, domain.User{
			ID:           userID,
			LanguageCode: choice,
			IsAdmin:      e.cfg.IsAdmin(userID),
		})
	}
	if choice == langAuto {
		return i18n.Normalize(tgLang), true
	}
	return i18n.Normalize(choice), false
}

func (e *Engine) handleLang(ctx context.Context, ev *middleware.Event) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	if ev.ChatID != ev.UserID {
		rm := rich.NewMessage().
			Title(rich.Plain("🌐 " + i18n.T(lang, "lang.title"))).
			Paragraph(rich.Plain(i18n.T(lang, "lang.pm_only"))).
			FallbackHTML("🌐 <b>" + i18n.T(lang, "lang.title") + "</b>\n" + i18n.T(lang, "lang.pm_only"))
		kb := rich.NewKeyboard().
			Row(rich.URLButton(i18n.T(lang, "btn.lang_pm"), fmt.Sprintf("https://t.me/%s?start=lang", e.BotUsername()), rich.StylePrimary, 0))
		if err := e.SendEphemeralRich(ctx, ev.ChatID, ev.UserID, 0, rm, kb); err == nil {
			return nil
		}
		return e.SendRichMessage(ctx, ev.ChatID, rm, kb)
	}
	rm, kb := e.buildLangView(ctx, ev.UserID)
	return e.SendRichMessage(ctx, ev.ChatID, rm, kb)
}

func (e *Engine) buildLangView(ctx context.Context, userID int64) (*rich.Message, *rich.Keyboard) {
	lang, isAuto := e.userLang(ctx, userID)
	info := i18n.Info(lang)

	statusKey := "lang.current_manual"
	if isAuto {
		statusKey = "lang.current_auto"
	}
	statusLine := i18n.T(lang, statusKey, info.Flag, info.Name)

	rm := rich.NewMessage().
		Title(rich.Plain("🌐 " + i18n.T(lang, "lang.title"))).
		Paragraph(rich.Bold(rich.Plain(statusLine))).
		Paragraph(rich.Plain(i18n.T(lang, "lang.desc"))).
		FallbackHTML(fmt.Sprintf("🌐 <b>%s</b>\n<b>%s</b>\n\n%s",
			i18n.T(lang, "lang.title"), statusLine, i18n.T(lang, "lang.desc")))

	kb := rich.NewKeyboard()
	langs := i18n.Supported()
	for i := 0; i < len(langs); i += 2 {
		var row []rich.InlineButton
		for j := i; j < i+2 && j < len(langs); j++ {
			l := langs[j]
			label := fmt.Sprintf("%s %s", l.Flag, l.Name)
			style := rich.StyleDefault
			if !isAuto && l.Code == lang {
				label = "✓ " + label
				style = rich.StylePrimary
			}
			row = append(row, rich.CallbackButton(label, "lang:set:"+l.Code, style, 0))
		}
		kb.Row(row...)
	}

	autoLabel := "🔄 " + i18n.T(lang, "btn.lang_auto")
	autoStyle := rich.StyleDefault
	if isAuto {
		autoLabel = "✓ " + autoLabel
		autoStyle = rich.StyleSuccess
	}
	kb.Row(
		rich.CallbackButton(autoLabel, "lang:set:"+langAuto, autoStyle, 0),
		rich.CallbackButton(i18n.T(lang, "btn.back_start"), "menu:start", rich.StyleDefault, rich.DefaultIcons.Rocket.ID),
	)
	return rm, kb
}
