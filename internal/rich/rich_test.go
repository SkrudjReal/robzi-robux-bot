package rich_test

import (
	"testing"

	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/i-execute/GTG/schema"
	"github.com/i-execute/GTG/tl"
)

func TestParseHTMLWithTGEmojiAndBlockquote(t *testing.T) {
	src := rich.DefaultIcons.Sparkle.HTML() + ` <b>Welcome!</b>` + "\n" +
		`<blockquote expandable>Hidden details with ` + rich.DefaultIcons.Rocket.HTML() + `</blockquote>`

	text, entities, err := rich.ParseHTML(src)
	if err != nil {
		t.Fatalf("ParseHTML failed: %v", err)
	}
	if text == "" {
		t.Fatal("expected non-empty parsed text")
	}
	var sawEmoji, sawQuote bool
	for _, raw := range entities {
		ent := raw.(tl.Dynamic)
		switch ent.Name {
		case "messageEntityCustomEmoji":
			sawEmoji = true
			if ent.Fields["document_id"].(int64) == 0 {
				t.Fatal("expected non-zero document_id")
			}
		case "messageEntityBlockquote":
			sawQuote = true
			if collapsed, _ := ent.Fields["collapsed"].(bool); !collapsed {
				t.Fatal("expected expandable blockquote to set collapsed=true")
			}
		}
	}
	if !sawEmoji || !sawQuote {
		t.Fatalf("expected custom emoji (%v) and blockquote (%v)", sawEmoji, sawQuote)
	}
}

