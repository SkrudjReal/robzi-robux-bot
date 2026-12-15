package bot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/SkrudjReal/robzi-robux-bot/internal/robux"
)

const (
	stateAwaitCookies   = "await_cookies"
	stateAwaitLotRule   = "await_lot_rule"
	stateAwaitMSAccount = "await_ms_account"
	stateAwaitPricing   = "await_pricing"
	stateAwaitFinalMsg  = "await_final_msg"
)

func (e *Engine) isPanelAdmin(userID int64) bool {
	if userID == 0 {
		return false
	}
	if len(e.cfg.AdminIDs) > 0 {
		return e.cfg.IsAdmin(userID)
	}
	if e.robuxSvc == nil {
		return false
	}
	ownerID, _ := e.robuxSvc.Store.EnsureOwner(userID)
	return ownerID == userID
}

func (e *Engine) adminRecipients() []int64 {
	seen := make(map[int64]struct{})
	var ids []int64
	for id := range e.cfg.AdminIDs {
		if id != 0 {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	if e.robuxSvc != nil {
		if owner := e.robuxSvc.Store.OwnerID(); owner != 0 {
			if _, ok := seen[owner]; !ok {
				ids = append(ids, owner)
			}
		}
	}
	return ids
}

func (e *Engine) NotifyAdmins(ctx context.Context, htmlText string) {
	for _, id := range e.adminRecipients() {
		if err := sendWithReconnectRetry(ctx, func() error {
			return e.SendHTML(ctx, id, htmlText, nil)
		}); err != nil {
			e.log.Warn("failed to notify admin", "admin_id", id, "err", err)
		}
	}
}

func sendWithReconnectRetry(ctx context.Context, send func() error) error {
	return retrySend(ctx, []time.Duration{
		1500 * time.Millisecond,
		2 * time.Second,
		2500 * time.Millisecond,
		3 * time.Second,
	}, send)
}

func retrySend(ctx context.Context, backoffs []time.Duration, send func() error) error {
	var lastErr error
	for attempt := 0; attempt <= len(backoffs); attempt++ {
		err := send()
		if err == nil {
			return nil
		}
		lastErr = err
		msg := strings.ToLower(err.Error())
		// Never retry permanent formatting or Telegram permission errors.
		if strings.Contains(msg, "invalid html") ||
			strings.Contains(msg, "user_is_blocked") ||
			strings.Contains(msg, "chat_write_forbidden") ||
			strings.Contains(msg, "peer_id_invalid") {
			return err
		}
		if attempt == len(backoffs) {
			break
		}
		t := time.NewTimer(backoffs[attempt])
		select {
		case <-ctx.Done():
			t.Stop()
			return lastErr
		case <-t.C:
		}
	}
	return lastErr
}

func (e *Engine) setAdminInputState(userID int64, state string) {
	e.mu.Lock()
	if state == "" {
		delete(e.adminInputState, userID)
	} else {
		e.adminInputState[userID] = state
	}
	e.mu.Unlock()
}

func (e *Engine) getAdminInputState(userID int64) string {
	e.mu.RLock()
	st := e.adminInputState[userID]
	e.mu.RUnlock()
	return st
}

func (e *Engine) hasAdminInputState(userID int64) bool {
	return e.getAdminInputState(userID) != ""
}

func (e *Engine) handleAdminProbeCmd(ctx context.Context, ev *middleware.Event) error {
	if !e.isPanelAdmin(ev.UserID) {
		return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s Доступ только для администратора.", rich.DefaultIcons.Lock.HTML()), nil)
	}
	htmlText, kb := e.buildAdminDashboard(ctx, true)
	return e.SendHTML(ctx, ev.ChatID, htmlText, kb)
}

func (e *Engine) buildAdminDashboard(ctx context.Context, refreshLive bool) (string, *rich.Keyboard) {
	snap := e.robuxSvc.Store.Snapshot()
	stats := e.robuxSvc.Store.Stats()

	robziStatus := "не подключен (нужны cookies)"
	if e.robuxSvc.Robzi.HasCookies() {
		if refreshLive {
			pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			prof, err := e.robuxSvc.CheckRobziSession(pCtx)
			cancel()
			if err != nil {
				robziStatus = fmt.Sprintf("ошибка сессии (<code>%s</code>)", html.EscapeString(shortErr(err)))
			} else {
				name := prof.Username
				if name == "" {
					name = prof.ID
				}
				robziStatus = fmt.Sprintf("<b>%s</b>", html.EscapeString(name))
			}
		} else {
			prof, lastErr, _ := e.robuxSvc.LastSeller()
			if prof != nil {
				name := prof.Username
				if name == "" {
					name = prof.ID
				}
				robziStatus = fmt.Sprintf("<b>%s</b>", html.EscapeString(name))
			} else if lastErr != "" {
				robziStatus = fmt.Sprintf("ошибка (<code>%s</code>)", html.EscapeString(shortText(lastErr, 90)))
			} else {
				robziStatus = fmt.Sprintf("cookies загружены (%d)", len(e.robuxSvc.Robzi.CookieNames()))
			}
		}
	}

	rgStatus := "API-ключ не задан"
	if e.robuxSvc.Rbxgate.Configured() {
		rCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		bal, berr := e.robuxSvc.Rbxgate.GetBalance(rCtx)
		accs, _ := e.robuxSvc.Rbxgate.GetAccounts(rCtx)
		cancel()
		if berr != nil {
			rgStatus = fmt.Sprintf("ошибка (<code>%s</code>)", html.EscapeString(shortErr(berr)))
		} else {
			rgStatus = fmt.Sprintf(
				"<b>$%.2f</b> · $%.2f/выдача · MS: <b>%d</b>",
				bal.BalanceUSD, bal.Tariff.FeeUSD, len(accs),
			)
		}
	}

	autoBadge := "<b>Пауза</b>"
	toggleBtn := rich.RecommendedCallback("Запустить автовыдачу", "adm:toggle_auto", rich.DefaultIcons.Rocket.ID)
	if snap.AutoDeliveryEnabled {
		autoBadge = "<b>Активна 24/7</b>"
		toggleBtn = rich.DangerCallback("Поставить на паузу", "adm:toggle_auto", rich.DefaultIcons.Close.ID)
	}

	modeBadge := "DRY-RUN"
	if !snap.DryRun {
		modeBadge = "LIVE"
	}

	confirmBadge := "вручную"
	if snap.AutoConfirmSeller {
		confirmBadge = "авто"
	}

	relistBadge := formatRelistMode(snap.AutoRelistMode)

	body := fmt.Sprintf(
		"%s <b>Robzi.store · Автовыдача Robux</b>\n\n"+
			"Автовыдача: %s\n"+
			"Режим: <b>%s</b> · Подтверждение: <b>%s</b>\n"+
			"Перевыставление: <b>%s</b>\n\n"+
			"<b>Подключения</b>\n"+
			"• robzi.store: %s\n"+
			"• rbxgate: %s\n\n"+
			"<b>Заказы</b>\n"+
			"• Всего: <b>%d</b> · В работе: <b>%d</b> · Выдано: <b>%d</b>\n"+
			"• Ручных: <b>%d</b> · Ошибок: <b>%d</b> · Правил лотов: <b>%d</b>",
		rich.DefaultIcons.Bot.HTML(),
		autoBadge,
		modeBadge, confirmBadge,
		relistBadge,
		robziStatus,
		rgStatus,
		stats.Total, stats.Active, stats.Completed,
		stats.Manual, stats.Failed, len(snap.LotRules),
	)

	kb := rich.NewKeyboard().
		Row(toggleBtn).
		Row(
			rich.NeutralCallback("Заказы", "adm:orders", 0),
			rich.NeutralCallback("Отчёт", "adm:report:today", 0),
		).
		Row(
			rich.NeutralCallback("Баланс и MS", "adm:wallet", 0),
			rich.NeutralCallback("Лоты (R$)", "adm:lots", 0),
		).
		Row(
			rich.NeutralCallback("Тест 80 R$ (dry)", "adm:test80", 0),
			rich.NeutralCallback("Cookies robzi", "adm:cookies", 0),
		).
		Row(
			rich.NeutralCallback("Настройки", "adm:settings", 0),
			rich.NeutralCallback("Обновить", "adm:home", rich.DefaultIcons.Refresh.ID),
		)

	return body, kb
}

func (e *Engine) handleAdminCallback(ctx context.Context, ev *middleware.Event) (bool, error) {
	if !strings.HasPrefix(ev.Data, "adm:") {
		return false, nil
	}
	if !e.isPanelAdmin(ev.UserID) {
		_ = e.AnswerCallback(ctx, ev.QueryID, "Доступ только для администратора", true)
		return true, nil
	}

	e.setAdminInputState(ev.UserID, "")

	switch {
	case ev.Data == "adm:home":
		_ = e.AnswerCallback(ctx, ev.QueryID, "Обновляю...", false)
		body, kb := e.buildAdminDashboard(ctx, true)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:toggle_auto":
		snap := e.robuxSvc.Store.Snapshot()
		if !snap.AutoDeliveryEnabled && !e.robuxSvc.Robzi.HasCookies() {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Сначала добавьте cookies robzi.store!", true)
			return true, nil
		}
		enabled := e.robuxSvc.Store.ToggleAutoDelivery()
		if enabled {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Автовыдача запущена!", false)
		} else {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Автовыдача на паузе", false)
		}
		body, kb := e.buildAdminDashboard(ctx, false)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:poll_now":
		if !e.robuxSvc.Robzi.HasCookies() {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Сначала добавьте cookies robzi.store", true)
			return true, nil
		}
		_ = e.AnswerCallback(ctx, ev.QueryID, "Проверяю заказы robzi.store...", false)
		pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := e.robuxSvc.PollOnce(pCtx)
		cancel()
		if err != nil {
			_ = e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s Ошибка проверки: <code>%s</code>", rich.DefaultIcons.Close.HTML(), html.EscapeString(err.Error())), nil)
		}
		body, kb := e.buildAdminDashboard(ctx, false)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:wallet":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		body, kb := e.buildWalletView(ctx)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:orders":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		body, kb := e.buildOrdersView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case strings.HasPrefix(ev.Data, "adm:report:"):
		period := strings.TrimPrefix(ev.Data, "adm:report:")
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		body, kb := e.buildReportView(period)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case strings.HasPrefix(ev.Data, "adm:confirm:"):
		orderID := strings.TrimPrefix(ev.Data, "adm:confirm:")
		cCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := e.robuxSvc.ConfirmOrderManually(cCtx, orderID)
		cancel()
		if err != nil {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Ошибка: "+shortErr(err), true)
			return true, nil
		}
		_ = e.AnswerCallback(ctx, ev.QueryID, "Заказ подтверждён на robzi.store", false)
		body, kb := e.buildOrdersView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:test80":
		_ = e.AnswerCallback(ctx, ev.QueryID, "Создаю тестовый заказ 80 R$...", false)
		tCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		order, isDry, err := e.robuxSvc.RunTestOrder(tCtx, 80)
		cancel()
		if err != nil {
			body := fmt.Sprintf(
				"%s <b>Ошибка тестового заказа rbxgate</b>\n\n<code>%s</code>",
				rich.DefaultIcons.Close.HTML(), html.EscapeString(err.Error()),
			)
			kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад в панель", "adm:home", rich.DefaultIcons.Back.ID))
			return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)
		}
		modeText := "DRY-RUN (вход без покупки и списания)"
		if !isDry {
			modeText = "LIVE (реальная покупка!)"
		}
		body := fmt.Sprintf(
			"%s <b>Тестовый заказ создан в rbxgate</b>\n\n"+
				"• ID: <code>%s</code>\n"+
				"• Сумма: <b>%d R$</b>\n"+
				"• Статус: <code>%s</code>\n"+
				"• Режим: <b>%s</b>\n\n"+
				"Открой ссылку ниже, чтобы проверить интерфейс входа для покупателя:",
			rich.DefaultIcons.Check.HTML(),
			html.EscapeString(order.OrderID),
			order.OrderedRobux,
			html.EscapeString(order.RawStatus),
			modeText,
		)
		kb := rich.NewKeyboard()
		if order.LoginURL != "" {
			kb.Row(
				rich.RecommendedURL("Открыть ссылку входа", order.LoginURL, rich.DefaultIcons.Link.ID),
				rich.NeutralCopy("Скопировать URL", order.LoginURL, rich.DefaultIcons.Copy.ID),
			)
		}
		kb.Row(rich.NeutralCallback("Назад в панель", "adm:home", rich.DefaultIcons.Back.ID))
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:cookies":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		e.setAdminInputState(ev.UserID, stateAwaitCookies)
		body := fmt.Sprintf(
			"%s <b>Обновление Cookies robzi.store</b>\n\n"+
				"Открой в Chrome/Firefox: <code>DevTools → Application/Storage → Cookies → https://robzi.store</code> и отправь сюда следующим сообщением:\n\n"+
				"<pre>access_token=eyJ...\nrefresh_token=eyJ...\n__ddg1_=...</pre>\n\n"+
				"Либо вставь JSON целиком из расширения <b>Cookie-Editor</b>.\n"+
				"<i>Сообщение с токенами бот сразу удалит из чата, а refresh_token (на 30 дней) будет автоматически продлевать сессию.</i>",
			rich.DefaultIcons.Lock.HTML(),
		)
		kb := rich.NewKeyboard().Row(rich.DangerCallback("Отмена", "adm:home", rich.DefaultIcons.Close.ID))
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:add_ms":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		e.setAdminInputState(ev.UserID, stateAwaitMSAccount)
		body := fmt.Sprintf(
			"%s <b>Добавить Microsoft-аккаунт в rbxgate</b>\n\n"+
				"Отправь следующим сообщением в одном из форматов:\n"+
				"• <code>email@outlook.com:password</code>\n"+
				"• <code>email@outlook.com:password:US</code> (с регионом)\n\n"+
				"<i>Сообщение с паролем бот сразу удалит из чата.</i>",
			rich.DefaultIcons.Shield.HTML(),
		)
		kb := rich.NewKeyboard().Row(rich.DangerCallback("Отмена", "adm:wallet", rich.DefaultIcons.Close.ID))
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:lots":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		body, kb := e.buildLotsView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:goods":
		_ = e.AnswerCallback(ctx, ev.QueryID, "Загружаю витрину...", false)
		body, kb := e.buildStorefrontView(ctx)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case strings.HasPrefix(ev.Data, "adm:relist:"):
		rest := strings.TrimPrefix(ev.Data, "adm:relist:")
		mode, idxStr, ok := strings.Cut(rest, ":")
		idx, err := strconv.Atoi(idxStr)
		if !ok || err != nil {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Неверный индекс лота", true)
			return true, nil
		}
		e.mu.RLock()
		var slug, title string
		if idx >= 0 && idx < len(e.lastRobziGoods) {
			slug = e.lastRobziGoods[idx].Slug
			title = e.lastRobziGoods[idx].Title
		}
		e.mu.RUnlock()
		if slug == "" {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Список устарел — нажмите Обновить", true)
			return true, nil
		}
		isPremium := mode == "prem"
		rCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		rerr := e.robuxSvc.Robzi.RenewGood(rCtx, slug, isPremium)
		cancel()
		if rerr != nil {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Ошибка: "+shortErr(rerr), true)
			return true, nil
		}
		tariff := "бесплатно"
		if isPremium {
			tariff = "ПРЕМИУМ"
		}
		_ = e.AnswerCallback(ctx, ev.QueryID, fmt.Sprintf("Выставлен (%s): %s", tariff, shortText(title, 24)), false)
		body, kb := e.buildStorefrontView(ctx)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case strings.HasPrefix(ev.Data, "adm:lotmode:"):
		idx, err := strconv.Atoi(strings.TrimPrefix(ev.Data, "adm:lotmode:"))
		if err != nil {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Неверный индекс лота", true)
			return true, nil
		}
		e.mu.RLock()
		var slug, title string
		if idx >= 0 && idx < len(e.lastRobziGoods) {
			slug = e.lastRobziGoods[idx].Slug
			title = e.lastRobziGoods[idx].Title
		}
		e.mu.RUnlock()
		if slug == "" {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Список устарел — нажмите Обновить", true)
			return true, nil
		}
		next := e.robuxSvc.Store.CycleLotRelistMode(slug)
		label := "По умолчанию (авто)"
		switch next {
		case "premium":
			label = "ПРЕМИУМ"
		case "free":
			label = "Бесплатно"
		case "off":
			label = "Не перевыставлять"
		}
		_ = e.AnswerCallback(ctx, ev.QueryID, fmt.Sprintf("%s → %s", shortText(title, 20), label), false)
		body, kb := e.buildStorefrontView(ctx)
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:lot_add":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		e.setAdminInputState(ev.UserID, stateAwaitLotRule)
		body := "<b>Добавить или обновить правило лота</b>\n\n" +
			"Формат с прибылью: <code>фраза = R$ = прибыль ₽</code>\n" +
			"• <code>80 robux = 80 = 50</code> (80 R$, +50 ₽)\n" +
			"• <code>160 robux = 160 = 70</code> (160 R$, +70 ₽)\n\n" +
			"Или без прибыли: <code>320 рб = 320</code>"
		kb := rich.NewKeyboard().Row(rich.DangerCallback("Отмена", "adm:lots", rich.DefaultIcons.Close.ID))
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case strings.HasPrefix(ev.Data, "adm:lot_del:"):
		idx, _ := strconv.Atoi(strings.TrimPrefix(ev.Data, "adm:lot_del:"))
		e.robuxSvc.Store.DeleteLotRule(idx)
		_ = e.AnswerCallback(ctx, ev.QueryID, "Правило удалено", false)
		body, kb := e.buildLotsView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:settings":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		body, kb := e.buildSettingsView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:toggle_dry":
		dry := e.robuxSvc.Store.ToggleDryRun()
		if dry {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Режим DRY-RUN включён (без списания)", false)
		} else {
			_ = e.AnswerCallback(ctx, ev.QueryID, "ВНИМАНИЕ: включён боевой режим LIVE!", true)
		}
		body, kb := e.buildSettingsView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:toggle_confirm":
		on := e.robuxSvc.Store.ToggleAutoConfirm()
		if on {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Автоподтверждение на robzi.store ВКЛ", false)
		} else {
			_ = e.AnswerCallback(ctx, ev.QueryID, "Автоподтверждение ВЫКЛ", false)
		}
		body, kb := e.buildSettingsView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:cycle_relist":
		mode := e.robuxSvc.Store.CycleAutoRelistMode()
		switch mode {
		case "auto":
			_ = e.AnswerCallback(ctx, ev.QueryID, "По лоту (авто): премиум → премиум, обычный → бесплатно", false)
		case "free":
			_ = e.AnswerCallback(ctx, ev.QueryID, "Автоперевыставление: все Бесплатно", false)
		case "premium":
			_ = e.AnswerCallback(ctx, ev.QueryID, "Автоперевыставление: все ПРЕМИУМ (с баланса robzi!)", true)
		default:
			_ = e.AnswerCallback(ctx, ev.QueryID, "Автоперевыставление выключено", false)
		}
		body, kb := e.buildSettingsView()
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:set_pricing":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		e.setAdminInputState(ev.UserID, stateAwaitPricing)
		snap := e.robuxSvc.Store.Snapshot()
		body := fmt.Sprintf(
			"<b>Настройка авторасчёта прибыли</b>\n\n"+
				"Текущие значения: курс <b>%.1f ₽/$</b>, скидка на Xbox-коды <b>%.1f%%</b>.\n\n"+
				"Отправь курс (или курс и скидку через пробел):\n"+
				"• <code>85</code> — только курс 85 ₽/$\n"+
				"• <code>85 14.5</code> — курс 85 ₽/$ и скидка 14.5%% на гифт-карты\n"+
				"• <code>82 0</code> — курс 82 ₽/$ без скидки",
			snap.USDRateRUB, snap.GiftDiscountPct,
		)
		kb := rich.NewKeyboard().Row(rich.DangerCallback("Отмена", "adm:settings", rich.DefaultIcons.Close.ID))
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)

	case ev.Data == "adm:set_final_msg":
		_ = e.AnswerCallback(ctx, ev.QueryID, "", false)
		e.setAdminInputState(ev.UserID, stateAwaitFinalMsg)
		cur := e.robuxSvc.Store.FinalMessageText()
		curHTML := "<i>выключен</i>"
		if cur != "" {
			curHTML = fmt.Sprintf("<code>%s</code>", html.EscapeString(cur))
		}
		body := fmt.Sprintf(
			"<b>Финальный текст после подтверждения покупателем</b>\n\n"+
				"Сейчас: %s\n\n"+
				"Бот автоматически отправит это сообщение в чат заказа на robzi.store, как только покупатель подтвердит получение.\n\n"+
				"Отправь новый текст следующим сообщением (можно вставить <code>{robux}</code> для суммы) или отправь <code>-</code> чтобы отключить.",
			curHTML,
		)
		kb := rich.NewKeyboard().Row(rich.DangerCallback("Отмена", "adm:settings", rich.DefaultIcons.Close.ID))
		return true, e.editOrSendHTML(ctx, ev.ChatID, ev.MessageID, body, kb)
	}

	_ = e.AnswerCallback(ctx, ev.QueryID, "Неизвестная команда", true)
	return true, nil
}

