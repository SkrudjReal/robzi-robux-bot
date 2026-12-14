package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/i18n"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/i-execute/GTG/tl"
)

// handleChatMember tracks bot additions, promotions, removals, and bans in
// groups and channels (updateChatParticipant / updateChannelParticipant) and
// synchronizes them to the configured database + Kafka event stream.
func (e *Engine) handleChatMember(ctx context.Context, ev *middleware.Event) error {
	selfID := e.SelfID()
	if selfID != 0 && ev.UserID != selfID {
		return nil
	}

	actorID, _ := asInt64(ev.Raw.Fields["actor_id"])
	newPart, hasNew := ev.Raw.Fields["new_participant"].(tl.Dynamic)

	if !hasNew || isRemovedParticipant(newPart.Name) {
		status := domain.ChatStatusLeft
		if hasNew && newPart.Name == "channelParticipantBanned" {
			status = domain.ChatStatusKicked
		}
		if err := e.repo.SetChatStatus(ctx, ev.ChatID, status); err != nil {
			return err
		}
		e.mu.Lock()
		delete(e.joinWelcomed, ev.ChatID)
		e.mu.Unlock()
		e.refreshActiveChatsGauge(ctx)
		_ = e.broker.Publish(ctx, domain.AuditEvent{
			Type:      "chat.left",
			UserID:    actorID,
			ChatID:    ev.ChatID,
			Payload:   map[string]any{"status": status},
			Timestamp: time.Now().UTC(),
		})
		e.log.Info("bot removed from chat", "chat_id", ev.ChatID, "status", status, "actor_id", actorID)
		return nil
	}

	return e.registerJoinedChat(ctx, ev.ChatID, actorID, ev.Raw.Name == "updateChannelParticipant")
}

// handleServiceAction handles legacy/basic-group service messages when the bot
// is added to a group or joins via invite link.
func (e *Engine) handleServiceAction(ctx context.Context, ev *middleware.Event, action tl.Dynamic) error {
	selfID := e.SelfID()
	switch action.Name {
	case "messageActionChatAddUser":
		users, _ := action.Fields["users"].([]any)
		for _, raw := range users {
			if uid, ok := asInt64(raw); ok && uid == selfID {
				return e.registerJoinedChat(ctx, ev.ChatID, ev.UserID, false)
			}
		}
	case "messageActionChatJoinedByLink":
		if ev.UserID == selfID {
			return e.registerJoinedChat(ctx, ev.ChatID, ev.UserID, false)
		}
	case "messageActionChatDeleteUser":
		if uid, ok := asInt64(action.Fields["user_id"]); ok && uid == selfID {
			if err := e.repo.SetChatStatus(ctx, ev.ChatID, domain.ChatStatusKicked); err != nil {
				return err
			}
			e.mu.Lock()
			delete(e.joinWelcomed, ev.ChatID)
			e.mu.Unlock()
			e.refreshActiveChatsGauge(ctx)
			_ = e.broker.Publish(ctx, domain.AuditEvent{
				Type:      "chat.left",
				UserID:    ev.UserID,
				ChatID:    ev.ChatID,
				Payload:   map[string]any{"status": domain.ChatStatusKicked},
				Timestamp: time.Now().UTC(),
			})
		}
	}
	return nil
}

func (e *Engine) claimJoinWelcome(chatID int64) bool {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if prev, ok := e.joinWelcomed[chatID]; ok && now.Sub(prev) < 30*time.Second {
		return false
	}
	e.joinWelcomed[chatID] = now
	return true
}

