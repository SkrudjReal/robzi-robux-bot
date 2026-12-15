package robux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const robziBaseURL = "https://robzi.store"

var (
	ErrSessionExpired = errors.New("robzi: session expired or unauthorized")
	ErrNoCookies      = errors.New("robzi: cookies not configured")
)

type SellerOrder struct {
	OrderID         string
	Status          string
	ChatID          string
	GoodID          string
	GoodSlug        string
	GoodTitle       string
	BuyerID         string
	PriceRUB        float64 // net payout after robzi commission
	ListingPriceRUB float64 // public listing price (determines premium tariff tier)
}

type PremiumPriceTier struct {
	Min        float64
	Max        float64
	BuyPrice   float64
	BoostPrice float64
}

func DefaultPremiumPriceTiers() []PremiumPriceTier {
	return []PremiumPriceTier{
		{Min: 0, Max: 500, BuyPrice: 19, BoostPrice: 9},
		{Min: 500, Max: 1000, BuyPrice: 25, BoostPrice: 13},
		{Min: 1000, Max: 2500, BuyPrice: 37, BoostPrice: 19},
		{Min: 2500, Max: 5000, BuyPrice: 49, BoostPrice: 25},
		{Min: 5000, Max: 10000, BuyPrice: 75, BoostPrice: 37},
		{Min: 10000, Max: 1000000, BuyPrice: 99, BoostPrice: 49},
	}
}

// EstimatePremiumBuyPrice returns the robzi.store premium placement price in RUB for a listing price.
func EstimatePremiumBuyPrice(listingPriceRUB float64, tiers []PremiumPriceTier) float64 {
	if len(tiers) == 0 {
		tiers = DefaultPremiumPriceTiers()
	}
	if listingPriceRUB < 0 {
		listingPriceRUB = 0
	}
	for _, t := range tiers {
		if listingPriceRUB >= t.Min && listingPriceRUB <= t.Max {
			return t.BuyPrice
		}
	}
	return tiers[len(tiers)-1].BuyPrice
}

type SellerGood struct {
	ID        string
	Slug      string
	Title     string
	Status    string
	Price     string
	IsPremium bool
	AppSlug   string
}

type SellerProfile struct {
	ID       string
	Username string
	Email    string
}

type RobziClient struct {
	baseURL     string
	cookiesPath string
	userAgent   string
	httpClient  *http.Client

	mu             sync.RWMutex
	cookies        map[string]string
	premiumTiers   []PremiumPriceTier
	premiumFetched time.Time
}

func NewRobziClient(cookiesPath, userAgent, proxyURL string) *RobziClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxyURL != "" {
		if u, err := url.Parse(proxyURL); err == nil {
			transport.Proxy = http.ProxyURL(u)
		}
	}
	c := &RobziClient{
		baseURL:     robziBaseURL,
		cookiesPath: cookiesPath,
		userAgent:   userAgent,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   20 * time.Second,
		},
		cookies: make(map[string]string),
	}
	if cookiesPath != "" {
		if data, err := os.ReadFile(cookiesPath); err == nil {
			if parsed, perr := ParseCookies(string(data)); perr == nil && len(parsed) > 0 {
				c.cookies = parsed
			}
		}
	}
	return c
}

// ParseCookies supports:
// 1. Cookie-Editor JSON array: [{"name":"access_token","value":"..."}]
// 2. JSON object: {"access_token":"...","refresh_token":"..."}
// 3. Raw Cookie header or multiline key=value pairs:
//    access_token=eyJ...
//    refresh_token=eyJ...
//    __ddg1_=...
func ParseCookies(raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, ErrNoCookies
	}
	out := make(map[string]string)

	if strings.HasPrefix(trimmed, "[") {
		var list []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("parse cookie json array: %w", err)
		}
		for _, item := range list {
			name := strings.TrimSpace(item.Name)
			if name != "" {
				out[name] = strings.TrimSpace(item.Value)
			}
		}
		return out, nil
	}

	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			return nil, fmt.Errorf("parse cookie json object: %w", err)
		}
		for k, v := range obj {
			if s, ok := v.(string); ok && strings.TrimSpace(k) != "" {
				out[strings.TrimSpace(k)] = strings.TrimSpace(s)
			}
		}
		return out, nil
	}

	// Multiline or semicolon-separated header format.
	trimmed = strings.TrimPrefix(trimmed, "Cookie:")
	trimmed = strings.TrimPrefix(trimmed, "cookie:")
	replacer := strings.NewReplacer("\r\n", "\n", ";", "\n")
	for _, line := range strings.Split(replacer.Replace(trimmed), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no valid cookie pairs found")
	}
	return out, nil
}