func (e *Engine) handleAdminTextInput(ctx context.Context, ev *middleware.Event) error {
	if !e.isPanelAdmin(ev.UserID) {
		e.setAdminInputState(ev.UserID, "")
		return nil
	}
	state := e.getAdminInputState(ev.UserID)
	e.setAdminInputState(ev.UserID, "")

	switch state {
	case stateAwaitCookies:
		if ev.MessageID != 0 {
			_ = e.DeleteMessages(ctx, ev.ChatID, []int32{ev.MessageID})
		}
		cCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		prof, err := e.robuxSvc.UpdateCookies(cCtx, ev.Text)
		cancel()
		if err != nil {
			kb := rich.NewKeyboard().
				Row(rich.PrimaryCallback("Попробовать снова", "adm:cookies", rich.DefaultIcons.Lock.ID)).
				Row(rich.NeutralCallback("Назад в панель", "adm:home", rich.DefaultIcons.Back.ID))
			return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf(
				"%s <b>Не удалось авторизоваться на robzi.store</b>\n\n<code>%s</code>",
				rich.DefaultIcons.Close.HTML(), html.EscapeString(err.Error()),
			), kb)
		}
		name := prof.Username
		if name == "" {
			name = prof.ID
		}
		kb := rich.NewKeyboard().Row(rich.RecommendedCallback("Открыть панель", "adm:home", rich.DefaultIcons.Home.ID))
		return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf(
			"%s <b>Cookies сохранены и проверены!</b>\n\nАккаунт продавца: <b>%s</b>\nID: <code>%s</code>",
			rich.DefaultIcons.Check.HTML(), html.EscapeString(name), html.EscapeString(prof.ID),
		), kb)

	case stateAwaitLotRule:
		parts := strings.Split(ev.Text, "=")
		if len(parts) < 2 || len(parts) > 3 {
			kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад к лотам", "adm:lots", rich.DefaultIcons.Back.ID))
			return e.SendHTML(ctx, ev.ChatID, "Неверный формат. Пример: <code>80 robux = 80 = 50</code>", kb)
		}
		phrase := strings.TrimSpace(parts[0])
		amount, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		var profit float64
		if len(parts) == 3 {
			pStr := strings.ReplaceAll(strings.TrimSpace(parts[2]), ",", ".")
			pStr = strings.TrimRight(pStr, "₽рР ")
			var perr error
			profit, perr = strconv.ParseFloat(strings.TrimSpace(pStr), 64)
			if perr != nil || profit < 0 {
				kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад к лотам", "adm:lots", rich.DefaultIcons.Back.ID))
				return e.SendHTML(ctx, ev.ChatID, "Некорректная прибыль. Пример: <code>80 robux = 80 = 50</code>", kb)
			}
		}
		if phrase == "" || err != nil || amount <= 0 {
			kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад к лотам", "adm:lots", rich.DefaultIcons.Back.ID))
			return e.SendHTML(ctx, ev.ChatID, "Неверный формат. Пример: <code>80 robux = 80 = 50</code>", kb)
		}
		e.robuxSvc.Store.AddLotRule(phrase, amount, profit)
		body, kb := e.buildLotsView()
		return e.SendHTML(ctx, ev.ChatID, body, kb)

	case stateAwaitMSAccount:
		if ev.MessageID != 0 {
			_ = e.DeleteMessages(ctx, ev.ChatID, []int32{ev.MessageID})
		}
		parts := strings.Split(strings.TrimSpace(ev.Text), ":")
		if len(parts) < 2 {
			kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад", "adm:wallet", rich.DefaultIcons.Back.ID))
			return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s Неверный формат. Нужен <code>email:password</code>", rich.DefaultIcons.Warning.HTML()), kb)
		}
		market := ""
		if len(parts) >= 3 {
			market = parts[2]
		}
		aCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		res, err := e.robuxSvc.Rbxgate.AddAccount(aCtx, parts[0], parts[1], "", market)
		cancel()
		kb := rich.NewKeyboard().Row(rich.NeutralCallback("Баланс и MS", "adm:wallet", rich.DefaultIcons.Wallet.ID))
		if err != nil {
			return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s Ошибка добавления MS-аккаунта:\n<code>%s</code>", rich.DefaultIcons.Close.HTML(), html.EscapeString(err.Error())), kb)
		}
		return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s MS-аккаунт отправлен в rbxgate:\n<code>%v</code>", rich.DefaultIcons.Check.HTML(), res), kb)

	case stateAwaitPricing:
		fields := strings.Fields(strings.ReplaceAll(ev.Text, ",", "."))
		if len(fields) == 0 || len(fields) > 2 {
			kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад", "adm:settings", rich.DefaultIcons.Back.ID))
			return e.SendHTML(ctx, ev.ChatID, "Неверный формат. Пример: <code>85 14.5</code>", kb)
		}
		rate, err := strconv.ParseFloat(strings.TrimRight(fields[0], "₽$"), 64)
		if err != nil || rate <= 0 {
			kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад", "adm:settings", rich.DefaultIcons.Back.ID))
			return e.SendHTML(ctx, ev.ChatID, "Неверный курс. Пример: <code>85 14.5</code>", kb)
		}
		disc := e.robuxSvc.Store.Snapshot().GiftDiscountPct
		if len(fields) == 2 {
			d, derr := strconv.ParseFloat(strings.TrimRight(fields[1], "%"), 64)
			if derr != nil || d < 0 || d >= 90 {
				kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад", "adm:settings", rich.DefaultIcons.Back.ID))
				return e.SendHTML(ctx, ev.ChatID, "Скидка должна быть от 0 до 89. Пример: <code>85 14.5</code>", kb)
			}
			disc = d
		}
		e.robuxSvc.Store.SetPricing(rate, disc)
		body, kb := e.buildSettingsView()
		return e.SendHTML(ctx, ev.ChatID, body, kb)

	case stateAwaitFinalMsg:
		e.robuxSvc.Store.SetFinalMessage(ev.Text)
		body, kb := e.buildSettingsView()
		return e.SendHTML(ctx, ev.ChatID, body, kb)
	}
	return nil
}

