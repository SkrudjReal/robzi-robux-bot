package robux

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

type NotifyFunc func(ctx context.Context, htmlText string)

type Service struct {
	Robzi   *RobziClient
	Rbxgate *RbxgateClient
	Store   *Store
	Log     *slog.Logger

	paidStatuses map[string]struct{}
	pollInterval time.Duration

	mu               sync.RWMutex
	notify           NotifyFunc
	sessionAlertSent bool
	lastSeller       *SellerProfile
	lastPollErr      string
	lastPollAt       time.Time
	lastGoodsSync    time.Time
}

func NewService(
	robzi *RobziClient,
	rbxgate *RbxgateClient,
	store *Store,
	log *slog.Logger,
	pollInterval time.Duration,
	paidStatuses []string,
) *Service {
	if pollInterval < 2*time.Second {
		pollInterval = 5 * time.Second
	}
	ps := make(map[string]struct{}, len(paidStatuses))
	for _, s := range paidStatuses {
		if s != "" {
			ps[s] = struct{}{}
		}
	}
	if len(ps) == 0 {
		for _, s := range []string{"paid", "in_progress", "created", "pending"} {
			ps[s] = struct{}{}
		}
	}
	return &Service{
		Robzi:        robzi,
		Rbxgate:      rbxgate,
		Store:        store,
		Log:          log,
		paidStatuses: ps,
		pollInterval: pollInterval,
	}
}

func (s *Service) SetNotifier(fn NotifyFunc) {
	s.mu.Lock()
	s.notify = fn
	s.mu.Unlock()
}

func (s *Service) sendAlert(ctx context.Context, htmlText string) {
	s.mu.RLock()
	fn := s.notify
	s.mu.RUnlock()
	if fn != nil {
		fn(ctx, htmlText)
	}
}

func (s *Service) LastSeller() (*SellerProfile, string, time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var cp *SellerProfile
	if s.lastSeller != nil {
		p := *s.lastSeller
		cp = &p
	}
	return cp, s.lastPollErr, s.lastPollAt
}

func (s *Service) UpdateCookies(ctx context.Context, raw string) (SellerProfile, error) {
	parsed, err := ParseCookies(raw)
	if err != nil {
		return SellerProfile{}, err
	}
	if err := s.Robzi.SetCookies(parsed); err != nil {
		return SellerProfile{}, err
	}
	profile, err := s.Robzi.GetMe(ctx)
	if err != nil {
		return SellerProfile{}, err
	}
	s.mu.Lock()
	s.lastSeller = &profile
	s.lastPollErr = ""
	s.sessionAlertSent = false
	s.mu.Unlock()
	return profile, nil
}

func (s *Service) CheckRobziSession(ctx context.Context) (SellerProfile, error) {
	profile, err := s.Robzi.GetMe(ctx)
	if err != nil {
		s.mu.Lock()
		s.lastPollErr = err.Error()
		s.mu.Unlock()
		return SellerProfile{}, err
	}
	s.mu.Lock()
	s.lastSeller = &profile
	s.lastPollErr = ""
	s.mu.Unlock()
	return profile, nil
}

func (s *Service) RunTestOrder(ctx context.Context, amount int) (ProviderOrder, bool, error) {
	snap := s.Store.Snapshot()
	idem := fmt.Sprintf("admin-test-%d-%d", amount, time.Now().Unix())
	order, err := s.Rbxgate.CreateHostedOrder(ctx, idem, amount, "", snap.DryRun)
	return order, snap.DryRun, err
}

func (s *Service) ConfirmOrderManually(ctx context.Context, robziOrderID string) error {
	if err := s.Robzi.ConfirmSeller(ctx, robziOrderID); err != nil {
		return err
	}
	s.Store.UpdateDelivery(robziOrderID, func(d *Delivery) {
		d.SellerConfirmed = true
	})
	return nil
}

func (s *Service) RunLoop(ctx context.Context) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.Store.Snapshot().AutoDeliveryEnabled {
				continue
			}
			if err := s.PollOnce(ctx); err != nil {
				s.Log.Warn("robux poll tick failed", "err", err)
			}
		}
	}
}

func (s *Service) PollOnce(ctx context.Context) error {
	s.maybeSyncActiveGoods(ctx)

	if err := s.pollNewOrders(ctx); err != nil {
		s.mu.Lock()
		s.lastPollErr = err.Error()
		s.lastPollAt = time.Now()
		alertNeeded := errors.Is(err, ErrSessionExpired) && !s.sessionAlertSent
		if alertNeeded {
			s.sessionAlertSent = true
		}
		s.mu.Unlock()

		if alertNeeded {
			s.Store.SetAutoDelivery(false)
			s.sendAlert(ctx, "🔴 <b>Сессия robzi.store истекла (401/403)!</b>\nАвтовыдача поставлена на паузу. Откройте <b>🍪 Cookies robzi</b> в панели и обновите токены.")
		}
		return err
	}

	s.mu.Lock()
	s.lastPollErr = ""
	s.lastPollAt = time.Now()
	s.sessionAlertSent = false
	s.mu.Unlock()

	s.pollActiveDeliveries(ctx)
	return nil
}