func TestLayer236RichMessageAndStyledKeyboardEncode(t *testing.T) {
	codec := schema.Builtin()

	rm := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" GTG MTProto Bot")).
		Paragraph(rich.Bold(rich.Plain("Native Layer 236 RichMessage")), rich.Plain(" with custom emoji.")).
		Blockquote(true, rich.Plain("FAQ"), rich.Plain("Expandable quote block.")).
		CodeBlock("go", "go run ./cmd/bot").
		List(
			rich.Concat(rich.Emoji(rich.DefaultIcons.Check), rich.Plain(" Throttling middleware")),
			rich.Concat(rich.Emoji(rich.DefaultIcons.WebApp), rich.Plain(" Telegram Mini App")),
		).
		Divider()

	kb := rich.NewKeyboard().
		Row(
			rich.WebAppButton("Open Mini App", "https://example.com/webapp", rich.StylePrimary, rich.DefaultIcons.WebApp.ID),
			rich.CallbackButton("Help", "menu:help", rich.StyleSuccess, rich.DefaultIcons.Sparkle.ID),
		).
		Row(
			rich.SwitchInlineButton("Try Inline in Chat", "card ", false, []string{"inlineQueryPeerTypeChat", "inlineQueryPeerTypeMegagroup"}, rich.StyleDefault, rich.DefaultIcons.Search.ID),
			rich.CopyButton("Copy Command", "/help", rich.StyleDanger, rich.DefaultIcons.Close.ID),
		)

	req := tl.Dynamic{
		Name: "messages.sendMessage",
		Fields: map[string]any{
			"flags":        int32((1 << 2) | (1 << 23)),
			"peer":         tl.Dynamic{Name: "inputPeerSelf", Fields: map[string]any{}},
			"message":      "Fallback plain text",
			"random_id":    int64(42),
			"reply_markup": kb.BuildTL(),
			"rich_message": rm.BuildTL(),
		},
	}

	wire, err := codec.Encode(req)
	if err != nil {
		t.Fatalf("Encode messages.sendMessage with InputRichMessage + styled keyboard failed: %v", err)
	}
	if len(wire) < 32 {
		t.Fatalf("unexpected tiny wire payload: %d bytes", len(wire))
	}

	inlineReq := tl.Dynamic{
		Name: "messages.setInlineBotResults",
		Fields: map[string]any{
			"flags":      int32(1 << 4),
			"query_id":   int64(999),
			"cache_time": int32(60),
			"switch_webview": tl.Dynamic{
				Name:   "inlineBotWebView",
				Fields: map[string]any{"text": "Open Mini App", "url": "https://example.com/webapp"},
			},
			"results": []any{
				tl.Dynamic{
					Name: "inputBotInlineResult",
					Fields: map[string]any{
						"flags":       int32((1 << 1) | (1 << 2)),
						"id":          "rich-demo",
						"type":        "article",
						"title":       "GTG Rich Card",
						"description": "Send a Layer 236 RichMessage card",
						"send_message": tl.Dynamic{
							Name: "inputBotInlineMessageRichMessage",
							Fields: map[string]any{
								"flags":        int32(1 << 2),
								"reply_markup": kb.BuildTL(),
								"rich_message": rm.BuildTL(),
							},
						},
					},
				},
			},
		},
	}

	if _, err := codec.Encode(inlineReq); err != nil {
		t.Fatalf("Encode messages.setInlineBotResults with inputBotInlineMessageRichMessage failed: %v", err)
	}

	// Verify Bot API 10.2-10.5 modern TL blocks: Thinking, Table, Date, TonAddress,
	// TextButton, DisabledButton, Streaming Draft, Ephemeral, Todo, BotSettings, Widget, Guard.
	modernRM := rich.NewMessage().
		Title(rich.Plain("Bot API 10.5 Full Coverage")).
		Thinking(rich.Plain("Reasoning trace...")).
		Paragraph(
			rich.Date(1797000000, "Dec 11, 2026", false, true, true),
			rich.Plain(" · "),
			rich.TonAddress("EQD0vdSA_NedR9uvbgN9EikRX-suesDxGeFg69XQMavfLqIw"),
			rich.Plain(" "),
			rich.TextButton(rich.Plain("Action"), tl.Dynamic{Name: "inlineButtonTypeUrl", Fields: map[string]any{"url": "https://example.com"}}, rich.StylePrimary, false),
		).
		Table("Metrics", true, true, true, [][]rich.TableCell{
			{{Text: rich.Plain("Feature"), Header: true}, {Text: rich.Plain("Layer 236"), Header: true}},
			{{Text: rich.Plain("RichMessage")}, {Text: rich.Plain("OK")}},
		})

	modernReqs := []tl.Dynamic{
		{
			Name: "ephemeral.sendMessage",
			Fields: map[string]any{
				"flags":        int32((1 << 3) | (1 << 4) | (1 << 8)),
				"peer":         tl.Dynamic{Name: "inputPeerSelf", Fields: map[string]any{}},
				"receiver_id":  tl.Dynamic{Name: "inputUserSelf", Fields: map[string]any{}},
				"message":      "ephemeral",
				"reply_markup": rich.NewKeyboard().ForceReply().Row(rich.DisabledButton("Locked", 0)).BuildTL(),
				"rich_message": modernRM.BuildTL(),
				"random_id":    int64(101),
			},
		},
		{
			Name: "messages.setTyping",
			Fields: map[string]any{
				"flags": int32(0),
				"peer":  tl.Dynamic{Name: "inputPeerSelf", Fields: map[string]any{}},
				"action": tl.Dynamic{
					Name: "inputSendMessageRichMessageDraftAction",
					Fields: map[string]any{
						"flags":        int32((1 << 0) | (1 << 1)),
						"can_stop":     true,
						"keep_on_stop": true,
						"random_id":    int64(202),
						"rich_message": modernRM.BuildTL(),
					},
				},
			},
		},
		{
			Name: "bots.setBotSettings",
			Fields: map[string]any{
				"flags":         int32((1 << 1) | (1 << 9) | (1 << 10) | (1 << 13)),
				"inline_mode":   tl.Dynamic{Name: "boolTrue", Fields: map[string]any{}},
				"guestchat":     tl.Dynamic{Name: "boolTrue", Fields: map[string]any{}},
				"guard":         tl.Dynamic{Name: "boolTrue", Fields: map[string]any{}},
				"forum_sidebar": tl.Dynamic{Name: "boolTrue", Fields: map[string]any{}},
			},
		},
		{
			Name: "messages.setBotWidgetQueryAnswer",
			Fields: map[string]any{
				"flags":    int32(1 << 0),
				"query_id": int64(303),
				"result":   `{"ok":true}`,
			},
		},
		{
			Name: "bots.setJoinChatResults",
			Fields: map[string]any{
				"query_id": int64(404),
				"result":   tl.Dynamic{Name: "joinChatBotResultWebView", Fields: map[string]any{"url": "https://example.com/webapp"}},
			},
		},
		{
			Name: "messages.setBotGuestChatResult",
			Fields: map[string]any{
				"query_id": int64(505),
				"result": tl.Dynamic{
					Name: "inputBotInlineResult",
					Fields: map[string]any{
						"flags": int32(1 << 1),
						"id":    "guest-1",
						"type":  "article",
						"title": "Guest",
						"send_message": tl.Dynamic{
							Name:   "inputBotInlineMessageRichMessage",
							Fields: map[string]any{"flags": int32(0), "rich_message": modernRM.BuildTL()},
						},
					},
				},
			},
		},
		{
			Name: "messages.toggleSuggestedPostApproval",
			Fields: map[string]any{
				"flags":  int32(0),
				"peer":   tl.Dynamic{Name: "inputPeerSelf", Fields: map[string]any{}},
				"msg_id": int32(77),
			},
		},
		{
			Name: "messages.sendMedia",
			Fields: map[string]any{
				"flags": int32(0),
				"peer":  tl.Dynamic{Name: "inputPeerSelf", Fields: map[string]any{}},
				"media": tl.Dynamic{
					Name: "inputMediaTodo",
					Fields: map[string]any{
						"todo": tl.Dynamic{
							Name: "todoList",
							Fields: map[string]any{
								"flags": int32(1 << 1),
								"title": tl.Dynamic{Name: "textWithEntities", Fields: map[string]any{"text": "Tasks", "entities": []any{}}},
								"list": []any{
									tl.Dynamic{
										Name: "todoItem",
										Fields: map[string]any{
											"id":    int32(1),
											"title": tl.Dynamic{Name: "textWithEntities", Fields: map[string]any{"text": "Ship", "entities": []any{}}},
										},
									},
								},
							},
						},
					},
				},
				"message":   "",
				"random_id": int64(606),
			},
		},
		{
			Name: "messages.sendMedia",
			Fields: map[string]any{
				"flags":        int32(1 << 16),
				"invert_media": true,
				"peer":         tl.Dynamic{Name: "inputPeerSelf", Fields: map[string]any{}},
				"media": tl.Dynamic{
					Name: "inputMediaWebPage",
					Fields: map[string]any{
						"flags":             int32((1 << 1) | (1 << 2)),
						"force_small_media": true,
						"optional":          true,
						"url":               "https://i.pinimg.com/736x/37/4e/03/374e03a9ba74935426ca36d9eeda49d4.jpg",
					},
				},
				"message":   "Preview above text",
				"random_id": int64(707),
			},
		},
	}
	for _, r := range modernReqs {
		if _, err := codec.Encode(r); err != nil {
			t.Fatalf("Encode %s failed: %v", r.Name, err)
		}
	}
}