func (e *Engine) buildWalletView(ctx context.Context) (string, *rich.Keyboard) {
	rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	bal, berr := e.robuxSvc.Rbxgate.GetBalance(rCtx)
	accs, aerr := e.robuxSvc.Rbxgate.GetAccounts(rCtx)
	cat, _ := e.robuxSvc.Rbxgate.GetCatalog(rCtx)
	cancel()

	var sb strings.Builder
	sb.WriteString("<b>Баланс rbxgate и MS-аккаунты</b>\n\n")
	if berr != nil {
		sb.WriteString(fmt.Sprintf("Ошибка баланса: <code>%s</code>\n", html.EscapeString(berr.Error())))
	} else {
		sb.WriteString(fmt.Sprintf("• Баланс комиссий: <b>$%.2f</b>\n", bal.BalanceUSD))
		sb.WriteString(fmt.Sprintf("• Тариф: <b>$%.2f</b> + %.1f%% за выдачу\n\n", bal.Tariff.FeeUSD, bal.Tariff.FeePercent))
	}

	sb.WriteString("<b>MS-аккаунты</b>\n")
	if aerr != nil {
		sb.WriteString(fmt.Sprintf("• Ошибка: <code>%s</code>\n", html.EscapeString(aerr.Error())))
	} else if len(accs) == 0 {
		sb.WriteString("• <i>Нет подключённых аккаунтов.</i>\n")
	} else {
		for _, a := range accs {
			bStr := "?"
			if a.Balance != nil {
				bStr = fmt.Sprintf("%.2f %s", *a.Balance, a.Currency)
			}
			st := "активен"
			if a.Paused || !a.Active {
				st = "пауза"
			}
			sb.WriteString(fmt.Sprintf("• <code>%s</code> [%s, %s] — <b>%s</b>\n", html.EscapeString(a.Email), html.EscapeString(a.Market), st, bStr))
		}
	}

	if len(cat) > 0 {
		sb.WriteString("\n<b>Каталог паков rbxgate (примеры):</b>\n")
		maxShow := 6
		if len(cat) < maxShow {
			maxShow = len(cat)
		}
		for _, c := range cat[:maxShow] {
			sb.WriteString(fmt.Sprintf("• <b>%d R$</b> — $%.2f (%d пак.)\n", c.Robux, c.PriceUSD, c.Packs))
		}
	}

	kb := rich.NewKeyboard().
		Row(rich.PrimaryCallback("+ Добавить MS-аккаунт", "adm:add_ms", rich.DefaultIcons.Shield.ID)).
		Row(
			rich.NeutralCallback("Обновить", "adm:wallet", rich.DefaultIcons.Refresh.ID),
			rich.NeutralCallback("Назад", "adm:home", rich.DefaultIcons.Back.ID),
		)
	return sb.String(), kb
}