func (c *RobziClient) HasCookies() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cookies["access_token"] != "" || c.cookies["refresh_token"] != ""
}

func (c *RobziClient) CookieNames() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	names := make([]string, 0, len(c.cookies))
	for k := range c.cookies {
		names = append(names, k)
	}
	return names
}

func (c *RobziClient) SetCookies(parsed map[string]string) error {
	c.mu.Lock()
	for k, v := range parsed {
		c.cookies[k] = v
	}
	snapshot := make(map[string]string, len(c.cookies))
	for k, v := range c.cookies {
		snapshot[k] = v
	}
	c.mu.Unlock()
	return c.persistCookies(snapshot)
}

func (c *RobziClient) persistCookies(snapshot map[string]string) error {
	if c.cookiesPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.cookiesPath), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.cookiesPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.cookiesPath)
}

func (c *RobziClient) buildCookieHeader() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	parts := make([]string, 0, len(c.cookies))
	for k, v := range c.cookies {
		if k != "" && v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, "; ")
}

func (c *RobziClient) absorbSetCookies(resp *http.Response) {
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		return
	}
	changed := false
	c.mu.Lock()
	for _, ck := range cookies {
		if ck.Name != "" && ck.Value != "" {
			if c.cookies[ck.Name] != ck.Value {
				c.cookies[ck.Name] = ck.Value
				changed = true
			}
		}
	}
	var snapshot map[string]string
	if changed {
		snapshot = make(map[string]string, len(c.cookies))
		for k, v := range c.cookies {
			snapshot[k] = v
		}
	}
	c.mu.Unlock()
	if changed {
		_ = c.persistCookies(snapshot)
	}
}

func (c *RobziClient) doJSON(ctx context.Context, method, path string, body any, retryOn401 bool) ([]byte, error) {
	if !c.HasCookies() && path != "/api/v1/top_apps" && path != "/api/v1/settings" {
		return nil, ErrNoCookies
	}

	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}

	exec := func() (*http.Response, []byte, error) {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Origin", c.baseURL)
		req.Header.Set("Referer", c.baseURL+"/")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if hdr := c.buildCookieHeader(); hdr != "" {
			req.Header.Set("Cookie", hdr)
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		c.absorbSetCookies(resp)
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp, raw, nil
	}

	resp, raw, err := exec()
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized && retryOn401 {
		if ok := c.RefreshAuth(ctx); ok {
			resp, raw, err = exec()
			if err != nil {
				return nil, err
			}
		}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w (%d): %s", ErrSessionExpired, resp.StatusCode, truncate(string(raw), 200))
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("robzi %s %s -> %d: %s", method, path, resp.StatusCode, truncate(string(raw), 240))
	}
	return raw, nil
}

