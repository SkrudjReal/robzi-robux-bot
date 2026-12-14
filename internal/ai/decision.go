package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// DecisionProvider selects the fast calibrated judgment backend:
//   - "luna":   OpenAI /v1/decisions (gpt-6-luna)
//   - "jev":    Local Jev decision router (e.g. http://127.0.0.1:4319/v1/decisions)
//   - "gemini": Gemini Developer API structured calibrated decision
//   - "laya":   Local Laya System One (/v1/systemone)
//   - "off":    Disabled (fail-open)
type DecisionProvider string

const (
	DecisionOff    DecisionProvider = "off"
	DecisionLuna   DecisionProvider = "luna"
	DecisionJev    DecisionProvider = "jev"
	DecisionGemini DecisionProvider = "gemini"
	DecisionLaya   DecisionProvider = "laya"
)

type ChoiceOption struct {
	Value       string `json:"value"`
	Description string `json:"description"`
}

type ScoreLevel struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type Question struct {
	Type         string         `json:"type"` // "choice" | "predicate" | "score"
	Name         string         `json:"name"`
	Instructions string         `json:"instructions"`
	Choices      []ChoiceOption `json:"choices,omitempty"`
	Levels       []ScoreLevel   `json:"levels,omitempty"`
}

type Answer struct {
	Name        string  `json:"name"`
	Choice      string  `json:"choice,omitempty"`
	Probability float64 `json:"probability,omitempty"`
	Score       float64 `json:"score,omitempty"`
	Rationale   string  `json:"rationale,omitempty"`
}

type DecisionConfig struct {
	Provider       DecisionProvider
	LunaBaseURL    string // default https://api.openai.com
	LunaModel      string // default gpt-6-luna
	OpenAIAPIKey   string
	JevBaseURL     string // default http://127.0.0.1:4319
	JevAPIKey      string
	JevKillSwitch  string // optional path; if file exists, fail-open immediately
	LayaBaseURL    string // default http://127.0.0.1:8000
	LayaModel      string // default multilingual
	LayaAPIKey     string
	GeminiBaseURL  string // default https://generativelanguage.googleapis.com
	GeminiModel    string // default gemini-2.5-flash
	GeminiAPIKey   string
	Timeout        time.Duration
	CacheTTL       time.Duration
	MaxConcurrency int
}

type cachedDecision struct {
	answers map[string]Answer
	exp     time.Time
}

// DecisionClient provides fast, bounded, fail-open calibrated decisions across
// Luna, Jev, Gemini, and Laya with TTL caching and circuit-breaker cooldown.
type DecisionClient struct {
	cfg        DecisionConfig
	httpClient *http.Client
	slots      chan struct{}

	mu       sync.Mutex
	cache    map[string]cachedDecision
	cooldown time.Time
}

func NewDecisionClient(cfg DecisionConfig) *DecisionClient {
	if cfg.LunaBaseURL == "" {
		cfg.LunaBaseURL = "https://api.openai.com"
	}
	if cfg.LunaModel == "" {
		cfg.LunaModel = "gpt-6-luna"
	}
	if cfg.JevBaseURL == "" {
		cfg.JevBaseURL = "http://127.0.0.1:4319"
	}
	if cfg.LayaBaseURL == "" {
		cfg.LayaBaseURL = "http://127.0.0.1:8000"
	}
	if cfg.LayaModel == "" {
		cfg.LayaModel = "multilingual"
	}
	if cfg.GeminiBaseURL == "" {
		cfg.GeminiBaseURL = "https://generativelanguage.googleapis.com"
	}
	if cfg.GeminiModel == "" {
		cfg.GeminiModel = "gemini-2.5-flash"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 60 * time.Second
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = 4
	}
	return &DecisionClient{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: cfg.Timeout},
		slots:      make(chan struct{}, cfg.MaxConcurrency),
		cache:      make(map[string]cachedDecision),
	}
}

func (d *DecisionClient) Enabled() bool {
	switch d.cfg.Provider {
	case DecisionLuna:
		return d.cfg.OpenAIAPIKey != ""
	case DecisionJev:
		if d.cfg.JevKillSwitch != "" {
			if _, err := os.Stat(d.cfg.JevKillSwitch); err == nil {
				return false
			}
		}
		return d.cfg.JevBaseURL != ""
	case DecisionGemini:
		return d.cfg.GeminiAPIKey != ""
	case DecisionLaya:
		return d.cfg.LayaBaseURL != ""
	default:
		return false
	}
}

