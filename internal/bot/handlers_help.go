package bot

import (
	"context"
	"fmt"

	"github.com/SkrudjReal/robzi-robux-bot/internal/i18n"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
)

func (e *Engine) handleHelp(ctx context.Context, ev *middleware.Event) error {
	rm, kb := e.buildHelpView(ctx, ev.UserID, ev.ChatID == ev.UserID)
	if ev.Raw.Name == "ephemeralMessage" {
		if err := e.SendEphemeralRich(ctx, ev.ChatID, ev.UserID, 0, rm, kb); err == nil {
			return nil
		}
	}
	return e.SendRichMessage(ctx, ev.ChatID, rm, kb)
}

func (e *Engine) buildHelpView(ctx context.Context, userID int64, isPrivate bool) (*rich.Message, *rich.Keyboard) {
	lang, _ := e.userLang(ctx, userID)
	stats, _ := e.repo.Stats(ctx)
	botHandle := e.BotUsername()
	if botHandle == "" {
		botHandle = "your_bot"
	}

	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Terminal), rich.Plain(" "+i18n.T(lang, "help.title"))).
		List(
			rich.Concat(rich.Code(rich.Plain("/start")), rich.Plain(i18n.T(lang, "help.cmd_start"))),
			rich.Concat(rich.Code(rich.Plain("/lang")), rich.Plain(i18n.T(lang, "help.cmd_lang"))),
			rich.Concat(rich.Code(rich.Plain("/guest")), rich.Plain(i18n.T(lang, "help.cmd_guest"))),
			rich.Concat(rich.Code(rich.Plain("/ephemeral")), rich.Plain(i18n.T(lang, "help.cmd_ephemeral"))),
			rich.Concat(rich.Code(rich.Plain("/ai")), rich.Plain(i18n.T(lang, "help.cmd_ai"))),
			rich.Concat(rich.Code(rich.Plain("/models")), rich.Plain(i18n.T(lang, "help.cmd_models"))),
			rich.Concat(rich.Code(rich.Plain("/decide")), rich.Plain(i18n.T(lang, "help.cmd_decide"))),
			rich.Concat(rich.Code(rich.Plain("/checklist")), rich.Plain(i18n.T(lang, "help.cmd_checklist"))),
			rich.Concat(rich.Code(rich.Plain("/chatinfo")), rich.Plain(i18n.T(lang, "help.cmd_chatinfo"))),
		).
		CodeBlock("text", fmt.Sprintf("@%s                 # browse inline or guest catalog\n@%s card <text>     # send styled RichMessage card\n@%s chat            # share group status/invite card\n@%s decide <text>   # guest calibrated AI decision\n@%s help            # share quick command guide", botHandle, botHandle, botHandle, botHandle, botHandle)).
		Blockquote(
			true,
			rich.Plain(i18n.T(lang, "help.stack_caption")),
			rich.Plain(fmt.Sprintf("DB: %s | Cache/Throttle: %s (%d req / %s) | Broker: %s | Users: %d | Active Chats: %d",
				e.cfg.DBDriver, e.cfg.CacheDriver, e.cfg.ThrottleBurst, e.cfg.ThrottleWindow, e.cfg.BrokerDriver, stats.Users, stats.ActiveChats)),
		).
		FallbackHTML(fmt.Sprintf(
			"%s <b>%s</b>\n\n• <code>/start</code>, <code>/help</code>, <code>/lang</code>, <code>/guest</code>, <code>/ai</code>, <code>/models</code>, <code>/decide</code>, <code>/ephemeral</code>, <code>/checklist</code>\n\n%s <code>@%s card Hello</code>\n<blockquote expandable>DB=%s · Cache=%s · Broker=%s · Users=%d · ActiveGroups=%d</blockquote>",
			rich.DefaultIcons.Terminal.HTML(), i18n.T(lang, "help.title"),
			rich.DefaultIcons.Search.HTML(), botHandle,
			e.cfg.DBDriver, e.cfg.CacheDriver, e.cfg.BrokerDriver, stats.Users, stats.ActiveChats,
		))

	kb := rich.NewKeyboard().
		Row(
			rich.NeutralCallback(i18n.T(lang, "btn.back_start"), "menu:start", rich.DefaultIcons.Back.ID),
			e.miniAppButton(isPrivate, i18n.T(lang, "btn.miniapp_short"), rich.StylePrimary),
		)
	if isPrivate {
		info := i18n.Info(lang)
		kb.Row(
			rich.NeutralCallback(fmt.Sprintf("%s (%s)", i18n.T(lang, "btn.lang"), info.Flag), "menu:lang", rich.DefaultIcons.Settings.ID),
			rich.DangerCallback(i18n.T(lang, "btn.close"), "menu:close", rich.DefaultIcons.Close.ID),
		)
	} else {
		kb.Row(
			rich.NeutralSwitchInline(i18n.T(lang, "btn.inline_here"), "card Hello!", true, nil, rich.DefaultIcons.Search.ID),
			rich.DangerCallback(i18n.T(lang, "btn.close"), "menu:close", rich.DefaultIcons.Close.ID),
		)
	}

	return rm, kb.EnforceRestraint(1)
}