func (s *Service) maybeSyncActiveGoods(ctx context.Context) {
	s.mu.RLock()
	due := time.Since(s.lastGoodsSync) >= 60*time.Second
	s.mu.RUnlock()
	if !due {
		return
	}
	goods, err := s.Robzi.ListMyGoods(ctx, 30)
	if err != nil {
		return
	}
	s.Store.SyncActiveGoodsPremium(goods)
	s.mu.Lock()
	s.lastGoodsSync = time.Now()
	s.mu.Unlock()
}

func (s *Service) pollNewOrders(ctx context.Context) error {
	orders, err := s.Robzi.ListSellerOrders(ctx, 25)
	if err != nil {
		return err
	}
	snap := s.Store.Snapshot()

	for _, o := range orders {
		if o.OrderID == "" {
			continue
		}
		if o.Status == "success" {
			s.handleBuyerConfirmed(ctx, o)
			continue
		}
		if o.Status != "" {
			if _, ok := s.paidStatuses[o.Status]; !ok {
				continue
			}
		}
		if _, exists := s.Store.GetDelivery(o.OrderID); exists {
			continue
		}

		rule, matched := s.Store.ResolveLotRule(o.GoodTitle)
		if !matched {
			s.Store.ClaimOrder(Delivery{
				RobziOrderID: o.OrderID,
				ChatID:       o.ChatID,
				BuyerID:      o.BuyerID,
				LotTitle:     o.GoodTitle,
				Status:       "skipped",
			})
			continue
		}
		robuxAmount := rule.Robux

		chatID, goodSlug, priceRUB, listingPriceRUB := s.resolveOrderDetails(ctx, o)
		wasPremium := s.Store.WasKnownPremium(goodSlug)
		if !wasPremium && goodSlug != "" {
			if g, gerr := s.Robzi.GetGood(ctx, goodSlug); gerr == nil && g.IsPremium {
				wasPremium = true
			}
		}

		robuxCostRUB := EstimateCostRUB(robuxAmount, snap.USDRateRUB, snap.GiftDiscountPct, defaultRbxgateFeeUSD)
		profitRUB := rule.ProfitRUB
		if profitRUB == 0 && priceRUB > 0 {
			profitRUB = priceRUB - robuxCostRUB
		}
		claimed := s.Store.ClaimOrder(Delivery{
			RobziOrderID:    o.OrderID,
			ChatID:          chatID,
			BuyerID:         o.BuyerID,
			GoodSlug:        goodSlug,
			LotTitle:        o.GoodTitle,
			RobuxAmount:     robuxAmount,
			PriceRUB:        priceRUB,
			ListingPriceRUB: listingPriceRUB,
			CostRUB:         robuxCostRUB,
			ProfitRUB:       profitRUB,
			Status:          "new",
		})
		if !claimed {
			continue
		}

		// Auto-relist the purchased lot immediately if enabled (never twice per order).
		relistedPremium := s.maybeAutoRelist(ctx, o.OrderID, goodSlug, o.GoodTitle, wasPremium, snap)
		if wasPremium || relistedPremium {
			basePrice := listingPriceRUB
			if basePrice <= 0 {
				basePrice = priceRUB
			}
			premCost := s.Robzi.GetPremiumBuyPrice(ctx, basePrice)
			if premCost > 0 {
				s.Store.UpdateDelivery(o.OrderID, func(d *Delivery) {
					d.PremiumCostRUB = premCost
					d.CostRUB = robuxCostRUB + premCost
					if rule.ProfitRUB == 0 && priceRUB > 0 {
						d.ProfitRUB = priceRUB - d.CostRUB
					}
				})
			}
		}

		pOrder, err := s.Rbxgate.CreateHostedOrder(ctx, "robzi-"+o.OrderID, robuxAmount, "", snap.DryRun)
		if err != nil {
			s.Store.UpdateDelivery(o.OrderID, func(d *Delivery) {
				d.Status = "failed"
				d.LastError = err.Error()
			})
			s.sendAlert(ctx, fmt.Sprintf(
				"❌ <b>Ошибка создания выдачи rbxgate</b>\nЗаказ: <code>%s</code> (%d R$)\nПричина: <code>%s</code>",
				html.EscapeString(o.OrderID), robuxAmount, html.EscapeString(truncate(err.Error(), 240)),
			))
			continue
		}

		s.Store.UpdateDelivery(o.OrderID, func(d *Delivery) {
			d.Status = "awaiting_buyer"
			d.ProviderOrderID = pOrder.OrderID
			d.LoginURL = pOrder.LoginURL
		})

		if chatID != "" && pOrder.LoginURL != "" {
			msg := fmt.Sprintf(
				"Спасибо за покупку %d R$! Автовыдача запущена.\n\n"+
					"Перейдите по защищённой ссылке для входа и подтверждения 2FA:\n%s\n\n"+
					"После входа робуксы начислятся автоматически за 1–2 минуты.",
				robuxAmount, pOrder.LoginURL,
			)
			if err := s.Robzi.SendMessage(ctx, chatID, msg); err != nil {
				s.Log.Warn("failed to send login url to robzi chat", "order", o.OrderID, "err", err)
			}
		}

		s.sendAlert(ctx, fmt.Sprintf(
			"🆕 <b>Новый заказ %d R$</b>\nrobzi: <code>%s</code>\nrbxgate: <code>%s</code> (dry=%v)\nСсылка отправлена покупателю.",
			robuxAmount, o.OrderID, pOrder.OrderID, snap.DryRun,
		))
	}
	return nil
}

