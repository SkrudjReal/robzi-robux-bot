package robux

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestParseCookiesFormats(t *testing.T) {
	// 1. Cookie-Editor JSON array
	arr := `[{"name":"access_token","value":"aaa"},{"name":"refresh_token","value":"bbb"}]`
	got, err := ParseCookies(arr)
	if err != nil || got["access_token"] != "aaa" || got["refresh_token"] != "bbb" {
		t.Fatalf("unexpected array parse: %v %v", got, err)
	}

	// 2. Multiline key=value
	multi := "access_token=jwt1\nrefresh_token=jwt2\n__ddg1_=ddgval\n"
	got, err = ParseCookies(multi)
	if err != nil || got["access_token"] != "jwt1" || got["refresh_token"] != "jwt2" || got["__ddg1_"] != "ddgval" {
		t.Fatalf("unexpected multiline parse: %v %v", got, err)
	}

	// 3. Semicolon Cookie header
	hdr := "Cookie: access_token=h1; refresh_token=h2"
	got, err = ParseCookies(hdr)
	if err != nil || got["access_token"] != "h1" || got["refresh_token"] != "h2" {
		t.Fatalf("unexpected header parse: %v %v", got, err)
	}
}

func TestEndToEndIdempotencyAndPartialBlock(t *testing.T) {
	var createdCount atomic.Int32
	var confirmedCount atomic.Int32
	var sentMessages atomic.Int32
	orderStatus := "pending"
	deliveredVal := 0

	robziSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/me/orders/seller":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":         "ord-100",
						"status":     "paid",
						"chat_id":    "chat-100",
						"good_title": "160 ROBUX АВТОВЫДАЧА 24/7",
					},
					{
						"id":         "ord-skip",
						"status":     "paid",
						"chat_id":    "chat-skip",
						"good_title": "Brawl Stars Boost",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/chats/chat-100/messages":
			sentMessages.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orders/ord-100/confirm_seller":
			confirmedCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer robziSrv.Close()

	rbxgateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/orders":
			createdCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "rg-1",
				"status":   "pending",
				"amount":   160,
				"loginUrl": "https://rbxgate.link/d/test1",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/orders/rg-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        "rg-1",
				"status":    orderStatus,
				"amount":    160,
				"delivered": deliveredVal,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer rbxgateSrv.Close()

	tmp := t.TempDir()
	store, err := OpenStore(filepath.Join(tmp, "state.json"), true, true)
	if err != nil {
		t.Fatal(err)
	}
	robzi := NewRobziClient(filepath.Join(tmp, "cookies.json"), "test", "")
	robzi.baseURL = robziSrv.URL
	_ = robzi.SetCookies(map[string]string{"access_token": "tok"})

	rbxgate := NewRbxgateClient("rbx_test", rbxgateSrv.URL)
	svc := NewService(robzi, rbxgate, store, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Second, nil)

	// Poll twice -> must only create ONE rbxgate order.
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if createdCount.Load() != 1 {
		t.Fatalf("expected 1 rbxgate order, got %d", createdCount.Load())
	}
	if sentMessages.Load() != 1 {
		t.Fatalf("expected 1 chat message with loginUrl, got %d", sentMessages.Load())
	}

	// Partial delivery (80 out of 160) with live rbxgate "delivered" status -> must block confirm_seller!
	orderStatus = "delivered"
	deliveredVal = 80
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec, ok := store.GetDelivery("ord-100")
	if !ok || rec.Status != "partial_manual" {
		t.Fatalf("expected partial_manual, got %+v", rec)
	}
	if confirmedCount.Load() != 0 {
		t.Fatalf("partial delivery must NEVER auto-confirm seller")
	}

	// Verify full "delivered" status normalizes to "completed"
	fullOrder, err := parseRbxgateOrder([]byte(`{"id":"x","status":"delivered","amount":80,"delivered":80}`), 80)
	if err != nil || fullOrder.Status != "completed" {
		t.Fatalf("expected delivered 80/80 -> completed, got %+v err=%v", fullOrder, err)
	}
}