func (e *Engine) buildOrdersView() (string, *rich.Keyboard) {
	list := e.robuxSvc.Store.ListDeliveries(8)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%s <b>Последние заказы</b>\n\n", rich.DefaultIcons.List.HTML()))

	kb := rich.NewKeyboard()
	if len(list) == 0 {
		sb.WriteString("<i>Заказов пока нет. Как только включишь автовыдачу и придёт оплаченный заказ на robzi.store, он появится здесь.</i>")
	} else {
		for _, d := range list {
			if d.Status == "skipped" {
				continue
			}
			icon := "⏳"
			switch d.Status {
			case "completed":
				icon = "✅"
			case "partial_manual":
				icon = "⚠️"
			case "failed", "cancelled":
				icon = "❌"
			}
			sb.WriteString(fmt.Sprintf(
				"%s <code>%s</code> · <b>%d R$</b> · <code>%s</code>\n",
				icon, html.EscapeString(shortText(d.RobziOrderID, 14)), d.RobuxAmount, html.EscapeString(d.Status),
			))
			if (d.Status == "completed" || d.Status == "partial_manual") && !d.SellerConfirmed {
				kb.Row(rich.RecommendedCallback(
					fmt.Sprintf("Подтвердить %s (%d R$)", shortText(d.RobziOrderID, 10), d.RobuxAmount),
					"adm:confirm:"+d.RobziOrderID,
					rich.DefaultIcons.Check.ID,
				))
			}
		}
	}

	kb.Row(
		rich.NeutralCallback("Проверить заказы", "adm:poll_now", 0),
		rich.NeutralCallback("Отчёт", "adm:report:today", 0),
	).Row(
		rich.NeutralCallback("Обновить", "adm:orders", rich.DefaultIcons.Refresh.ID),
		rich.NeutralCallback("Назад", "adm:home", rich.DefaultIcons.Back.ID),
	)
	return sb.String(), kb
}