func (e *Engine) registerJoinedChat(ctx context.Context, chatID, addedBy int64, isChannel bool) error {
	existing, existed, _ := e.repo.GetChat(ctx, chatID)
	wasActive := existed && existing.Status == domain.ChatStatusActive

	e.mu.RLock()
	meta := e.chatMeta[chatID]
	e.mu.RUnlock()

	kind := meta.Kind
	if kind == "" {
		if isChannel {
			kind = domain.ChatSupergroup
		} else {
			kind = domain.ChatGroup
		}
	}

	chat := domain.Chat{
		ID:         chatID,
		AccessHash: meta.AccessHash,
		Kind:       kind,
		Title:      meta.Title,
		Username:   meta.Username,
		Status:     domain.ChatStatusActive,
		AddedBy:    addedBy,
	}
	if err := e.repo.UpsertChat(ctx, chat); err != nil {
		return err
	}
	e.refreshActiveChatsGauge(ctx)

	// Telegram delivers both updateChannelParticipant and messageActionChatAddUser
	// within milliseconds on group add (and also sends participant updates on
	// admin permission edits). Deduplicate so we only publish & greet once.
	if wasActive || !e.claimJoinWelcome(chatID) {
		return nil
	}

	_ = e.broker.Publish(ctx, domain.AuditEvent{
		Type:      "chat.joined",
		UserID:    addedBy,
		ChatID:    chatID,
		Payload:   map[string]any{"kind": chat.Kind, "title": chat.Title},
		Timestamp: time.Now().UTC(),
	})
	e.log.Info("chat registered in database", "chat_id", chatID, "kind", chat.Kind, "title", chat.Title, "added_by", addedBy)

	// Send a concise welcome RichMessage to the group (non-fatal if write-restricted).
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Group), rich.Plain(" Group Connected")).
		Paragraph(
			rich.Plain("This chat has been saved to the database. Use "),
			rich.Code(rich.Plain("/chatinfo")),
			rich.Plain(" or "),
			rich.Code(rich.Plain("/help")),
			rich.Plain("."),
		).
		FallbackHTML(fmt.Sprintf("%s <b>Group Connected</b>\nSaved to DB. Run <code>/chatinfo</code> or <code>/help</code>.", rich.DefaultIcons.Group.HTML()))
	_ = e.SendRichMessage(ctx, chatID, rm, nil)
	return nil
}

func (e *Engine) handleChatInfo(ctx context.Context, ev *middleware.Event) error {
	lang, _ := e.userLang(ctx, ev.UserID)
	chat, ok, err := e.repo.GetChat(ctx, ev.ChatID)
	if err != nil {
		return err
	}
	if !ok {
		return e.SendHTML(ctx, ev.ChatID, rich.DefaultIcons.Warning.HTML()+" "+i18n.T(lang, "chat.not_registered"), nil)
	}
	title := i18n.T(lang, "chat.record_title")
	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Group), rich.Plain(" "+title)).
		List(
			rich.Concat(rich.Bold(rich.Plain("ID: ")), rich.Code(rich.Plain(fmt.Sprintf("%d", chat.ID)))),
			rich.Concat(rich.Bold(rich.Plain("Kind: ")), rich.Plain(string(chat.Kind))),
			rich.Concat(rich.Bold(rich.Plain("Title: ")), rich.Plain(chat.Title)),
			rich.Concat(rich.Bold(rich.Plain("Status: ")), rich.Plain(string(chat.Status))),
		).
		FallbackHTML(fmt.Sprintf("%s <b>%s</b>\nID: <code>%d</code>\nKind: %s\nStatus: %s",
			rich.DefaultIcons.Group.HTML(), title, chat.ID, chat.Kind, chat.Status))
	return e.SendRichMessage(ctx, ev.ChatID, rm, nil)
}

func (e *Engine) refreshActiveChatsGauge(ctx context.Context) {
	if e.metrics == nil {
		return
	}
	if stats, err := e.repo.Stats(ctx); err == nil {
		e.metrics.ActiveChats.Set(float64(stats.ActiveChats))
	}
}

func isRemovedParticipant(name string) bool {
	switch name {
	case "channelParticipantLeft", "channelParticipantBanned":
		return true
	default:
		return false
	}
}