func (s *Service) handleBuyerConfirmed(ctx context.Context, o SellerOrder) {
	rec, exists := s.Store.GetDelivery(o.OrderID)
	if !exists || rec.Status != "completed" || rec.FinalMessageSent {
		return
	}
	tpl := s.Store.FinalMessageText()
	chatID := coalesce(rec.ChatID, o.ChatID)
	if tpl == "" || chatID == "" {
		s.Store.UpdateDelivery(o.OrderID, func(d *Delivery) {
			d.BuyerConfirmed = true
			d.FinalMessageSent = true
		})
		return
	}

	credited := rec.RobuxAmount
	if rec.DeliveredRobux != nil && *rec.DeliveredRobux > 0 {
		credited = *rec.DeliveredRobux
	}
	msg := strings.ReplaceAll(tpl, "{robux}", strconv.Itoa(credited))
	if err := s.Robzi.SendMessage(ctx, chatID, msg); err != nil {
		s.Log.Warn("failed to send final review message", "order", o.OrderID, "err", err)
		return
	}
	s.Store.UpdateDelivery(o.OrderID, func(d *Delivery) {
		d.BuyerConfirmed = true
		d.FinalMessageSent = true
	})
	s.sendAlert(ctx, fmt.Sprintf(
		"⭐ <b>Покупатель подтвердил заказ %d R$</b>\nrobzi: <code>%s</code>\nФинальный текст отправлен в чат.",
		credited, o.OrderID,
	))
}

func (s *Service) resolveOrderDetails(ctx context.Context, o SellerOrder) (chatID, goodSlug string, priceRUB, listingPriceRUB float64) {
	chatID = o.ChatID
	goodSlug = o.GoodSlug
	priceRUB = o.PriceRUB
	listingPriceRUB = o.ListingPriceRUB

	if chatID == "" || goodSlug == "" || listingPriceRUB <= 0 {
		if full, err := s.Robzi.GetOrder(ctx, o.OrderID); err == nil {
			if chatID == "" {
				chatID = full.ChatID
			}
			if goodSlug == "" {
				goodSlug = full.GoodSlug
			}
			if full.PriceRUB > 0 {
				priceRUB = full.PriceRUB
			}
			if full.ListingPriceRUB > 0 {
				listingPriceRUB = full.ListingPriceRUB
			}
			if chatID == "" && full.BuyerID != "" {
				if cid, err := s.Robzi.GetUserChatID(ctx, full.BuyerID); err == nil && cid != "" {
					chatID = cid
				}
			}
		}
	}
	if chatID == "" && o.BuyerID != "" {
		if cid, err := s.Robzi.GetUserChatID(ctx, o.BuyerID); err == nil {
			chatID = cid
		}
	}
	return chatID, goodSlug, priceRUB, listingPriceRUB
}