func (c *RobziClient) RefreshAuth(ctx context.Context) bool {
	c.mu.RLock()
	hasRefresh := c.cookies["refresh_token"] != ""
	c.mu.RUnlock()
	if !hasRefresh {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/auth/refresh", bytes.NewReader([]byte("{}")))
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", c.baseURL)
	req.Header.Set("Referer", c.baseURL+"/")
	req.Header.Set("Cookie", c.buildCookieHeader())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	c.absorbSetCookies(resp)
	return resp.StatusCode == http.StatusOK
}

func (c *RobziClient) GetMe(ctx context.Context) (SellerProfile, error) {
	raw, err := c.doJSON(ctx, http.MethodGet, "/api/v1/users/me", nil, true)
	if err != nil {
		return SellerProfile{}, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return SellerProfile{}, err
	}
	return SellerProfile{
		ID:       firstString(m, "id", "uuid"),
		Username: firstString(m, "username", "name", "nickname", "login"),
		Email:    firstString(m, "email"),
	}, nil
}

func (c *RobziClient) ListSellerOrders(ctx context.Context, limit int) ([]SellerOrder, error) {
	if limit <= 0 {
		limit = 16
	}
	raw, err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v1/users/me/orders/seller?limit=%d", limit), nil, true)
	if err != nil {
		return nil, err
	}
	items := extractMapSlice(raw)
	out := make([]SellerOrder, 0, len(items))
	for _, it := range items {
		out = append(out, parseSellerOrderMap(it))
	}
	return out, nil
}

func (c *RobziClient) GetOrder(ctx context.Context, orderID string) (SellerOrder, error) {
	raw, err := c.doJSON(ctx, http.MethodGet, "/api/v1/orders/"+url.PathEscape(orderID), nil, true)
	if err != nil {
		return SellerOrder{}, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return SellerOrder{}, err
	}
	return parseSellerOrderMap(m), nil
}

func (c *RobziClient) GetUserChatID(ctx context.Context, userID string) (string, error) {
	raw, err := c.doJSON(ctx, http.MethodGet, "/api/v1/users/"+url.PathEscape(userID)+"/chat", nil, true)
	if err != nil {
		return "", err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	return firstString(m, "id", "uuid"), nil
}

func (c *RobziClient) SendMessage(ctx context.Context, chatID, text string) error {
	trimmed := strings.TrimSpace(text)
	if len([]rune(trimmed)) > 2048 {
		trimmed = string([]rune(trimmed)[:2048])
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/chats/"+url.PathEscape(chatID)+"/messages", map[string]string{
		"text": trimmed,
	}, true)
	return err
}

func (c *RobziClient) ConfirmSeller(ctx context.Context, orderID string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/orders/"+url.PathEscape(orderID)+"/confirm_seller", nil, true)
	return err
}

func (c *RobziClient) ListMyGoods(ctx context.Context, limit int) ([]SellerGood, error) {
	if limit <= 0 {
		limit = 20
	}
	raw, err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v1/users/me/goods?limit=%d", limit), nil, true)
	if err != nil {
		return nil, err
	}
	items := extractMapSlice(raw)
	out := make([]SellerGood, 0, len(items))
	for _, it := range items {
		app, _ := it["app"].(map[string]any)
		isPrem, _ := it["is_premium"].(bool)
		out = append(out, SellerGood{
			ID:        firstString(it, "id", "uuid"),
			Slug:      firstString(it, "slug"),
			Title:     firstString(it, "title", "name"),
			Status:    strings.ToLower(firstString(it, "status")),
			Price:     firstString(it, "price"),
			IsPremium: isPrem,
			AppSlug:   strings.ToLower(firstString(app, "slug")),
		})
	}
	return out, nil
}

// GetGood fetches a single good by slug (used to check whether the sold lot was premium).
func (c *RobziClient) GetGood(ctx context.Context, slug string) (SellerGood, error) {
	if strings.TrimSpace(slug) == "" {
		return SellerGood{}, errors.New("robzi: empty good slug")
	}
	raw, err := c.doJSON(ctx, http.MethodGet, "/api/v1/goods/"+url.PathEscape(slug), nil, true)
	if err != nil {
		return SellerGood{}, err
	}
	var it map[string]any
	if err := json.Unmarshal(raw, &it); err != nil {
		return SellerGood{}, err
	}
	app, _ := it["app"].(map[string]any)
	isPrem, _ := it["is_premium"].(bool)
	return SellerGood{
		ID:        firstString(it, "id", "uuid"),
		Slug:      firstString(it, "slug"),
		Title:     firstString(it, "title", "name"),
		Status:    strings.ToLower(firstString(it, "status")),
		Price:     firstString(it, "price"),
		IsPremium: isPrem,
		AppSlug:   strings.ToLower(firstString(app, "slug")),
	}, nil
}

// GetPremiumBuyPrice resolves the current premium placement price in RUB from /api/v1/settings
// (cached for 30 minutes, with fallback to DefaultPremiumPriceTiers).
func (c *RobziClient) GetPremiumBuyPrice(ctx context.Context, listingPriceRUB float64) float64 {
	c.mu.RLock()
	tiers := c.premiumTiers
	fresh := len(tiers) > 0 && time.Since(c.premiumFetched) < 30*time.Minute
	c.mu.RUnlock()

	if !fresh {
		if fetched, err := c.fetchPremiumTiers(ctx); err == nil && len(fetched) > 0 {
			c.mu.Lock()
			c.premiumTiers = fetched
			c.premiumFetched = time.Now()
			c.mu.Unlock()
			tiers = fetched
		}
	}
	return EstimatePremiumBuyPrice(listingPriceRUB, tiers)
}

func (c *RobziClient) fetchPremiumTiers(ctx context.Context) ([]PremiumPriceTier, error) {
	raw, err := c.doJSON(ctx, http.MethodGet, "/api/v1/settings", nil, false)
	if err != nil {
		return nil, err
	}
	var payload struct {
		PremiumGoodPrices []map[string]any `json:"premium_good_prices"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	out := make([]PremiumPriceTier, 0, len(payload.PremiumGoodPrices))
	for _, it := range payload.PremiumGoodPrices {
		bp := parseFloatField(it, "buy_price")
		if bp <= 0 {
			continue
		}
		out = append(out, PremiumPriceTier{
			Min:        parseFloatFieldAllowZero(it, "min"),
			Max:        parseFloatFieldAllowZero(it, "max"),
			BuyPrice:   bp,
			BoostPrice: parseFloatFieldAllowZero(it, "boost_price"),
		})
	}
	return out, nil
}

// RenewGood relists a purchased/inactive good on robzi.store (free or premium).
func (c *RobziClient) RenewGood(ctx context.Context, slug string, isPremium bool) error {
	if strings.TrimSpace(slug) == "" {
		return errors.New("robzi: empty good slug for renew")
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/goods/"+url.PathEscape(slug)+"/renew", map[string]bool{
		"is_premium": isPremium,
	}, true)
	return err
}

func parseSellerOrderMap(m map[string]any) SellerOrder {
	good, _ := m["good"].(map[string]any)
	buyer, _ := m["buyer"].(map[string]any)
	chat, _ := m["chat"].(map[string]any)

	return SellerOrder{
		OrderID:         firstString(m, "id", "uuid"),
		Status:          strings.ToLower(firstString(m, "status")),
		ChatID:          coalesce(firstString(m, "chat_id", "chat_uuid"), firstString(chat, "id", "uuid")),
		GoodID:          coalesce(firstString(m, "good_id"), firstString(good, "id", "uuid")),
		GoodSlug:        coalesce(firstString(m, "good_slug"), firstString(good, "slug")),
		GoodTitle:       coalesce(firstString(m, "good_title", "title"), firstString(good, "title", "name")),
		BuyerID:         coalesce(firstString(m, "buyer_id"), firstString(buyer, "id", "uuid")),
		PriceRUB:        parseFloatField(m, "price_after_commission", "price"),
		ListingPriceRUB: parseFloatField(m, "price", "price_after_commission"),
	}
}

func parseFloatFieldAllowZero(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return t
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f
		}
	}
	return 0
}

func parseFloatField(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			if t > 0 {
				return t
			}
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil && f > 0 {
				return f
			}
		}
	}
	return 0
}

func extractMapSlice(raw []byte) []map[string]any {
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	for _, key := range []string{"items", "data", "orders", "messages", "chats"} {
		if list, ok := obj[key].([]any); ok {
			out := make([]map[string]any, 0, len(list))
			for _, elem := range list {
				if m, ok := elem.(map[string]any); ok {
					out = append(out, m)
				}
			}
			return out
		}
	}
	return nil
}

func firstString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func coalesce(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}