func TestSalesReportAndProfitSnapshot(t *testing.T) {
	tmp := t.TempDir()
	store, err := OpenStore(filepath.Join(tmp, "state.json"), true, false)
	if err != nil {
		t.Fatal(err)
	}
	store.AddLotRule("80 robux", 80, 50)
	store.AddLotRule("160 robux", 160, 70)

	r80, ok := store.ResolveLotRule("🔥 80 ROBUX 🚀 моментально")
	if !ok || r80.Robux != 80 || r80.ProfitRUB != 50 {
		t.Fatalf("unexpected 80 rule: %+v ok=%v", r80, ok)
	}
	if _, badMatch := store.ResolveLotRule("🔥 580 ROBUX 🚀"); badMatch {
		t.Fatalf("80 robux rule must NOT match inside 580 ROBUX")
	}

	now := time.Now().Unix()
	deliv80 := 80
	deliv160 := 160

	store.ClaimOrder(Delivery{RobziOrderID: "o1", RobuxAmount: 80, PriceRUB: 130, ProfitRUB: 50, Status: "new"})
	store.UpdateDelivery("o1", func(d *Delivery) { d.Status = "completed"; d.DeliveredRobux = &deliv80; d.CompletedAt = now - 60 })

	store.ClaimOrder(Delivery{RobziOrderID: "o2", RobuxAmount: 80, PriceRUB: 130, ProfitRUB: 50, Status: "new"})
	store.UpdateDelivery("o2", func(d *Delivery) { d.Status = "completed"; d.DeliveredRobux = &deliv80; d.CompletedAt = now - 30 })

	store.ClaimOrder(Delivery{RobziOrderID: "o3", RobuxAmount: 160, PriceRUB: 240, ProfitRUB: 70, Status: "new"})
	store.UpdateDelivery("o3", func(d *Delivery) { d.Status = "completed"; d.DeliveredRobux = &deliv160; d.CompletedAt = now - 10*86400 })

	// Only last 24h -> 2x 80 R$, +100 RUB
	repToday := store.Report(now-86400, 5)
	if repToday.CompletedCount != 2 || repToday.TotalRobux != 160 || repToday.TotalProfit != 100 {
		t.Fatalf("unexpected today report: %+v", repToday)
	}

	// All time -> 3 orders, 320 R$, +170 RUB, 2 breakdown buckets
	repAll := store.Report(0, 5)
	if repAll.CompletedCount != 3 || repAll.TotalRobux != 320 || repAll.TotalProfit != 170 || len(repAll.ByRobux) != 2 {
		t.Fatalf("unexpected all-time report: %+v", repAll)
	}

	// Auto-calculated profit fallback when ProfitRUB == 0 and PriceRUB > 0
	store.ClaimOrder(Delivery{RobziOrderID: "o4", RobuxAmount: 80, PriceRUB: 111.59, Status: "new"})
	store.UpdateDelivery("o4", func(d *Delivery) { d.Status = "completed"; d.DeliveredRobux = &deliv80; d.CompletedAt = now - 5 })
	repAuto := store.Report(now-10, 5)
	// Cost of 80 R$ at 85 RUB/$ and 14.5% discount + $0.06 fee ~= 77.05 RUB -> profit ~= +34.54 RUB
	if repAuto.TotalCost < 75 || repAuto.TotalCost > 80 || repAuto.TotalProfit < 32 || repAuto.TotalProfit > 37 {
		t.Fatalf("unexpected auto profit calc: cost=%.2f profit=%.2f", repAuto.TotalCost, repAuto.TotalProfit)
	}
}

