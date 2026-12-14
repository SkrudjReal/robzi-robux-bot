package bot

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkrudjReal/robzi-robux-bot/internal/broker"
	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/config"
	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
	"github.com/SkrudjReal/robzi-robux-bot/internal/storage/memory"
)

func TestGetChatMemberBotAPIFallbackForPrivateSupergroup(t *testing.T) {
	const fakeToken = "123456:AAVerySecretTestToken"
	var gotChatID, gotUserID int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot"+fakeToken+"/getChatMember" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body struct {
			ChatID int64 `json:"chat_id"`
			UserID int64 `json:"user_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		gotChatID = body.ChatID
		gotUserID = body.UserID
		w.Header().Set("Content-Type", "application/json")
		switch body.UserID {
		case 100001:
			_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"administrator"}}`))
		case 100002:
			_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"restricted","is_member":true}}`))
		case 100003:
			_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"left"}}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
		}
	}))
	defer srv.Close()

	eng := NewEngine(config.Config{
		BotToken:     fakeToken,
		DBDriver:     "memory",
		CacheDriver:  "memory",
		BrokerDriver: "noop",
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), memory.New(), cache.NewMemory(16), broker.NoopPublisher{}, observability.NewMetrics("test_members"))
	eng.botAPIBaseURL = srv.URL
	eng.httpClient = srv.Client()

	m, err := eng.GetChatMember(context.Background(), -1002000001234, 100001)
	if err != nil {
		t.Fatalf("GetChatMember admin failed: %v", err)
	}
	if !m.IsMember || m.Status != "administrator" || m.Source != "botapi" {
		t.Fatalf("unexpected admin member: %+v", m)
	}
	if gotChatID != -1002000001234 || gotUserID != 100001 {
		t.Fatalf("unexpected request payload: chat=%d user=%d", gotChatID, gotUserID)
	}

	ok, err := eng.IsChatMember(context.Background(), -1002000001234, 100002)
	if err != nil || !ok {
		t.Fatalf("expected restricted+is_member=true to be active, got ok=%v err=%v", ok, err)
	}
	ok, err = eng.IsChatMember(context.Background(), -1002000001234, 100003)
	if err != nil || ok {
		t.Fatalf("expected left user to be inactive, got ok=%v err=%v", ok, err)
	}

	// Errors must never leak BOT_TOKEN
	_, err = eng.GetChatMember(context.Background(), -1002000001234, 999999)
	if err == nil {
		t.Fatal("expected error for unknown chat")
	}
	if strings.Contains(err.Error(), fakeToken) {
		t.Fatalf("error leaked BOT_TOKEN: %v", err)
	}
}
