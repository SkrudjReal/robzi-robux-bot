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
	"strings"
	"time"
)

const defaultRbxgateBaseURL = "https://rbxgate.com/api/v1"

type RbxgateBalance struct {
	BalanceUSD float64 `json:"balanceUsd"`
	Billing    bool    `json:"billing"`
	Tariff     struct {
		FeeUSD     float64 `json:"feeUsd"`
		FeePercent float64 `json:"feePercent"`
	} `json:"tariff"`
}

type RbxgateAccount struct {
	Email    string   `json:"email"`
	Balance  *float64 `json:"balance"`
	Currency string   `json:"currency"`
	Active   bool     `json:"active"`
	Paused   bool     `json:"paused"`
	Market   string   `json:"market"`
}

type RbxgateCatalogItem struct {
	Robux    int     `json:"robux"`
	PriceUSD float64 `json:"priceUsd"`
	Packs    int     `json:"packs"`
	Premium  bool    `json:"premium"`
}

type ProviderOrder struct {
	OrderID        string
	Status         string // awaiting_buyer | processing | completed | partial | failed | cancelled
	RawStatus      string
	LoginURL       string
	DeliveredRobux *int
	OrderedRobux   int
	FailureReason  string
}

type RbxgateClient struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

func NewRbxgateClient(apiKey, baseURL string) *RbxgateClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultRbxgateBaseURL
	}
	return &RbxgateClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     strings.TrimSpace(apiKey),
		httpClient: &http.Client{Timeout: 25 * time.Second},
	}
}

func (c *RbxgateClient) Configured() bool {
	return c.apiKey != ""
}

func (c *RbxgateClient) do(ctx context.Context, method, path string, body any, idemKey string) ([]byte, error) {
	if !c.Configured() {
		return nil, errors.New("rbxgate: API key is not configured")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("rbxgate %s %s -> %d: %s", method, path, resp.StatusCode, truncate(string(raw), 260))
	}
	return raw, nil
}

func (c *RbxgateClient) GetBalance(ctx context.Context) (RbxgateBalance, error) {
	raw, err := c.do(ctx, http.MethodGet, "/balance", nil, "")
	if err != nil {
		return RbxgateBalance{}, err
	}
	var out RbxgateBalance
	if err := json.Unmarshal(raw, &out); err != nil {
		return RbxgateBalance{}, err
	}
	return out, nil
}

func (c *RbxgateClient) GetAccounts(ctx context.Context) ([]RbxgateAccount, error) {
	raw, err := c.do(ctx, http.MethodGet, "/accounts", nil, "")
	if err != nil {
		return nil, err
	}
	var wrap struct {
		Accounts []RbxgateAccount `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, err
	}
	return wrap.Accounts, nil
}

func (c *RbxgateClient) GetCatalog(ctx context.Context) ([]RbxgateCatalogItem, error) {
	raw, err := c.do(ctx, http.MethodGet, "/catalog", nil, "")
	if err != nil {
		return nil, err
	}
	var out []RbxgateCatalogItem
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *RbxgateClient) AddAccount(ctx context.Context, email, password, wlid, market string) (map[string]any, error) {
	body := map[string]any{"email": strings.TrimSpace(email)}
	if strings.TrimSpace(wlid) != "" {
		body["wlid"] = strings.TrimSpace(wlid)
	} else {
		body["password"] = password
	}
	if strings.TrimSpace(market) != "" {
		body["market"] = strings.ToUpper(strings.TrimSpace(market))
	}
	raw, err := c.do(ctx, http.MethodPost, "/accounts", body, "")
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (c *RbxgateClient) CreateHostedOrder(ctx context.Context, idempotencyKey string, amount int, target string, dry bool) (ProviderOrder, error) {
	body := map[string]any{
		"amount": amount,
		"hosted": true,
	}
	if strings.TrimSpace(target) != "" {
		body["target"] = strings.TrimSpace(target)
	}
	if dry {
		body["dry"] = true
	}
	raw, err := c.do(ctx, http.MethodPost, "/orders", body, idempotencyKey)
	if err != nil {
		return ProviderOrder{}, err
	}
	return parseRbxgateOrder(raw, amount)
}

func (c *RbxgateClient) GetOrder(ctx context.Context, orderID string) (ProviderOrder, error) {
	raw, err := c.do(ctx, http.MethodGet, "/orders/"+url.PathEscape(orderID), nil, "")
	if err != nil {
		return ProviderOrder{}, err
	}
	return parseRbxgateOrder(raw, 0)
}

func parseRbxgateOrder(raw []byte, fallbackAmount int) (ProviderOrder, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ProviderOrder{}, err
	}
	rawStatus := strings.ToLower(firstString(m, "status"))
	ordered := fallbackAmount
	if v, ok := asInt(m["amount"]); ok && v > 0 {
		ordered = v
	}
	var delivered *int
	if v, ok := asInt(m["delivered"]); ok {
		delivered = &v
	}

	var norm string
	switch rawStatus {
	case "delivered", "completed", "done", "succeeded", "success":
		if delivered != nil && ordered > 0 && *delivered < ordered {
			norm = "partial"
		} else {
			norm = "completed"
		}
	case "partially_delivered", "partial", "partial_delivery":
		norm = "partial"
	case "failed", "error", "expired", "timeout", "rejected":
		norm = "failed"
	case "cancelled", "canceled":
		norm = "cancelled"
	case "processing", "buying", "purchasing", "queued", "granting", "logging_in", "in_progress":
		norm = "processing"
	default:
		norm = "awaiting_buyer"
	}

	return ProviderOrder{
		OrderID:        firstString(m, "id"),
		Status:         norm,
		RawStatus:      rawStatus,
		LoginURL:       firstString(m, "loginUrl", "login_url"),
		DeliveredRobux: delivered,
		OrderedRobux:   ordered,
		FailureReason:  firstString(m, "reason", "reasonCode", "error"),
	}, nil
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}
