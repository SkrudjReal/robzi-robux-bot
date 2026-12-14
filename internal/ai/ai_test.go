package ai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/ai"
)

func TestIsolatedCodexAndAGYHome(t *testing.T) {
	tmp := t.TempDir()
	srcCodex := filepath.Join(tmp, "host-codex")
	srcGemini := filepath.Join(tmp, "host-gemini")
	if err := os.MkdirAll(srcCodex, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcGemini, "antigravity-cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcCodex, "auth.json"), []byte(`{"token":"demo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcGemini, "antigravity-cli", "antigravity-oauth-token"), []byte("oauth-demo"), 0o600); err != nil {
		t.Fatal(err)
	}

	base := filepath.Join(tmp, "isolated")
	cA, err := ai.EnsureCodexHome(base, "chat-100", srcCodex)
	if err != nil {
		t.Fatalf("EnsureCodexHome A: %v", err)
	}
	cB, err := ai.EnsureCodexHome(base, "chat-200", srcCodex)
	if err != nil {
		t.Fatalf("EnsureCodexHome B: %v", err)
	}
	if cA.CodexHome == cB.CodexHome {
		t.Fatal("expected distinct isolated CODEX_HOME per profile")
	}
	if _, err := os.Stat(filepath.Join(cA.CodexHome, "auth.json")); err != nil {
		t.Fatalf("expected auth.json in isolated codex home: %v", err)
	}

	aA, err := ai.EnsureAGYHome(base, "agent-1", srcGemini, map[string]string{"local": "http://127.0.0.1:9999/mcp"})
	if err != nil {
		t.Fatalf("EnsureAGYHome: %v", err)
	}
	if _, err := os.Stat(filepath.Join(aA.RuntimeDir, "antigravity-oauth-token")); err != nil {
		t.Fatalf("expected antigravity-oauth-token copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(aA.ConfigDir, "mcp_config.json")); err != nil {
		t.Fatalf("expected mcp_config.json created: %v", err)
	}
}

func TestDecisionClientLunaGeminiAndCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/v1/decisions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": []map[string]any{
					{"name": "route", "choice": "fast"},
					{"name": "spam", "probability": 0.05},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{"content": map[string]any{"parts": []map[string]any{{"text": `{"answers":[{"name":"route","choice":"deep"}]}`}}}},
				},
			})
		}
	}))
	defer srv.Close()

	qs := []ai.Question{
		{Type: "choice", Name: "route", Instructions: "pick route", Choices: []ai.ChoiceOption{{Value: "fast"}, {Value: "deep"}}},
		{Type: "predicate", Name: "spam", Instructions: "is spam"},
	}

	luna := ai.NewDecisionClient(ai.DecisionConfig{
		Provider:     ai.DecisionLuna,
		LunaBaseURL:  srv.URL,
		OpenAIAPIKey: "test-key",
		CacheTTL:     time.Minute,
	})
	ans, err := luna.Ask(context.Background(), "triage", "hello", qs)
	if err != nil || ans["route"].Choice != "fast" || ans["spam"].Probability != 0.05 {
		t.Fatalf("unexpected luna answer: %+v err=%v", ans, err)
	}
	// Second identical ask must hit cache.
	if _, err := luna.Ask(context.Background(), "triage", "hello", qs); err != nil {
		t.Fatalf("cached ask failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP call due to cache, got %d", hits.Load())
	}

	gem := ai.NewDecisionClient(ai.DecisionConfig{
		Provider:      ai.DecisionGemini,
		GeminiBaseURL: srv.URL,
		GeminiAPIKey:  "test-gem",
	})
	gAns, err := gem.Ask(context.Background(), "triage", "hard task", qs[:1])
	if err != nil || gAns["route"].Choice != "deep" {
		t.Fatalf("unexpected gemini decision: %+v err=%v", gAns, err)
	}
}

func TestGeminiEmbeddingsAndVectorIndex(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"embedding": map[string]any{"values": []float32{0.8, 0.6}},
		})
	}))
	defer srv.Close()

	emb := ai.NewGeminiEmbeddings(ai.EmbeddingsConfig{
		BaseURL: srv.URL,
		APIKey:  "test-gem",
	})
	vec, err := emb.Embed(context.Background(), "hello", ai.TaskRetrievalQuery)
	if err != nil || len(vec) != 2 {
		t.Fatalf("Embed failed: vec=%v err=%v", vec, err)
	}

	idx := ai.NewVectorIndex(100)
	idx.Upsert(ai.VectorDoc{ID: "d1", Text: "match", Vector: []float32{0.8, 0.6}})
	idx.Upsert(ai.VectorDoc{ID: "d2", Text: "orth", Vector: []float32{-0.6, 0.8}})
	top := idx.SearchTopK(vec, 1)
	if len(top) != 1 || top[0].ID != "d1" || top[0].Score < 0.99 {
		t.Fatalf("unexpected top hit: %+v", top)
	}
}

func TestModelParsersForCodexAndAGY(t *testing.T) {
	agyRaw := "Fetching available models...\ngemini-4-hydrogen-medium\tGemini 4 Hydrogen (Medium)\ngemini-4-neon-high\tGemini 4 Neon (High)\n"
	agyModels := ai.ParseAGYModelsOutput(agyRaw)
	if len(agyModels) != 2 || agyModels[0].ID != "gemini-4-hydrogen-medium" || agyModels[0].Provider != "agy" {
		t.Fatalf("unexpected AGY models parsed: %+v", agyModels)
	}

	codexCache := []byte(`{"models":[{"slug":"gpt-6-luna","visibility":"list","default_reasoning_level":"medium"},{"slug":"gpt-reserve","visibility":"hide","default_reasoning_level":"medium"}]}`)
	codexModels := ai.ParseCodexModelsCache(codexCache)
	if len(codexModels) != 1 || codexModels[0].ID != "gpt-6-luna" || codexModels[0].DefaultEffort != "medium" {
		t.Fatalf("unexpected Codex models parsed: %+v", codexModels)
	}
}
