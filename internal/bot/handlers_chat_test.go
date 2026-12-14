package bot

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/SkrudjReal/robzi-robux-bot/internal/broker"
	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/config"
	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
	"github.com/SkrudjReal/robzi-robux-bot/internal/storage/memory"
	"github.com/i-execute/GTG/tl"
)

func TestBotGroupJoinAndRemovalPersistsChat(t *testing.T) {
	repo := memory.New()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := NewEngine(config.Config{DBDriver: "memory", CacheDriver: "memory", BrokerDriver: "noop"},
		log, repo, cache.NewMemory(64), broker.NoopPublisher{}, observability.NewMetrics("test_bot"))
	eng.selfID = 90001
	eng.chatMeta[555001] = chatSummary{
		Kind:       domain.ChatSupergroup,
		Title:      "Engineering Lounge",
		Username:   "eng_lounge",
		AccessHash: 123456789,
	}

	joinEv := &middleware.Event{
		Kind:   middleware.KindChatMember,
		UserID: 90001,
		ChatID: 555001,
		Raw: tl.Dynamic{
			Name: "updateChannelParticipant",
			Fields: map[string]any{
				"channel_id":      int64(555001),
				"actor_id":        int64(42),
				"user_id":         int64(90001),
				"new_participant": tl.Dynamic{Name: "channelParticipantAdmin", Fields: map[string]any{}},
			},
		},
	}

	if err := eng.handleChatMember(context.Background(), joinEv); err != nil {
		t.Fatalf("handleChatMember join failed: %v", err)
	}
	if eng.claimJoinWelcome(555001) {
		t.Fatalf("expected second join welcome within 30s window to be deduplicated")
	}
	chat, ok, err := repo.GetChat(context.Background(), 555001)
	if err != nil || !ok {
		t.Fatalf("expected chat in repo, ok=%v err=%v", ok, err)
	}
	if chat.Status != domain.ChatStatusActive || chat.Title != "Engineering Lounge" || chat.AddedBy != 42 {
		t.Fatalf("unexpected chat record: %+v", chat)
	}

	kickEv := &middleware.Event{
		Kind:   middleware.KindChatMember,
		UserID: 90001,
		ChatID: 555001,
		Raw: tl.Dynamic{
			Name: "updateChannelParticipant",
			Fields: map[string]any{
				"channel_id":      int64(555001),
				"actor_id":        int64(42),
				"user_id":         int64(90001),
				"new_participant": tl.Dynamic{Name: "channelParticipantBanned", Fields: map[string]any{}},
			},
		},
	}
	if err := eng.handleChatMember(context.Background(), kickEv); err != nil {
		t.Fatalf("handleChatMember kick failed: %v", err)
	}
	if !eng.claimJoinWelcome(555001) {
		t.Fatalf("expected join welcome dedup to reset after kick")
	}
	chat, _, _ = repo.GetChat(context.Background(), 555001)
	if chat.Status != domain.ChatStatusKicked {
		t.Fatalf("expected status=kicked, got %s", chat.Status)
	}
}

func TestExtractEphemeralMessageAndCallback(t *testing.T) {
	eng := NewEngine(config.Config{DBDriver: "memory", CacheDriver: "memory", BrokerDriver: "noop"},
		slog.New(slog.NewTextHandler(io.Discard, nil)), memory.New(), cache.NewMemory(64), broker.NoopPublisher{}, observability.NewMetrics("test_eph"))

	ev := eng.extractEvent(testObject(t, tl.Dynamic{
		Name: "updateNewEphemeralMessage",
		Fields: map[string]any{
			"message": tl.Dynamic{
				Name: "ephemeralMessage",
				Fields: map[string]any{
					"receiver_id": int64(100001), "date": int32(1),
					"id":      int32(77),
					"from_id": tl.Dynamic{Name: "peerUser", Fields: map[string]any{"user_id": int64(100001)}},
					"peer_id": tl.Dynamic{Name: "peerChannel", Fields: map[string]any{"channel_id": int64(200001)}},
					"message": "/ephemeral@example_bot",
				},
			},
		},
	}))
	if ev == nil || ev.ChatID != 200001 || ev.UserID != 100001 || ev.Text != "/ephemeral@example_bot" {
		t.Fatalf("unexpected ephemeral event: %+v", ev)
	}
}

func TestGlobalUserLanguageAutoAndOverride(t *testing.T) {
	ctx := context.Background()
	eng := NewEngine(config.Config{DBDriver: "memory", CacheDriver: "memory", BrokerDriver: "noop"},
		slog.New(slog.NewTextHandler(io.Discard, nil)), memory.New(), cache.NewMemory(64), broker.NoopPublisher{}, observability.NewMetrics("test_i18n"))

	eng.mu.Lock()
	eng.userTGLang[1001] = "ru-RU"
	eng.mu.Unlock()

	code, isAuto := eng.userLang(ctx, 1001)
	if code != "ru" || !isAuto {
		t.Fatalf("expected auto ru from Telegram lang_code, got code=%q auto=%v", code, isAuto)
	}

	eff, isAuto := eng.setUserLang(ctx, 1001, "de")
	if eff != "de" || isAuto {
		t.Fatalf("expected manual override de, got eff=%q auto=%v", eff, isAuto)
	}
	code, isAuto = eng.userLang(ctx, 1001)
	if code != "de" || isAuto {
		t.Fatalf("expected persisted de, got code=%q auto=%v", code, isAuto)
	}

	eff, isAuto = eng.setUserLang(ctx, 1001, "auto")
	if eff != "ru" || !isAuto {
		t.Fatalf("expected auto reset back to Telegram ru, got eff=%q auto=%v", eff, isAuto)
	}
}