func TestAutoRelistPremiumAndDryRunGuard(t *testing.T) {
	var renewCalls atomic.Int32
	var lastIsPremium atomic.Bool

	robziSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/me/orders/seller":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "ord-r1", "status": "paid", "title": "80 ROBUX моментально"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orders/ord-r1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "ord-r1",
				"status":  "paid",
				"chat_id": "chat-r1",
				"price":   "145.00",
				"good":    map[string]any{"id": "g1", "slug": "01testslug-80-robux"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/goods/01testslug-80-robux/renew":
			var body struct {
				IsPremium bool `json:"is_premium"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastIsPremium.Store(body.IsPremium)
			renewCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/chats/chat-r1/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer robziSrv.Close()

	rbxgateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "rg-r1", "status": "pending", "amount": 80, "loginUrl": "https://rbxgate.link/d/r1",
		})
	}))
	defer rbxgateSrv.Close()

	// 1. LIVE + RelistPremium -> calls /renew with {"is_premium": true} exactly ONCE
	tmp := t.TempDir()
	store, err := OpenStore(filepath.Join(tmp, "state.json"), false, false)
	if err != nil {
		t.Fatal(err)
	}
	store.SetAutoRelistMode(RelistPremium)
	robzi := NewRobziClient(filepath.Join(tmp, "cookies.json"), "test", "")
	robzi.baseURL = robziSrv.URL
	_ = robzi.SetCookies(map[string]string{"access_token": "tok"})
	svc := NewService(robzi, NewRbxgateClient("k", rbxgateSrv.URL), store, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Second, nil)

	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if renewCalls.Load() != 1 || !lastIsPremium.Load() {
		t.Fatalf("expected 1 premium renew call, got count=%d isPremium=%v", renewCalls.Load(), lastIsPremium.Load())
	}
	rec, _ := store.GetDelivery("ord-r1")
	if !rec.Relisted || rec.GoodSlug != "01testslug-80-robux" {
		t.Fatalf("expected relisted delivery, got %+v", rec)
	}

	// 2. DRY-RUN + RelistPremium -> MUST NOT spend balance (0 renew calls)
	renewCalls.Store(0)
	tmp2 := t.TempDir()
	store2, _ := OpenStore(filepath.Join(tmp2, "state.json"), true, false)
	store2.SetAutoRelistMode(RelistPremium)
	svc2 := NewService(robzi, NewRbxgateClient("k", rbxgateSrv.URL), store2, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Second, nil)
	if err := svc2.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if renewCalls.Load() != 0 {
		t.Fatalf("DRY-RUN must block paid premium relist, got %d calls", renewCalls.Load())
	}
}

func TestPremiumCostInProfitAndBuyerConfirmedFinalMessage(t *testing.T) {
	var orderStatus = "paid"
	var chatMsgs []string

	robziSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/settings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"premium_good_prices": []map[string]any{
					{"min": "0.00", "max": "500.00", "buy_price": "19.00", "boost_price": "9.00"},
					{"min": "500.00", "max": "1000.00", "buy_price": "25.00", "boost_price": "13.00"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/me/orders/seller":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "ord-prem1", "status": orderStatus, "title": "80 ROBUX моментально"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orders/ord-prem1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                     "ord-prem1",
				"status":                 orderStatus,
				"chat_id":                "chat-prem1",
				"price":                  "149.00",
				"price_after_commission": "129.00",
				"good":                   map[string]any{"id": "gp1", "slug": "slug-prem-80"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/goods/slug-prem-80":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         "gp1",
				"slug":       "slug-prem-80",
				"is_premium": true,
				"price":      "149.00",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/goods/slug-prem-80/renew":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/chats/chat-prem1/messages":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			chatMsgs = append(chatMsgs, body.Text)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer robziSrv.Close()

	rgStatus := "pending"
	rbxgateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "rg-p1", "status": "pending", "amount": 80, "loginUrl": "https://rbxgate.link/d/p1",
			})
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "rg-p1", "status": rgStatus, "amount": 80, "delivered": 80,
			})
		}
	}))
	defer rbxgateSrv.Close()

	tmp := t.TempDir()
	store, err := OpenStore(filepath.Join(tmp, "state.json"), false, false)
	if err != nil {
		t.Fatal(err)
	}
	store.SetAutoRelistMode(RelistPremium)
	store.SetFinalMessage("Спасибо за {robux} R$! Оставьте пожалуйста отзыв, это очень поможет мне")

	robzi := NewRobziClient(filepath.Join(tmp, "cookies.json"), "test", "")
	robzi.baseURL = robziSrv.URL
	_ = robzi.SetCookies(map[string]string{"access_token": "tok"})

	svc := NewService(robzi, NewRbxgateClient("k", rbxgateSrv.URL), store, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Second, nil)

	// 1. New paid order -> relisted premium, premium cost 19 RUB added ONCE (not 38)
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec, _ := store.GetDelivery("ord-prem1")
	if rec.PremiumCostRUB != 19 {
		t.Fatalf("expected PremiumCostRUB=19, got %.2f", rec.PremiumCostRUB)
	}
	// Base cost ~77.05 + 19 = ~96.05; net revenue 129 -> profit ~32.95
	if rec.CostRUB < 95 || rec.CostRUB > 98 || rec.ProfitRUB < 31 || rec.ProfitRUB > 35 {
		t.Fatalf("unexpected premium-adjusted cost/profit: cost=%.2f profit=%.2f", rec.CostRUB, rec.ProfitRUB)
	}

	// 2. rbxgate finishes delivery -> sends completion message (2nd message total)
	rgStatus = "delivered"
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(chatMsgs) != 2 {
		t.Fatalf("expected 2 chat messages (login + done), got %d: %v", len(chatMsgs), chatMsgs)
	}

	// 3. Buyer confirms order on robzi.store -> status becomes "success" -> sends custom final message ONCE
	orderStatus = "success"
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(chatMsgs) != 3 {
		t.Fatalf("expected exactly 3 chat messages (login + done + final once), got %d: %v", len(chatMsgs), chatMsgs)
	}
	wantFinal := "Спасибо за 80 R$! Оставьте пожалуйста отзыв, это очень поможет мне"
	if chatMsgs[2] != wantFinal {
		t.Fatalf("unexpected final message: got %q want %q", chatMsgs[2], wantFinal)
	}

	rep := store.Report(0, 5)
	if rep.TotalPremiumCost != 19 {
		t.Fatalf("expected report TotalPremiumCost=19, got %.2f", rep.TotalPremiumCost)
	}

	// 4. Disabling final message works
	if on, _ := store.SetFinalMessage("-"); on || store.FinalMessageText() != "" {
		t.Fatalf("expected final message disabled")
	}
}

func TestPerLotAndAutoPreserveRelistModes(t *testing.T) {
	relistSent := make(map[string]bool) // slug -> is_premium

	// Simulate live robzi.store behavior:
	// - Active goods list shows prem-160 (is_premium=true) and free-160 (is_premium=false)
	// - Once purchased, robzi.store resets is_premium=false on GET /goods/{slug}
	robziSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/me/goods":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "g-prem", "slug": "slug-prem-160", "title": "В ПРОФИЛЕ ДЕШЕВЛЕ 160 ROBUX", "status": "active", "price": "259.00", "is_premium": true, "app": map[string]any{"slug": "roblox"}},
					{"id": "g-free", "slug": "slug-free-160", "title": "ОЧЕРЕДИ НЕТ 160 ROBUX", "status": "active", "price": "249.00", "is_premium": false, "app": map[string]any{"slug": "roblox"}},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/me/orders/seller":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "ord-p", "status": "paid", "title": "В ПРОФИЛЕ ДЕШЕВЛЕ 160 ROBUX"},
					{"id": "ord-f", "status": "paid", "title": "ОЧЕРЕДИ НЕТ 160 ROBUX"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orders/ord-p":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "ord-p", "status": "paid", "chat_id": "ch-p", "price": "259.00", "price_after_commission": "224.00",
				"good": map[string]any{"id": "g-prem", "slug": "slug-prem-160"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orders/ord-f":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "ord-f", "status": "paid", "chat_id": "ch-f", "price": "249.00", "price_after_commission": "215.00",
				"good": map[string]any{"id": "g-free", "slug": "slug-free-160"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/goods/slug-prem-160":
			// Simulate robzi.store clearing is_premium after purchase!
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "g-prem", "slug": "slug-prem-160", "status": "purchased", "is_premium": false})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/goods/slug-free-160":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "g-free", "slug": "slug-free-160", "status": "purchased", "is_premium": false})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/goods/slug-prem-160/renew":
			var body struct{ IsPremium bool `json:"is_premium"` }
			_ = json.NewDecoder(r.Body).Decode(&body)
			relistSent["slug-prem-160"] = body.IsPremium
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/goods/slug-free-160/renew":
			var body struct{ IsPremium bool `json:"is_premium"` }
			_ = json.NewDecoder(r.Body).Decode(&body)
			relistSent["slug-free-160"] = body.IsPremium
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer robziSrv.Close()

	rbxgateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "rg-x", "status": "pending", "amount": 160, "loginUrl": "https://rbxgate.link/d/x"})
	}))
	defer rbxgateSrv.Close()

	tmp := t.TempDir()
	store, _ := OpenStore(filepath.Join(tmp, "state.json"), false, false)
	store.SetAutoRelistMode(RelistAuto)

	robzi := NewRobziClient(filepath.Join(tmp, "cookies.json"), "test", "")
	robzi.baseURL = robziSrv.URL
	_ = robzi.SetCookies(map[string]string{"access_token": "tok"})

	svc := NewService(robzi, NewRbxgateClient("k", rbxgateSrv.URL), store, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Second, nil)
	if err := svc.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got, ok := relistSent["slug-prem-160"]; !ok || !got {
		t.Fatalf("expected slug-prem-160 to relist as PREMIUM even after robzi cleared is_premium, got ok=%v prem=%v", ok, got)
	}
	if got, ok := relistSent["slug-free-160"]; !ok || got {
		t.Fatalf("expected slug-free-160 to relist as FREE, got ok=%v prem=%v", ok, got)
	}

	recP, _ := store.GetDelivery("ord-p")
	recF, _ := store.GetDelivery("ord-f")
	if recP.PremiumCostRUB != 19 || recF.PremiumCostRUB != 0 {
		t.Fatalf("expected prem=19 / free=0, got prem=%.2f free=%.2f", recP.PremiumCostRUB, recF.PremiumCostRUB)
	}

	// Explicit per-lot override takes precedence over global mode
	store.SetAutoRelistMode(RelistFree)
	store.SetLotRelistMode("slug-prem-160", RelistPremium)
	if m := store.ResolveEffectiveRelistMode("slug-prem-160", false); m != RelistPremium {
		t.Fatalf("expected per-lot override premium, got %q", m)
	}
	if m := store.ResolveEffectiveRelistMode("slug-free-160", false); m != RelistFree {
		t.Fatalf("expected fallback free, got %q", m)
	}
}

func TestTruncateUTF8Safe(t *testing.T) {
	s := "В ПРОФИЛЕ ДЕШЕВЛЕ❗️240 ROBUX 🚀 АВТОВЫДАЧА 24/7🚀 МОМЕНТАЛЬНО <tag> & еще текст"
	for _, n := range []int{10, 20, 40, 80} {
		out := truncate(s, n)
		if !utf8.ValidString(out) {
			t.Fatalf("truncate(%d) produced invalid UTF-8: %q", n, out)
		}
	}
}


