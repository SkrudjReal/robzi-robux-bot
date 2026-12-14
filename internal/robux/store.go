package robux

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type LotRule struct {
	Contains  string  `json:"contains"`
	Robux     int     `json:"robux"`
	ProfitRUB float64 `json:"profit_rub,omitempty"`
}

type Delivery struct {
	RobziOrderID    string  `json:"robzi_order_id"`
	ChatID          string  `json:"chat_id"`
	BuyerID         string  `json:"buyer_id"`
	GoodSlug        string  `json:"good_slug,omitempty"`
	LotTitle        string  `json:"lot_title"`
	RobuxAmount     int     `json:"robux_amount"`
	PriceRUB         float64 `json:"price_rub,omitempty"`
	ListingPriceRUB  float64 `json:"listing_price_rub,omitempty"`
	PremiumCostRUB   float64 `json:"premium_cost_rub,omitempty"`
	CostRUB          float64 `json:"cost_rub,omitempty"`
	ProfitRUB        float64 `json:"profit_rub,omitempty"`
	ProviderOrderID  string  `json:"provider_order_id"`
	LoginURL         string  `json:"login_url"`
	Status           string  `json:"status"` // new | awaiting_buyer | processing | completed | partial_manual | failed | cancelled | skipped
	DeliveredRobux   *int    `json:"delivered_robux,omitempty"`
	LastError        string  `json:"last_error,omitempty"`
	SellerConfirmed  bool    `json:"seller_confirmed"`
	BuyerConfirmed   bool    `json:"buyer_confirmed,omitempty"`
	FinalMessageSent bool    `json:"final_message_sent,omitempty"`
	Relisted         bool    `json:"relisted,omitempty"`
	RelistError      string  `json:"relist_error,omitempty"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
	CompletedAt     int64   `json:"completed_at,omitempty"`
}

const (
	RelistOff     = "off"
	RelistAuto    = "auto" // preserve each lot's own tariff (premium -> premium, free -> free)
	RelistFree    = "free"
	RelistPremium = "premium"

	defaultUSDRateRUB      = 85.0
	defaultGiftDiscountPct = 14.5
	defaultRbxgateFeeUSD   = 0.06
	defaultFinalMessage    = "Оставьте пожалуйста отзыв, это очень поможет мне"
)

type StateData struct {
	OwnerID              int64                `json:"owner_id"`
	AutoDeliveryEnabled  bool                 `json:"auto_delivery_enabled"`
	DryRun               bool                 `json:"dry_run"`
	AutoConfirmSeller    bool                 `json:"auto_confirm_seller"`
	AutoRelistMode       string               `json:"auto_relist_mode,omitempty"` // off | auto | free | premium
	LotRelistModes       map[string]string    `json:"lot_relist_modes,omitempty"` // slug -> free | premium | off
	KnownPremiumSlugs    map[string]bool      `json:"known_premium_slugs,omitempty"`
	USDRateRUB           float64              `json:"usd_rate_rub,omitempty"`
	GiftDiscountPct      float64              `json:"gift_discount_pct,omitempty"`
	FinalMessage         string               `json:"final_message,omitempty"`
	FinalMessageDisabled bool                 `json:"final_message_disabled,omitempty"`
	LotRules             []LotRule            `json:"lot_rules"`
	Deliveries           map[string]*Delivery `json:"deliveries"`
}

type Store struct {
	path string
	mu   sync.RWMutex
	data StateData
}

func defaultLotRules() []LotRule {
	return []LotRule{
		{Contains: "80 robux", Robux: 80},
		{Contains: "80 робуксов", Robux: 80},
		{Contains: "160 robux", Robux: 160},
		{Contains: "160 робуксов", Robux: 160},
		{Contains: "240 robux", Robux: 240},
		{Contains: "400 robux", Robux: 400},
		{Contains: "500 robux", Robux: 500},
		{Contains: "1000 robux", Robux: 1000},
	}
}

func OpenStore(path string, defaultDryRun, defaultAutoConfirm bool) (*Store, error) {
	s := &Store{
		path: path,
		data: StateData{
			DryRun:            defaultDryRun,
			AutoConfirmSeller: defaultAutoConfirm,
			AutoRelistMode:    RelistOff,
			LotRelistModes:    make(map[string]string),
			KnownPremiumSlugs: make(map[string]bool),
			USDRateRUB:        defaultUSDRateRUB,
			GiftDiscountPct:   defaultGiftDiscountPct,
			FinalMessage:      defaultFinalMessage,
			LotRules:          defaultLotRules(),
			Deliveries:        make(map[string]*Delivery),
		},
	}
	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &s.data); err != nil {
			return nil, err
		}
		if s.data.Deliveries == nil {
			s.data.Deliveries = make(map[string]*Delivery)
		}
		if s.data.LotRelistModes == nil {
			s.data.LotRelistModes = make(map[string]string)
		}
		if s.data.KnownPremiumSlugs == nil {
			s.data.KnownPremiumSlugs = make(map[string]bool)
		}
		if len(s.data.LotRules) == 0 {
			s.data.LotRules = defaultLotRules()
		}
		if s.data.AutoRelistMode == "" {
			s.data.AutoRelistMode = RelistOff
		}
		if s.data.USDRateRUB <= 0 {
			s.data.USDRateRUB = defaultUSDRateRUB
		}
		if s.data.GiftDiscountPct < 0 || s.data.GiftDiscountPct >= 90 {
			s.data.GiftDiscountPct = defaultGiftDiscountPct
		}
		if !s.data.FinalMessageDisabled && strings.TrimSpace(s.data.FinalMessage) == "" {
			s.data.FinalMessage = defaultFinalMessage
		}
	}
	return s, nil
}

func (s *Store) persistLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Snapshot() StateData {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.data
	cp.LotRules = append([]LotRule(nil), s.data.LotRules...)
	cp.LotRelistModes = make(map[string]string, len(s.data.LotRelistModes))
	for k, v := range s.data.LotRelistModes {
		cp.LotRelistModes[k] = v
	}
	cp.KnownPremiumSlugs = make(map[string]bool, len(s.data.KnownPremiumSlugs))
	for k, v := range s.data.KnownPremiumSlugs {
		cp.KnownPremiumSlugs[k] = v
	}
	cp.Deliveries = make(map[string]*Delivery, len(s.data.Deliveries))
	for k, v := range s.data.Deliveries {
		d := *v
		cp.Deliveries[k] = &d
	}
	return cp
}

func (s *Store) EnsureOwner(userID int64) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.OwnerID == 0 && userID != 0 {
		s.data.OwnerID = userID
		_ = s.persistLocked()
		return userID, true
	}
	return s.data.OwnerID, false
}

func (s *Store) OwnerID() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.OwnerID
}

func (s *Store) ToggleAutoDelivery() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.AutoDeliveryEnabled = !s.data.AutoDeliveryEnabled
	_ = s.persistLocked()
	return s.data.AutoDeliveryEnabled
}

func (s *Store) SetAutoDelivery(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.AutoDeliveryEnabled = enabled
	_ = s.persistLocked()
}

func (s *Store) ToggleDryRun() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.DryRun = !s.data.DryRun
	_ = s.persistLocked()
	return s.data.DryRun
}

func (s *Store) ToggleAutoConfirm() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.AutoConfirmSeller = !s.data.AutoConfirmSeller
	_ = s.persistLocked()
	return s.data.AutoConfirmSeller
}

// CycleAutoRelistMode cycles: off -> auto -> free -> premium -> off.
func (s *Store) CycleAutoRelistMode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.data.AutoRelistMode {
	case RelistAuto:
		s.data.AutoRelistMode = RelistFree
	case RelistFree:
		s.data.AutoRelistMode = RelistPremium
	case RelistPremium:
		s.data.AutoRelistMode = RelistOff
	default:
		s.data.AutoRelistMode = RelistAuto
	}
	_ = s.persistLocked()
	return s.data.AutoRelistMode
}

func (s *Store) SetAutoRelistMode(mode string) {
	switch mode {
	case RelistAuto, RelistFree, RelistPremium:
	default:
		mode = RelistOff
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.AutoRelistMode = mode
	_ = s.persistLocked()
}

// CycleLotRelistMode cycles a per-slug override: "" (default/auto) -> premium -> free -> off -> "".
func (s *Store) CycleLotRelistMode(slug string) string {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.LotRelistModes == nil {
		s.data.LotRelistModes = make(map[string]string)
	}
	cur := s.data.LotRelistModes[slug]
	var next string
	switch cur {
	case "":
		next = RelistPremium
	case RelistPremium:
		next = RelistFree
	case RelistFree:
		next = RelistOff
	default:
		next = ""
	}
	if next == "" {
		delete(s.data.LotRelistModes, slug)
	} else {
		s.data.LotRelistModes[slug] = next
	}
	_ = s.persistLocked()
	return next
}

func (s *Store) SetLotRelistMode(slug, mode string) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.LotRelistModes == nil {
		s.data.LotRelistModes = make(map[string]string)
	}
	switch mode {
	case RelistFree, RelistPremium, RelistOff:
		s.data.LotRelistModes[slug] = mode
	default:
		delete(s.data.LotRelistModes, slug)
	}
	_ = s.persistLocked()
}

// SyncActiveGoodsPremium records is_premium for currently ACTIVE goods (ignoring purchased
// goods, because robzi.store resets is_premium=false upon purchase).
func (s *Store) SyncActiveGoodsPremium(goods []SellerGood) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.KnownPremiumSlugs == nil {
		s.data.KnownPremiumSlugs = make(map[string]bool)
	}
	changed := false
	for _, g := range goods {
		if g.Slug == "" || g.Status != "active" {
			continue
		}
		if prev, ok := s.data.KnownPremiumSlugs[g.Slug]; !ok || prev != g.IsPremium {
			s.data.KnownPremiumSlugs[g.Slug] = g.IsPremium
			changed = true
		}
	}
	if changed {
		_ = s.persistLocked()
	}
}

// ResolveEffectiveRelistMode returns the effective tariff ("free", "premium", or "off")
// for a sold good slug, honoring per-slug overrides first, then global mode ("auto" preserves
// the lot's own premium status).
func (s *Store) ResolveEffectiveRelistMode(slug string, wasPremium bool) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if slug != "" {
		if override, ok := s.data.LotRelistModes[slug]; ok && override != "" {
			return override
		}
	}
	switch s.data.AutoRelistMode {
	case RelistAuto:
		if wasPremium {
			return RelistPremium
		}
		return RelistFree
	case RelistFree:
		return RelistFree
	case RelistPremium:
		return RelistPremium
	default:
		return RelistOff
	}
}

func (s *Store) WasKnownPremium(slug string) bool {
	if slug == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.KnownPremiumSlugs[slug]
}

func (s *Store) SetPricing(usdRateRUB, giftDiscountPct float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if usdRateRUB > 0 {
		s.data.USDRateRUB = usdRateRUB
	}
	if giftDiscountPct >= 0 && giftDiscountPct < 90 {
		s.data.GiftDiscountPct = giftDiscountPct
	}
	_ = s.persistLocked()
}

func (s *Store) FinalMessageText() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.data.FinalMessageDisabled {
		return ""
	}
	if strings.TrimSpace(s.data.FinalMessage) == "" {
		return defaultFinalMessage
	}
	return s.data.FinalMessage
}

// SetFinalMessage updates the post-buyer-confirmation chat text.
// Passing "-", "off", or "выкл" disables sending the message.
func (s *Store) SetFinalMessage(text string) (enabled bool, value string) {
	trimmed := strings.TrimSpace(text)
	lower := strings.ToLower(trimmed)
	s.mu.Lock()
	defer s.mu.Unlock()
	if trimmed == "" || trimmed == "-" || lower == "off" || lower == "выкл" || lower == "откл" || lower == "отключить" {
		s.data.FinalMessageDisabled = true
		_ = s.persistLocked()
		return false, ""
	}
	s.data.FinalMessage = trimmed
	s.data.FinalMessageDisabled = false
	_ = s.persistLocked()
	return true, trimmed
}

// EstimatePackUSD returns the official US Microsoft Store face-value cost in USD
// for a Robux amount assembled from {2000, 1000, 500, 80} packs (matching rbxgate /catalog).
func EstimatePackUSD(robux int) float64 {
	if robux <= 0 {
		return 0
	}
	packs := []struct {
		amt   int
		price float64
	}{
		{2000, 19.99},
		{1000, 9.99},
		{500, 4.99},
		{80, 0.99},
	}
	const inf = 1e9
	dp := make([]float64, robux+1)
	for i := 1; i <= robux; i++ {
		dp[i] = inf
		for _, p := range packs {
			if p.amt <= i && dp[i-p.amt]+p.price < dp[i] {
				dp[i] = dp[i-p.amt] + p.price
			}
		}
	}
	if dp[robux] >= inf/2 {
		return float64(robux) * (0.99 / 80.0)
	}
	return dp[robux]
}

// EstimateCostRUB computes seller cost in RUB = (packUSD * (1 - discount%) + feeUSD) * usdRateRUB.
func EstimateCostRUB(robux int, usdRateRUB, giftDiscountPct, feeUSD float64) float64 {
	if robux <= 0 || usdRateRUB <= 0 {
		return 0
	}
	packUSD := EstimatePackUSD(robux)
	effectiveUSD := packUSD*(1.0-giftDiscountPct/100.0) + feeUSD
	return effectiveUSD * usdRateRUB
}

func (s *Store) AddLotRule(contains string, robux int, profitRUB float64) {
	contains = strings.ToLower(strings.TrimSpace(contains))
	if contains == "" || robux <= 0 {
		return
	}
	if profitRUB < 0 {
		profitRUB = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.LotRules {
		if strings.ToLower(s.data.LotRules[i].Contains) == contains {
			s.data.LotRules[i].Robux = robux
			s.data.LotRules[i].ProfitRUB = profitRUB
			_ = s.persistLocked()
			return
		}
	}
	s.data.LotRules = append(s.data.LotRules, LotRule{Contains: contains, Robux: robux, ProfitRUB: profitRUB})
	_ = s.persistLocked()
}

func (s *Store) DeleteLotRule(index int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(s.data.LotRules) {
		return false
	}
	s.data.LotRules = append(s.data.LotRules[:index], s.data.LotRules[index+1:]...)
	_ = s.persistLocked()
	return true
}

func (s *Store) ResolveLotRule(title string) (LotRule, bool) {
	if strings.TrimSpace(title) == "" {
		return LotRule{}, false
	}
	s.mu.RLock()
	rules := append([]LotRule(nil), s.data.LotRules...)
	s.mu.RUnlock()

	sort.Slice(rules, func(i, j int) bool {
		return len(rules[i].Contains) > len(rules[j].Contains)
	})
	lower := strings.ToLower(title)
	for _, r := range rules {
		needle := strings.ToLower(r.Contains)
		if needle != "" && containsBoundarySafe(lower, needle) {
			return r, true
		}
	}
	return LotRule{}, false
}

// containsBoundarySafe matches needle in haystack, preventing numeric prefix collisions
// like "80 robux" matching inside "580 robux".
func containsBoundarySafe(haystack, needle string) bool {
	startsDigit := len(needle) > 0 && needle[0] >= '0' && needle[0] <= '9'
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		abs := offset + idx
		if !startsDigit || abs == 0 || haystack[abs-1] < '0' || haystack[abs-1] > '9' {
			return true
		}
		offset = abs + 1
	}
}

func (s *Store) ResolveRobux(title string) (int, bool) {
	r, ok := s.ResolveLotRule(title)
	return r.Robux, ok
}

// ClaimOrder atomically inserts a new robzi order. Returns false if already claimed.
func (s *Store) ClaimOrder(d Delivery) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.data.Deliveries[d.RobziOrderID]; exists {
		return false
	}
	now := time.Now().Unix()
	d.CreatedAt = now
	d.UpdatedAt = now
	cp := d
	s.data.Deliveries[d.RobziOrderID] = &cp
	_ = s.persistLocked()
	return true
}

func (s *Store) GetDelivery(orderID string) (Delivery, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.data.Deliveries[orderID]
	if !ok {
		return Delivery{}, false
	}
	return *d, true
}

func (s *Store) UpdateDelivery(orderID string, mutate func(d *Delivery)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.data.Deliveries[orderID]
	if !ok {
		return
	}
	mutate(d)
	d.UpdatedAt = time.Now().Unix()
	_ = s.persistLocked()
}

func (s *Store) ListDeliveries(limit int) []Delivery {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := make([]Delivery, 0, len(s.data.Deliveries))
	for _, d := range s.data.Deliveries {
		list = append(list, *d)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt > list[j].CreatedAt
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list
}

func (s *Store) ActiveDeliveries() []Delivery {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Delivery
	for _, d := range s.data.Deliveries {
		if d.Status == "awaiting_buyer" || d.Status == "processing" {
			out = append(out, *d)
		}
	}
	return out
}

type StatsSummary struct {
	Total     int
	Active    int
	Completed int
	Manual    int
	Failed    int
}

func (s *Store) Stats() StatsSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var st StatsSummary
	for _, d := range s.data.Deliveries {
		if d.Status == "skipped" {
			continue
		}
		st.Total++
		switch d.Status {
		case "awaiting_buyer", "processing", "new":
			st.Active++
		case "completed":
			st.Completed++
		case "partial_manual":
			st.Manual++
		case "failed", "cancelled":
			st.Failed++
		}
	}
	return st
}

type LotBreakdown struct {
	Robux     int
	Count     int
	ProfitRUB float64
	PriceRUB  float64
}

type SalesReport struct {
	CompletedCount   int
	TotalRobux       int
	TotalRevenue     float64
	TotalCost        float64
	TotalPremiumCost float64
	TotalProfit      float64
	USDRateRUB       float64
	GiftDiscountPct  float64
	ByRobux          []LotBreakdown
	Recent           []Delivery
}

// Report aggregates completed deliveries with timestamp >= sinceUnix (0 = all time).
func (s *Store) Report(sinceUnix int64, recentLimit int) SalesReport {
	s.mu.RLock()
	defer s.mu.RUnlock()

	usdRate := s.data.USDRateRUB
	if usdRate <= 0 {
		usdRate = defaultUSDRateRUB
	}
	discPct := s.data.GiftDiscountPct

	byAmt := make(map[int]*LotBreakdown)
	var completed []Delivery

	for _, d := range s.data.Deliveries {
		if d.Status != "completed" {
			continue
		}
		ts := d.CompletedAt
		if ts == 0 {
			ts = d.UpdatedAt
		}
		if sinceUnix > 0 && ts < sinceUnix {
			continue
		}
		cp := *d
		amt := cp.RobuxAmount
		if cp.DeliveredRobux != nil && *cp.DeliveredRobux > 0 {
			amt = *cp.DeliveredRobux
		}
		if cp.CostRUB <= 0 {
			cp.CostRUB = EstimateCostRUB(amt, usdRate, discPct, defaultRbxgateFeeUSD) + cp.PremiumCostRUB
		}
		if cp.ProfitRUB == 0 && cp.PriceRUB > 0 {
			cp.ProfitRUB = cp.PriceRUB - cp.CostRUB
		}
		completed = append(completed, cp)
	}

	sort.Slice(completed, func(i, j int) bool {
		ti, tj := completed[i].CompletedAt, completed[j].CompletedAt
		if ti == 0 {
			ti = completed[i].UpdatedAt
		}
		if tj == 0 {
			tj = completed[j].UpdatedAt
		}
		return ti > tj
	})

	rep := SalesReport{
		USDRateRUB:      usdRate,
		GiftDiscountPct: discPct,
	}
	for _, d := range completed {
		amt := d.RobuxAmount
		if d.DeliveredRobux != nil && *d.DeliveredRobux > 0 {
			amt = *d.DeliveredRobux
		}
		rep.CompletedCount++
		rep.TotalRobux += amt
		rep.TotalRevenue += d.PriceRUB
		rep.TotalCost += d.CostRUB
		rep.TotalPremiumCost += d.PremiumCostRUB
		rep.TotalProfit += d.ProfitRUB

		row, ok := byAmt[d.RobuxAmount]
		if !ok {
			row = &LotBreakdown{Robux: d.RobuxAmount}
			byAmt[d.RobuxAmount] = row
		}
		row.Count++
		row.ProfitRUB += d.ProfitRUB
		row.PriceRUB += d.PriceRUB
	}

	rep.ByRobux = make([]LotBreakdown, 0, len(byAmt))
	for _, b := range byAmt {
		rep.ByRobux = append(rep.ByRobux, *b)
	}
	sort.Slice(rep.ByRobux, func(i, j int) bool {
		return rep.ByRobux[i].Robux < rep.ByRobux[j].Robux
	})

	if recentLimit > 0 && len(completed) > recentLimit {
		rep.Recent = completed[:recentLimit]
	} else {
		rep.Recent = completed
	}
	return rep
}