func (e *Engine) buildReportView(period string) (string, *rich.Keyboard) {
	now := time.Now()
	var since int64
	var label string
	switch period {
	case "7d":
		since = now.Add(-7 * 24 * time.Hour).Unix()
		label = "за 7 дней"
	case "all":
		since = 0
		label = "за всё время"
	default:
		period = "today"
		startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		since = startOfDay.Unix()
		label = "за сегодня"
	}

	rep := e.robuxSvc.Store.Report(since, 6)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("<b>Отчёт и прибыль (%s)</b>\n\n", label))
	sb.WriteString(fmt.Sprintf("• Продано заказов: <b>%d</b>\n", rep.CompletedCount))
	sb.WriteString(fmt.Sprintf("• Выдано Robux: <b>%d R$</b>\n", rep.TotalRobux))
	if rep.TotalRevenue > 0 {
		sb.WriteString(fmt.Sprintf("• На руки (robzi): <b>%.0f ₽</b>\n", rep.TotalRevenue))
	}
	if rep.TotalCost > 0 {
		if rep.TotalPremiumCost > 0 {
			sb.WriteString(fmt.Sprintf("• Себестоимость: <b>~%.0f ₽</b> (в т.ч. премиум %.0f ₽ · %.0f ₽/$ · −%.1f%%)\n", rep.TotalCost, rep.TotalPremiumCost, rep.USDRateRUB, rep.GiftDiscountPct))
		} else {
			sb.WriteString(fmt.Sprintf("• Себестоимость: <b>~%.0f ₽</b> (%.0f ₽/$ · −%.1f%%)\n", rep.TotalCost, rep.USDRateRUB, rep.GiftDiscountPct))
		}
	}
	sign := "+"
	if rep.TotalProfit < 0 {
		sign = ""
	}
	sb.WriteString(fmt.Sprintf("• Чистая прибыль: <b>%s%.0f ₽</b>\n", sign, rep.TotalProfit))

	if len(rep.ByRobux) > 0 {
		sb.WriteString("\n<b>По номиналам</b>\n")
		for _, row := range rep.ByRobux {
			rSign := "+"
			if row.ProfitRUB < 0 {
				rSign = ""
			}
			sb.WriteString(fmt.Sprintf("• <b>%d R$</b> — %d шт. (%s%.0f ₽)\n", row.Robux, row.Count, rSign, row.ProfitRUB))
		}
	} else {
		sb.WriteString("\n<i>За этот период завершённых выдач пока нет.</i>\n")
	}

	if len(rep.Recent) > 0 {
		sb.WriteString("\n<b>Последние транзакции</b>\n")
		for _, d := range rep.Recent {
			ts := d.CompletedAt
			if ts == 0 {
				ts = d.UpdatedAt
			}
			tStr := time.Unix(ts, 0).Format("02.01 15:04")
			dSign := "+"
			if d.ProfitRUB < 0 {
				dSign = ""
			}
			sb.WriteString(fmt.Sprintf("• %s · <b>%d R$</b> · %s%.0f ₽ · <code>%s</code>\n", tStr, d.RobuxAmount, dSign, d.ProfitRUB, shortText(d.RobziOrderID, 10)))
		}
	}

	btnToday := rich.NeutralCallback("Сегодня", "adm:report:today", 0)
	btn7d := rich.NeutralCallback("7 дней", "adm:report:7d", 0)
	btnAll := rich.NeutralCallback("Всё время", "adm:report:all", 0)
	switch period {
	case "7d":
		btn7d = rich.PrimaryCallback("7 дней", "adm:report:7d", 0)
	case "all":
		btnAll = rich.PrimaryCallback("Всё время", "adm:report:all", 0)
	default:
		btnToday = rich.PrimaryCallback("Сегодня", "adm:report:today", 0)
	}

	kb := rich.NewKeyboard().
		Row(btnToday, btn7d, btnAll).
		Row(
			rich.NeutralCallback("Лоты и прибыль", "adm:lots", 0),
			rich.NeutralCallback("Назад", "adm:home", rich.DefaultIcons.Back.ID),
		)
	return sb.String(), kb
}

