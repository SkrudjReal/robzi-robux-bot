package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

type EmbeddingTaskType string

const (
	TaskRetrievalDocument  EmbeddingTaskType = "RETRIEVAL_DOCUMENT"
	TaskRetrievalQuery     EmbeddingTaskType = "RETRIEVAL_QUERY"
	TaskSemanticSimilarity EmbeddingTaskType = "SEMANTIC_SIMILARITY"
	TaskClassification     EmbeddingTaskType = "CLASSIFICATION"
)

type EmbeddingsConfig struct {
	BaseURL    string // default https://generativelanguage.googleapis.com
	APIKey     string
	Model      string // default gemini-embedding-001
	Dimensions int    // optional outputDimensionality (e.g. 768)
	Timeout    time.Duration
}

// GeminiEmbeddings calls the Gemini Developer API :embedContent and
// :batchEmbedContents endpoints over stdlib net/http.
type GeminiEmbeddings struct {
	cfg        EmbeddingsConfig
	httpClient *http.Client
}

func NewGeminiEmbeddings(cfg EmbeddingsConfig) *GeminiEmbeddings {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://generativelanguage.googleapis.com"
	}
	if cfg.Model == "" {
		cfg.Model = "gemini-embedding-001"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &GeminiEmbeddings{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: cfg.Timeout},
	}
}

func (g *GeminiEmbeddings) Enabled() bool { return g.cfg.APIKey != "" }

func (g *GeminiEmbeddings) Embed(ctx context.Context, text string, task EmbeddingTaskType) ([]float32, error) {
	if !g.Enabled() {
		return nil, ErrProviderDisabled
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:embedContent?key=%s",
		strings.TrimRight(g.cfg.BaseURL, "/"),
		url.PathEscape(g.cfg.Model),
		url.QueryEscape(g.cfg.APIKey),
	)
	payload := map[string]any{
		"model":   "models/" + g.cfg.Model,
		"content": map[string]any{"parts": []map[string]any{{"text": text}}},
	}
	if task != "" {
		payload["taskType"] = string(task)
	}
	if g.cfg.Dimensions > 0 {
		payload["outputDimensionality"] = g.cfg.Dimensions
	}
	data, err := g.post(ctx, endpoint, payload)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Embedding struct {
			Values []float32 `json:"values"`
		} `json:"embedding"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	if len(resp.Embedding.Values) == 0 {
		return nil, errors.New("ai: empty embedding returned")
	}
	return resp.Embedding.Values, nil
}

func (g *GeminiEmbeddings) BatchEmbed(ctx context.Context, texts []string, task EmbeddingTaskType) ([][]float32, error) {
	if !g.Enabled() {
		return nil, ErrProviderDisabled
	}
	if len(texts) == 0 {
		return nil, nil
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:batchEmbedContents?key=%s",
		strings.TrimRight(g.cfg.BaseURL, "/"),
		url.PathEscape(g.cfg.Model),
		url.QueryEscape(g.cfg.APIKey),
	)
	reqs := make([]map[string]any, 0, len(texts))
	for _, t := range texts {
		item := map[string]any{
			"model":   "models/" + g.cfg.Model,
			"content": map[string]any{"parts": []map[string]any{{"text": t}}},
		}
		if task != "" {
			item["taskType"] = string(task)
		}
		if g.cfg.Dimensions > 0 {
			item["outputDimensionality"] = g.cfg.Dimensions
		}
		reqs = append(reqs, item)
	}
	data, err := g.post(ctx, endpoint, map[string]any{"requests": reqs})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	out := make([][]float32, len(resp.Embeddings))
	for i := range resp.Embeddings {
		out[i] = resp.Embeddings[i].Values
	}
	return out, nil
}

func (g *GeminiEmbeddings) post(ctx context.Context, endpoint string, payload any) ([]byte, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ai: embeddings HTTP %d", resp.StatusCode)
	}
	return data, nil
}

// CosineSimilarity computes cosine similarity between two equal-length vectors.
func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

type VectorDoc struct {
	ID     string
	Text   string
	Vector []float32
}

type SearchHit struct {
	ID    string
	Text  string
	Score float64
}

// VectorIndex is a fast, bounded in-memory semantic index for RAG / memory recall.
type VectorIndex struct {
	mu      sync.RWMutex
	maxDocs int
	docs    map[string]VectorDoc
}

func NewVectorIndex(maxDocs int) *VectorIndex {
	if maxDocs <= 0 {
		maxDocs = 10000
	}
	return &VectorIndex{maxDocs: maxDocs, docs: make(map[string]VectorDoc)}
}

func (v *VectorIndex) Len() int {
	v.mu.RLock()
	n := len(v.docs)
	v.mu.RUnlock()
	return n
}

func (v *VectorIndex) Upsert(doc VectorDoc) {
	v.mu.Lock()
	if len(v.docs) >= v.maxDocs {
		for k := range v.docs {
			delete(v.docs, k)
			break
		}
	}
	v.docs[doc.ID] = doc
	v.mu.Unlock()
}

func (v *VectorIndex) SearchTopK(query []float32, k int) []SearchHit {
	if k <= 0 || len(query) == 0 {
		return nil
	}
	v.mu.RLock()
	hits := make([]SearchHit, 0, len(v.docs))
	for _, doc := range v.docs {
		hits = append(hits, SearchHit{
			ID:    doc.ID,
			Text:  doc.Text,
			Score: CosineSimilarity(query, doc.Vector),
		})
	}
	v.mu.RUnlock()
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits
}
