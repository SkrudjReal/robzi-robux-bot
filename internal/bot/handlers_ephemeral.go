package bot

import (
	"context"
	"fmt"

	"github.com/SkrudjReal/robzi-robux-bot/internal/i18n"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/i-execute/GTG/tl"
)

// SendEphemeralRich sends a Bot API 10.2–10.4 ephemeral message
// (ephemeral.sendMessage#ba8d5f35) visible only to receiverUserID and the bot.
func (e *Engine) SendEphemeralRich(ctx context.Context, chatID, receiverUserID int64, queryID int64, rm *rich.Message, kb *rich.Keyboard) error {
	receiver, err := e.inputUserByID(receiverUserID)
	if err != nil {
		return err
	}
	flags := int32(1 << 4) // rich_message
	fields := map[string]any{
		"receiver_id":  receiver,
		"message":      "",
		"rich_message": rm.BuildTL(),
		"random_id":    randomInt64(),
	}
	if peer, ok := e.entities.PeerByID(chatID); ok && chatID != 0 {
		flags |= 1 << 8 // peer
		fields["peer"] = peer
	}
	if queryID != 0 {
		flags |= 1 << 0
		fields["query_id"] = queryID
	}
	if kb != nil {
		flags |= 1 << 3
		fields["reply_markup"] = kb.BuildTL()
	}
	fields["flags"] = flags
	_, err = e.managed.Call(ctx, tl.Dynamic{Name: "ephemeral.sendMessage", Fields: fields})
	return err
}

// EditEphemeralRich updates an existing ephemeral message (ephemeral.editMessage#cf9c725b).
func (e *Engine) EditEphemeralRich(ctx context.Context, chatID, receiverUserID int64, msgID int32, rm *rich.Message, kb *rich.Keyboard) error {
	receiver, err := e.inputUserByID(receiverUserID)
	if err != nil {
		return err
	}
	flags := int32((1 << 0) | (1 << 4))
	fields := map[string]any{
		"receiver_id":  receiver,
		"id":           msgID,
		"message":      "",
		"rich_message": rm.BuildTL(),
	}
	if peer, ok := e.entities.PeerByID(chatID); ok && chatID != 0 {
		flags |= 1 << 7
		fields["peer"] = peer
	}
	if kb != nil {
		flags |= 1 << 2
		fields["reply_markup"] = kb.BuildTL()
	}
	fields["flags"] = flags
	_, err = e.managed.Call(ctx, tl.Dynamic{Name: "ephemeral.editMessage", Fields: fields})
	return err
}

// DeleteEphemeral deletes an ephemeral message (ephemeral.deleteMessage#92f6e797).
func (e *Engine) DeleteEphemeral(ctx context.Context, chatID, receiverUserID int64, msgID int32) error {
	receiver, err := e.inputUserByID(receiverUserID)
	if err != nil {
		return err
	}
	flags := int32(0)
	fields := map[string]any{
		"receiver_id": receiver,
		"id":          msgID,
	}
	if peer, ok := e.entities.PeerByID(chatID); ok && chatID != 0 {
		flags |= 1 << 0
		fields["peer"] = peer
	}
	fields["flags"] = flags
	_, err = e.managed.Call(ctx, tl.Dynamic{Name: "ephemeral.deleteMessage", Fields: fields})
	return err
}

func (e *Engine) handleEphemeralDemo(ctx context.Context, ev *middleware.Event) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	title := i18n.T(lang, "ephemeral.title")
	body := i18n.T(lang, "ephemeral.body", ev.UserID)
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Shield), rich.Plain(" "+title)).
		Paragraph(rich.Plain(body)).
		FallbackHTML(fmt.Sprintf("%s <b>%s</b>\n%s", rich.DefaultIcons.Shield.HTML(), title, body))

	kb := rich.NewKeyboard().
		Row(
			e.miniAppButton(ev.ChatID == ev.UserID, i18n.T(lang, "btn.miniapp"), rich.StylePrimary),
			rich.DisabledButton(i18n.T(lang, "ephemeral.only_btn"), rich.DefaultIcons.Shield.ID),
		)

	if err := e.SendEphemeralRich(ctx, ev.ChatID, ev.UserID, 0, rm, kb); err != nil {
		e.log.Warn("ephemeral.sendMessage failed, falling back to regular rich message", "chat_id", ev.ChatID, "err", err)
		return e.SendRichMessage(ctx, ev.ChatID, rm, kb)
	}
	return nil
}

func (e *Engine) inputUserByID(userID int64) (tl.Dynamic, error) {
	if peer, ok := e.entities.PeerByID(userID); ok && peer.Name == "inputPeerUser" {
		return tl.Dynamic{
			Name: "inputUser",
			Fields: map[string]any{
				"user_id":     peer.Fields["user_id"],
				"access_hash": peer.Fields["access_hash"],
			},
		}, nil
	}
	return tl.Dynamic{}, fmt.Errorf("bot: unknown inputUser for id=%d", userID)
}