func (e *Engine) buildLotsView() (string, *rich.Keyboard) {
	snap := e.robuxSvc.Store.Snapshot()
	var sb strings.Builder
	sb.WriteString("<b>Лоты robzi.store → R$ и прибыль</b>\n\n")
	sb.WriteString("Если название оплаченного лота содержит фразу ниже, бот выдаёт указанное количество Robux и записывает прибыль в отчёт:\n\n")

	kb := rich.NewKeyboard()
	for i, r := range snap.LotRules {
		if r.ProfitRUB > 0 {
			sb.WriteString(fmt.Sprintf("%d. <code>%s</code> → <b>%d R$</b> (+%.0f ₽)\n", i+1, html.EscapeString(r.Contains), r.Robux, r.ProfitRUB))
		} else {
			sb.WriteString(fmt.Sprintf("%d. <code>%s</code> → <b>%d R$</b>\n", i+1, html.EscapeString(r.Contains), r.Robux))
		}
		if i < 6 {
			kb.Row(rich.NeutralCallback(fmt.Sprintf("Удалить «%s»", r.Contains), fmt.Sprintf("adm:lot_del:%d", i), 0))
		}
	}
	kb.Row(
		rich.PrimaryCallback("+ Добавить / изменить", "adm:lot_add", 0),
		rich.NeutralCallback("Витрина robzi", "adm:goods", 0),
	).Row(
		rich.NeutralCallback("Назад", "adm:home", rich.DefaultIcons.Back.ID),
	)
	return sb.String(), kb
}