// Ask evaluates questions against evidence and returns validated answers keyed by
// Question.Name. On cooldown/error/disabled it fails open with an error so callers
// fall back to deterministic defaults without stalling the Telegram hot path.
func (d *DecisionClient) Ask(ctx context.Context, scope, evidence string, questions []Question) (map[string]Answer, error) {
	if !d.Enabled() {
		return nil, ErrProviderDisabled
	}
	now := time.Now()
	d.mu.Lock()
	if now.Before(d.cooldown) {
		d.mu.Unlock()
		return nil, errors.New("ai: decision client in circuit-breaker cooldown")
	}
	key := decisionCacheKey(d.cfg.Provider, scope, evidence, questions)
	if hit, ok := d.cache[key]; ok && now.Before(hit.exp) {
		d.mu.Unlock()
		return hit.answers, nil
	}
	d.mu.Unlock()

	select {
	case d.slots <- struct{}{}:
		defer func() { <-d.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	reqCtx, cancel := context.WithTimeout(ctx, d.cfg.Timeout)
	defer cancel()

	var (
		answers map[string]Answer
		status  int
		err     error
	)
	switch d.cfg.Provider {
	case DecisionLuna:
		answers, status, err = d.askDecisionsEndpoint(reqCtx, strings.TrimRight(d.cfg.LunaBaseURL, "/")+"/v1/decisions", d.cfg.OpenAIAPIKey, d.cfg.LunaModel, evidence, questions)
	case DecisionJev:
		if err = validateEndpointURL(d.cfg.JevBaseURL); err != nil {
			return nil, err
		}
		answers, status, err = d.askDecisionsEndpoint(reqCtx, strings.TrimRight(d.cfg.JevBaseURL, "/")+"/v1/decisions", d.cfg.JevAPIKey, d.cfg.LunaModel, evidence, questions)
	case DecisionLaya:
		if err = validateEndpointURL(d.cfg.LayaBaseURL); err != nil {
			return nil, err
		}
		answers, status, err = d.askLaya(reqCtx, evidence, questions)
	case DecisionGemini:
		answers, status, err = d.askGemini(reqCtx, evidence, questions)
	default:
		return nil, ErrProviderDisabled
	}

	if err != nil {
		d.tripCooldown(status)
		return nil, err
	}
	if err := validateAnswers(questions, answers); err != nil {
		d.tripCooldown(0)
		return nil, err
	}

	d.mu.Lock()
	if len(d.cache) >= 256 {
		clear(d.cache)
	}
	d.cache[key] = cachedDecision{answers: answers, exp: time.Now().Add(d.cfg.CacheTTL)}
	d.mu.Unlock()
	return answers, nil
}

func (d *DecisionClient) tripCooldown(status int) {
	dur := 10 * time.Second
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests {
		dur = 60 * time.Second
	}
	d.mu.Lock()
	d.cooldown = time.Now().Add(dur)
	d.mu.Unlock()
}

func (d *DecisionClient) askDecisionsEndpoint(ctx context.Context, endpoint, apiKey, model, evidence string, questions []Question) (map[string]Answer, int, error) {
	body := map[string]any{
		"model": model,
		"input": []map[string]any{
			{
				"role":    "user",
				"content": []map[string]any{{"type": "input_text", "text": evidence}},
			},
		},
		"questions": questions,
	}
	raw, err := d.postJSON(ctx, endpoint, apiKey, body)
	if err != nil {
		return nil, raw.status, err
	}
	var parsed struct {
		Answers []Answer `json:"answers"`
	}
	if err := json.Unmarshal(raw.body, &parsed); err != nil {
		return nil, raw.status, err
	}
	out := make(map[string]Answer, len(parsed.Answers))
	for _, a := range parsed.Answers {
		out[a.Name] = a
	}
	return out, raw.status, nil
}

func (d *DecisionClient) askLaya(ctx context.Context, evidence string, questions []Question) (map[string]Answer, int, error) {
	mapped := make(map[string]any, len(questions))
	for _, q := range questions {
		qType := q.Type
		if qType == "predicate" {
			qType = "noul"
		}
		item := map[string]any{"type": qType, "instructions": q.Instructions}
		if q.Type == "choice" {
			crit := make(map[string]string, len(q.Choices))
			for _, c := range q.Choices {
				crit[c.Value] = c.Description
			}
			item["criteria"] = crit
		} else if q.Type == "score" {
			labels := make([]string, 0, len(q.Levels))
			for _, lv := range q.Levels {
				labels = append(labels, lv.Label)
			}
			item["criteria"] = labels
		}
		mapped[q.Name] = item
	}
	endpoint := strings.TrimRight(d.cfg.LayaBaseURL, "/") + "/v1/systemone"
	raw, err := d.postJSON(ctx, endpoint, d.cfg.LayaAPIKey, map[string]any{
		"model":     d.cfg.LayaModel,
		"state":     evidence,
		"questions": mapped,
	})
	if err != nil {
		return nil, raw.status, err
	}
	var parsed struct {
		Answers map[string]struct {
			Choice      string  `json:"choice"`
			Value       string  `json:"value"`
			Probability float64 `json:"probability"`
			Score       float64 `json:"score"`
			Abstain     bool    `json:"abstain"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(raw.body, &parsed); err != nil {
		return nil, raw.status, err
	}
	out := make(map[string]Answer, len(parsed.Answers))
	for name, a := range parsed.Answers {
		if a.Abstain {
			return nil, raw.status, fmt.Errorf("ai: laya abstained on %s", name)
		}
		ch := a.Choice
		if ch == "" {
			ch = a.Value
		}
		out[name] = Answer{Name: name, Choice: ch, Probability: a.Probability, Score: a.Score}
	}
	return out, raw.status, nil
}

func (d *DecisionClient) askGemini(ctx context.Context, evidence string, questions []Question) (map[string]Answer, int, error) {
	qJSON, _ := json.Marshal(questions)
	prompt := "Evaluate the evidence and answer every question strictly as JSON {\"answers\":[{\"name\":...,\"choice\":...,\"probability\":0..1,\"score\":0..N,\"rationale\":...}]}.\nEvidence:\n" + evidence + "\nQuestions:\n" + string(qJSON)

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s",
		strings.TrimRight(d.cfg.GeminiBaseURL, "/"),
		url.PathEscape(d.cfg.GeminiModel),
		url.QueryEscape(d.cfg.GeminiAPIKey),
	)
	payload := map[string]any{
		"contents": []map[string]any{
			{"role": "user", "parts": []map[string]any{{"text": prompt}}},
		},
		"generationConfig": map[string]any{
			"temperature":      0,
			"responseMimeType": "application/json",
		},
	}
	raw, err := d.postJSON(ctx, endpoint, "", payload)
	if err != nil {
		return nil, raw.status, err
	}
	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw.body, &resp); err != nil {
		return nil, raw.status, err
	}
	if len(resp.Candidates) == 0 || len(resp.Candidates[0].Content.Parts) == 0 {
		return nil, raw.status, errors.New("ai: gemini returned empty candidates")
	}
	var parsed struct {
		Answers []Answer `json:"answers"`
	}
	if err := json.Unmarshal([]byte(resp.Candidates[0].Content.Parts[0].Text), &parsed); err != nil {
		return nil, raw.status, err
	}
	out := make(map[string]Answer, len(parsed.Answers))
	for _, a := range parsed.Answers {
		out[a.Name] = a
	}
	return out, raw.status, nil
}

type rawHTTP struct {
	status int
	body   []byte
}

func (d *DecisionClient) postJSON(ctx context.Context, endpoint, bearer string, body any) (rawHTTP, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return rawHTTP{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return rawHTTP{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return rawHTTP{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return rawHTTP{status: resp.StatusCode}, err
	}
	if resp.StatusCode != http.StatusOK {
		return rawHTTP{status: resp.StatusCode, body: data}, fmt.Errorf("ai: decision HTTP %d", resp.StatusCode)
	}
	return rawHTTP{status: resp.StatusCode, body: data}, nil
}

func validateAnswers(questions []Question, answers map[string]Answer) error {
	for _, q := range questions {
		a, ok := answers[q.Name]
		if !ok {
			return fmt.Errorf("ai: missing answer for %q", q.Name)
		}
		switch q.Type {
		case "choice":
			matched := false
			for _, c := range q.Choices {
				if c.Value == a.Choice {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("ai: invalid choice %q for %q", a.Choice, q.Name)
			}
		case "predicate":
			if math.IsNaN(a.Probability) || math.IsInf(a.Probability, 0) || a.Probability < 0 || a.Probability > 1 {
				return fmt.Errorf("ai: invalid probability %v for %q", a.Probability, q.Name)
			}
		case "score":
			maxScore := float64(len(q.Levels) - 1)
			if maxScore < 0 || math.IsNaN(a.Score) || math.IsInf(a.Score, 0) || a.Score < 0 || a.Score > maxScore {
				return fmt.Errorf("ai: invalid score %v for %q", a.Score, q.Name)
			}
		}
	}
	return nil
}

func validateEndpointURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("ai: unsafe endpoint url %q", raw)
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			return fmt.Errorf("ai: plaintext http allowed only on loopback, got %q", host)
		}
	}
	return nil
}

func decisionCacheKey(p DecisionProvider, scope, evidence string, questions []Question) string {
	h := sha256.New()
	h.Write([]byte(p))
	h.Write([]byte{0})
	h.Write([]byte(scope))
	h.Write([]byte{0})
	h.Write([]byte(evidence))
	qBytes, _ := json.Marshal(questions)
	h.Write(qBytes)
	return hex.EncodeToString(h.Sum(nil))
}