func (s *Service) maybeAutoRelist(ctx context.Context, orderID, goodSlug, title string, wasPremium bool, snap StateData) bool {
	mode := s.Store.ResolveEffectiveRelistMode(goodSlug, wasPremium)
	if mode != RelistFree && mode != RelistPremium {
		return false
	}
	if goodSlug == "" {
		s.Store.UpdateDelivery(orderID, func(d *Delivery) {
			d.RelistError = "missing_good_slug"
		})
		return false
	}
	isPremium := mode == RelistPremium
	// Safety guard: never spend robzi.store balance on paid premium relist while in DRY-RUN mode.
	if snap.DryRun && isPremium {
		s.sendAlert(ctx, fmt.Sprintf(
			"ℹ️ <b>DRY-RUN: платное премиум-перевыставление пропущено</b>\nЛот: <code>%s</code>\nПереключи режим в LIVE, чтобы списался премиум.",
			html.EscapeString(truncate(title, 80)),
		))
		return false
	}
	if err := s.Robzi.RenewGood(ctx, goodSlug, isPremium); err != nil {
		s.Store.UpdateDelivery(orderID, func(d *Delivery) {
			d.RelistError = err.Error()
		})
		tariff := "бесплатно"
		if isPremium {
			tariff = "ПРЕМИУМ"
		}
		s.sendAlert(ctx, fmt.Sprintf(
			"⚠️ <b>Не удалось перевыставить лот (%s)</b>\nЛот: <code>%s</code>\nОшибка: <code>%s</code>",
			tariff, html.EscapeString(truncate(title, 80)), html.EscapeString(truncate(err.Error(), 220)),
		))
		return false
	}
	s.Store.UpdateDelivery(orderID, func(d *Delivery) {
		d.Relisted = true
		d.RelistError = ""
	})
	tariff := "бесплатно"
	if isPremium {
		tariff = "ПРЕМИУМ"
	}
	s.sendAlert(ctx, fmt.Sprintf(
		"♻️ <b>Лот перевыставлен (%s)</b>\n<code>%s</code>",
		tariff, html.EscapeString(truncate(title, 80)),
	))
	return isPremium
}

func (s *Service) pollActiveDeliveries(ctx context.Context) {
	snap := s.Store.Snapshot()
	for _, rec := range s.Store.ActiveDeliveries() {
		if rec.ProviderOrderID == "" {
			continue
		}
		pOrder, err := s.Rbxgate.GetOrder(ctx, rec.ProviderOrderID)
		if err != nil {
			s.Log.Warn("rbxgate get order failed", "provider_order", rec.ProviderOrderID, "err", err)
			continue
		}

		switch pOrder.Status {
		case "completed":
			credited := rec.RobuxAmount
			if pOrder.DeliveredRobux != nil {
				credited = *pOrder.DeliveredRobux
			}
			s.Store.UpdateDelivery(rec.RobziOrderID, func(d *Delivery) {
				d.Status = "completed"
				d.DeliveredRobux = &credited
				d.CompletedAt = time.Now().Unix()
			})
			if rec.ChatID != "" {
				_ = s.Robzi.SendMessage(ctx, rec.ChatID, fmt.Sprintf(
					"✅ Готово! На ваш аккаунт начислено %d R$.\nПроверьте баланс и подтвердите получение заказа.",
					credited,
				))
			}
			if snap.AutoConfirmSeller {
				if err := s.Robzi.ConfirmSeller(ctx, rec.RobziOrderID); err == nil {
					s.Store.UpdateDelivery(rec.RobziOrderID, func(d *Delivery) {
						d.SellerConfirmed = true
					})
				}
			}
			s.sendAlert(ctx, fmt.Sprintf(
				"✅ <b>Выдано %d R$</b>\nrobzi: <code>%s</code>\nrbxgate: <code>%s</code>",
				credited, rec.RobziOrderID, rec.ProviderOrderID,
			))

		case "partial":
			// Never auto-confirm or auto-retry charge on partial delivery.
			s.Store.UpdateDelivery(rec.RobziOrderID, func(d *Delivery) {
				d.Status = "partial_manual"
				d.DeliveredRobux = pOrder.DeliveredRobux
				d.LastError = coalesce(pOrder.FailureReason, "partial_delivery")
			})
			got := 0
			if pOrder.DeliveredRobux != nil {
				got = *pOrder.DeliveredRobux
			}
			s.sendAlert(ctx, fmt.Sprintf(
				"⚠️ <b>ЧАСТИЧНАЯ ВЫДАЧА — нужно ручное решение!</b>\nrobzi: <code>%s</code>\nЗаказано: %d R$, выдано: %d R$\nrbxgate: <code>%s</code>",
				rec.RobziOrderID, rec.RobuxAmount, got, rec.ProviderOrderID,
			))

		case "failed", "cancelled":
			s.Store.UpdateDelivery(rec.RobziOrderID, func(d *Delivery) {
				d.Status = pOrder.Status
				d.LastError = pOrder.FailureReason
			})
			s.sendAlert(ctx, fmt.Sprintf(
				"❌ <b>Выдача %s</b>\nrobzi: <code>%s</code> (%d R$)\nПричина: <code>%s</code>",
				html.EscapeString(pOrder.Status), html.EscapeString(rec.RobziOrderID), rec.RobuxAmount, html.EscapeString(coalesce(pOrder.FailureReason, "unknown")),
			))

		case "processing":
			if rec.Status != "processing" {
				s.Store.UpdateDelivery(rec.RobziOrderID, func(d *Delivery) {
					d.Status = "processing"
				})
			}
		}
	}
}