func (e *Engine) buildStorefrontView(ctx context.Context) (string, *rich.Keyboard) {
	if !e.robuxSvc.Robzi.HasCookies() {
		kb := rich.NewKeyboard().
			Row(rich.PrimaryCallback("Добавить Cookies", "adm:cookies", 0)).
			Row(rich.NeutralCallback("Назад", "adm:home", rich.DefaultIcons.Back.ID))
		return "<b>Витрина robzi.store</b>\n\nСначала подключите cookies robzi.store.", kb
	}
	gCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	rawGoods, err := e.robuxSvc.Robzi.ListMyGoods(gCtx, 30)
	cancel()
	if err != nil {
		kb := rich.NewKeyboard().Row(rich.NeutralCallback("Назад", "adm:lots", rich.DefaultIcons.Back.ID))
		return fmt.Sprintf("<b>Витрина robzi.store</b>\n\nОшибка загрузки: <code>%s</code>", html.EscapeString(err.Error())), kb
	}
	e.robuxSvc.Store.SyncActiveGoodsPremium(rawGoods)

	// Prioritize Roblox lots first so Robux listings are always at the top.
	goods := make([]robux.SellerGood, 0, len(rawGoods))
	for _, g := range rawGoods {
		if g.AppSlug == "roblox" {
			goods = append(goods, g)
		}
	}
	for _, g := range rawGoods {
		if g.AppSlug != "roblox" && len(goods) < 10 {
			goods = append(goods, g)
		}
	}

	e.mu.Lock()
	e.lastRobziGoods = goods
	e.mu.Unlock()

	snap := e.robuxSvc.Store.Snapshot()
	var sb strings.Builder
	sb.WriteString("<b>Витрина robzi.store · тариф перевыставления по лотам</b>\n\n")
	sb.WriteString(fmt.Sprintf("Общий режим: <b>%s</b>\nНажми на лот ниже, чтобы задать свой тариф (Премиум / Бесплатно / Выкл):\n\n", formatRelistMode(snap.AutoRelistMode)))
	kb := rich.NewKeyboard()

	shownToggle := 0
	shownRelist := 0
	for i, g := range goods {
		if i >= 10 {
			break
		}
		st := g.Status
		if st == "active" {
			if g.IsPremium {
				st = "активен · 🚀"
			} else {
				st = "активен"
			}
		} else if st == "purchased" {
			st = "продан"
		}
		wasPrem := g.IsPremium || snap.KnownPremiumSlugs[g.Slug]
		eff := e.robuxSvc.Store.ResolveEffectiveRelistMode(g.Slug, wasPrem)
		override := snap.LotRelistModes[g.Slug]
		effLabel := "выкл"
		switch eff {
		case "premium":
			effLabel = "ПРЕМИУМ"
		case "free":
			effLabel = "бесплатно"
		}
		tag := effLabel
		if override == "" {
			tag = effLabel + " (авто)"
		}
		sb.WriteString(fmt.Sprintf("%d. <b>%s ₽</b> [%s] → <b>%s</b>\n   %s\n",
			i+1, html.EscapeString(strings.TrimSuffix(g.Price, ".00")), st, tag, html.EscapeString(shortText(g.Title, 44)),
		))

		if g.AppSlug == "roblox" && g.Slug != "" && shownToggle < 8 {
			btnText := fmt.Sprintf("#%d (%s₽): %s", i+1, strings.TrimSuffix(g.Price, ".00"), tag)
			kb.Row(rich.NeutralCallback(btnText, fmt.Sprintf("adm:lotmode:%d", i), 0))
			shownToggle++
		}
		if g.Status == "purchased" && g.Slug != "" && shownRelist < 2 {
			kb.Row(
				rich.NeutralCallback(fmt.Sprintf("#%d Выставить бесплатно", i+1), fmt.Sprintf("adm:relist:free:%d", i), 0),
				rich.PrimaryCallback(fmt.Sprintf("#%d Выставить премиум", i+1), fmt.Sprintf("adm:relist:prem:%d", i), 0),
			)
			shownRelist++
		}
	}

	kb.Row(
		rich.NeutralCallback("Обновить", "adm:goods", rich.DefaultIcons.Refresh.ID),
		rich.NeutralCallback("Настройки", "adm:settings", 0),
		rich.NeutralCallback("Назад", "adm:home", rich.DefaultIcons.Back.ID),
	)
	return sb.String(), kb
}