func BenchmarkNormalizeTGEmojiPlain(b *testing.B) {
	const src = "<b>Plain HTML message without custom emoji</b>"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = rich.NormalizeTGEmoji(src)
	}
}

func BenchmarkNormalizeTGEmojiWithTags(b *testing.B) {
	src := rich.DefaultIcons.Sparkle.HTML() + " <b>Hello</b> " + rich.DefaultIcons.Rocket.HTML()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = rich.NormalizeTGEmoji(src)
	}
}

func TestEmbeddedEmojiCatalogWhiteThemeAndSemanticPicker(t *testing.T) {
	cat := rich.DefaultCatalog()
	if cat.Len() < 1700 {
		t.Fatalf("expected 1748 embedded described emojis, got %d", cat.Len())
	}

	// Verify core DefaultIcons are verified adaptive white tgiosicons.
	whiteCheck := []struct {
		name string
		icon rich.CustomEmoji
	}{
		{"Sparkle", rich.DefaultIcons.Sparkle},
		{"Rocket", rich.DefaultIcons.Rocket},
		{"Shield", rich.DefaultIcons.Shield},
		{"Terminal", rich.DefaultIcons.Terminal},
		{"WebApp", rich.DefaultIcons.WebApp},
		{"Search", rich.DefaultIcons.Search},
		{"Group", rich.DefaultIcons.Group},
		{"Check", rich.DefaultIcons.Check},
		{"Warning", rich.DefaultIcons.Warning},
		{"Close", rich.DefaultIcons.Close},
		{"Settings", rich.DefaultIcons.Settings},
		{"Refresh", rich.DefaultIcons.Refresh},
		{"Back", rich.DefaultIcons.Back},
		{"Wallet", rich.DefaultIcons.Wallet},
		{"Delete", rich.DefaultIcons.Delete},
	}
	for _, tc := range whiteCheck {
		entry, ok := cat.ByID(tc.icon.ID)
		if !ok {
			t.Fatalf("DefaultIcons.%s (%d) not found in embedded catalog", tc.name, tc.icon.ID)
		}
		if !entry.TextColor || entry.Pack != "tgiosicons" {
			t.Fatalf("DefaultIcons.%s should be adaptive white tgiosicons, got pack=%s tc=%v", tc.name, entry.Pack, entry.TextColor)
		}
	}

	// Verify semantic picking on Russian and English UI intents returns white icons by default.
	for _, q := range []string{"оплата сбп", "настройки", "обновить", "удалить", "поиск", "заказы", "back"} {
		picked := rich.PickWhite(q)
		entry, ok := cat.ByID(picked.ID)
		if !ok || !entry.White {
			t.Fatalf("PickWhite(%q) returned non-white or unknown emoji: %+v", q, picked)
		}
	}

	// Verify themed pack picking (e.g. GitHub logo in SocialEmojis).
	gh := rich.PickSemantic("github", "SocialEmojis")
	if entry, ok := cat.ByID(gh.ID); !ok || entry.Pack != "SocialEmojis" {
		t.Fatalf("PickSemantic(github, SocialEmojis) unexpected: %+v", gh)
	}
}