func formatRelistMode(mode string) string {
	switch mode {
	case "auto":
		return "По лоту (авто)"
	case "free":
		return "Все бесплатно"
	case "premium":
		return "Все премиум"
	default:
		return "Выкл"
	}
}

func (e *Engine) buildSettingsView() (string, *rich.Keyboard) {
	snap := e.robuxSvc.Store.Snapshot()
	dryText := "DRY-RUN (безопасный тест, без списания)"
	dryBtn := rich.DangerCallback("Переключить в LIVE", "adm:toggle_dry", rich.DefaultIcons.Terminal.ID)
	if !snap.DryRun {
		dryText = "LIVE (боевые покупки!)"
		dryBtn = rich.RecommendedCallback("Включить DRY-RUN", "adm:toggle_dry", rich.DefaultIcons.Shield.ID)
	}

	confText := "ВЫКЛ (подтверждаешь вручную)"
	confBtn := "Включить автоподтверждение"
	if snap.AutoConfirmSeller {
		confText = "ВКЛ (бот сам жмёт confirm_seller)"
		confBtn = "Выключить автоподтверждение"
	}

	relistText := formatRelistMode(snap.AutoRelistMode)

	finalPreview := "выкл"
	if fm := e.robuxSvc.Store.FinalMessageText(); fm != "" {
		finalPreview = "«" + html.EscapeString(shortText(fm, 52)) + "»"
	}

	body := fmt.Sprintf(
		"%s <b>Настройки автовыдачи</b>\n\n"+
			"• Режим rbxgate: <b>%s</b>\n"+
			"• Автоподтверждение на robzi.store: <b>%s</b>\n"+
			"• Автоперевыставление лота: <b>%s</b>\n"+
			"• Авторасчёт прибыли: <b>%.1f ₽/$</b> · скидка <b>−%.1f%%</b> (+премиум авто)\n"+
			"• Финальный текст (после подтверждения): %s\n"+
			"• Интервал опроса: <b>%s</b>\n\n"+
			"<i>В режиме DRY-RUN платное премиум-перевыставление блокируется. При частичной выдаче автоподтверждение всегда выключено.</i>",
		rich.DefaultIcons.Settings.HTML(),
		dryText,
		confText,
		relistText,
		snap.USDRateRUB,
		snap.GiftDiscountPct,
		finalPreview,
		e.cfg.RobuxPollInterval,
	)

	kb := rich.NewKeyboard().
		Row(dryBtn).
		Row(
			rich.NeutralCallback("Перевыставление: "+relistText, "adm:cycle_relist", 0),
			rich.NeutralCallback("Тарифы по лотам", "adm:goods", 0),
		).
		Row(
			rich.NeutralCallback(fmt.Sprintf("Курс: %.0f₽ · −%.1f%%", snap.USDRateRUB, snap.GiftDiscountPct), "adm:set_pricing", 0),
			rich.NeutralCallback("Финальный текст", "adm:set_final_msg", 0),
		).
		Row(
			rich.NeutralCallback(confBtn, "adm:toggle_confirm", 0),
			rich.NeutralCallback("Назад", "adm:home", rich.DefaultIcons.Back.ID),
		)
	return body, kb
}

func (e *Engine) editOrSendHTML(ctx context.Context, chatID int64, msgID int32, htmlText string, kb *rich.Keyboard) error {
	if msgID != 0 {
		if err := e.EditHTML(ctx, chatID, msgID, htmlText, kb); err == nil {
			return nil
		}
	}
	return e.SendHTML(ctx, chatID, htmlText, kb)
}

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	return shortText(err.Error(), 120)
}

func shortText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}