func TestKeyboardColorRestraintPolicy(t *testing.T) {
	// Simulate an over-colored payment keyboard where an agent accidentally marked
	// multiple buttons as colored accents; EnforceRestraint(1) keeps only the
	// single green recommended hint (e.g. SBP) plus any explicit Danger button.
	kb := rich.NewKeyboard().
		Row(rich.RecommendedCallback("СБП • 0% (лучший выбор)", "pay:sbp", rich.DefaultIcons.Wallet.ID)).
		Row(rich.PrimaryCallback("CryptoBot • 3%", "pay:cb", rich.DefaultIcons.TON.ID)).
		Row(rich.RecommendedCallback("XRocket • 1.5%", "pay:xr", rich.DefaultIcons.Rocket.ID)).
		Row(rich.NeutralCallback("Назад", "menu:start", rich.DefaultIcons.Back.ID)).
		Row(rich.DangerCallback("Отмена", "menu:cancel", rich.DefaultIcons.Close.ID)).
		EnforceRestraint(1)

	succ, prim, dang, neut := kb.AccentStats()
	if succ != 1 || prim != 0 || dang != 1 || neut != 3 {
		t.Fatalf("expected restrained palette (success=1, primary=0, danger=1, neutral=3), got (%d, %d, %d, %d)", succ, prim, dang, neut)
	}
}

func TestParseHTMLBlockquoteTrailingNewlineRegression(t *testing.T) {
	src := "<b>📊 Статистика админов</b>\n\n<blockquote>1. <a href=\"tg://openmessage?user_id=777000\">Пользователь</a> — 15 сообщений\n2. Тест 🚀 — 10 сообщений\n</blockquote>"
	text, ents, err := rich.ParseHTML(src)
	if err != nil {
		t.Fatalf("ParseHTML failed: %v", err)
	}
	if len(text) == 0 || text[len(text)-1] == '\n' {
		t.Fatalf("expected trailing newline trimmed to avoid ENTITY_BOUNDS_INVALID, got %q", text)
	}
	var utf16Len int32
	for _, r := range text {
		if r > 0xffff {
			utf16Len += 2
		} else {
			utf16Len++
		}
	}
	for i, raw := range ents {
		ent := raw.(tl.Dynamic)
		off := ent.Fields["offset"].(int32)
		ln := ent.Fields["length"].(int32)
		if off < 0 || ln <= 0 || off+ln > utf16Len {
			t.Fatalf("entity[%d] (%s) out of bounds: off=%d len=%d utf16=%d", i, ent.Name, off, ln, utf16Len)
		}
	}
}
