package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultCodexModel  = "gpt-6-luna"
	DefaultCodexEffort = "medium"
	DefaultAGYModel    = "gemini-4-hydrogen-medium"
	DefaultAGYEffort   = "medium"
)

// ModelInfo describes a model discovered from Codex CLI or Antigravity (agy) CLI.
type ModelInfo struct {
	ID            string `json:"id"`
	DisplayName   string `json:"display_name,omitempty"`
	Provider      string `json:"provider"` // "codex" | "agy"
	DefaultEffort string `json:"default_effort,omitempty"`
}

type cachedModelList struct {
	items   []ModelInfo
	fetched time.Time
}

// ListModels discovers available models for provider ("codex", "agy", or "all")
// with an in-memory TTL cache (default 10m). Pass forceRefresh=true to query the CLIs immediately.
func (r *AgentRunner) ListModels(ctx context.Context, provider string, forceRefresh bool) ([]ModelInfo, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" || provider == "all" {
		var all []ModelInfo
		var errs []string
		if codexModels, err := r.ListModels(ctx, "codex", forceRefresh); err == nil {
			all = append(all, codexModels...)
		} else {
			errs = append(errs, "codex: "+err.Error())
		}
		if agyModels, err := r.ListModels(ctx, "agy", forceRefresh); err == nil {
			all = append(all, agyModels...)
		} else {
			errs = append(errs, "agy: "+err.Error())
		}
		if len(all) == 0 && len(errs) > 0 {
			return nil, errors.New(strings.Join(errs, "; "))
		}
		return all, nil
	}

	if !forceRefresh {
		r.modelMu.RLock()
		c, ok := r.modelCache[provider]
		r.modelMu.RUnlock()
		if ok && time.Since(c.fetched) < 10*time.Minute && len(c.items) > 0 {
			out := make([]ModelInfo, len(c.items))
			copy(out, c.items)
			return out, nil
		}
	}

	var (
		items []ModelInfo
		err   error
	)
	switch provider {
	case "codex":
		items, err = r.DiscoverCodexModels(ctx)
	case "agy":
		items, err = r.DiscoverAGYModels(ctx)
	default:
		return nil, fmt.Errorf("ai: unknown model provider %q (use codex|agy|all)", provider)
	}
	if err != nil {
		return nil, err
	}

	r.modelMu.Lock()
	r.modelCache[provider] = cachedModelList{items: items, fetched: time.Now()}
	r.modelMu.Unlock()

	out := make([]ModelInfo, len(items))
	copy(out, items)
	return out, nil
}

// DiscoverAGYModels invokes `agy models` inside an isolated HOME directory and
// parses the live model list returned by Antigravity CLI.
func (r *AgentRunner) DiscoverAGYModels(ctx context.Context) ([]ModelInfo, error) {
	if _, err := exec.LookPath(r.cfg.AGYBin); err != nil {
		return nil, fmt.Errorf("binary %q not found on PATH: %w", r.cfg.AGYBin, err)
	}
	iso, err := EnsureAGYHome(r.cfg.HomesBaseDir, "_models_probe", "", nil)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, r.cfg.AGYBin, "models")
	cmd.Env = iso.Env()
	raw, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("agy models failed: %w (%s)", err, strings.TrimSpace(string(raw)))
	}
	models := ParseAGYModelsOutput(string(raw))
	if len(models) == 0 {
		return nil, errors.New("agy models returned empty list")
	}
	return models, nil
}

// ParseAGYModelsOutput parses tab-separated lines emitted by `agy models`.
func ParseAGYModelsOutput(raw string) []ModelInfo {
	var out []ModelInfo
	seen := make(map[string]struct{})
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(strings.ToLower(line), "fetching ") || strings.HasPrefix(line, "Error:") {
			continue
		}
		var id, name string
		if idx := strings.IndexByte(line, '\t'); idx > 0 {
			id = strings.TrimSpace(line[:idx])
			name = strings.TrimSpace(line[idx+1:])
		} else {
			fields := strings.Fields(line)
			if len(fields) == 0 || strings.Contains(fields[0], ":") {
				continue
			}
			id = fields[0]
			if len(fields) > 1 {
				name = strings.Join(fields[1:], " ")
			}
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, ModelInfo{
			ID:          id,
			DisplayName: name,
			Provider:    "agy",
		})
	}
	return out
}

// DiscoverCodexModels fetches live models from `codex app-server` (JSON-RPC
// `model/list`) in an isolated CODEX_HOME, falling back to `models_cache.json`.
func (r *AgentRunner) DiscoverCodexModels(ctx context.Context) ([]ModelInfo, error) {
	iso, isoErr := EnsureCodexHome(r.cfg.HomesBaseDir, "_models_probe", "")
	if isoErr == nil {
		if _, err := exec.LookPath(r.cfg.CodexBin); err == nil {
			if live, err := discoverCodexViaAppServer(ctx, r.cfg.CodexBin, iso.Env()); err == nil && len(live) > 0 {
				return live, nil
			}
		}
	}

	candidates := make([]string, 0, 2)
	if isoErr == nil && iso.CodexHome != "" {
		candidates = append(candidates, filepath.Join(iso.CodexHome, "models_cache.json"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".codex", "models_cache.json"))
	}
	for _, p := range candidates {
		if data, err := os.ReadFile(p); err == nil {
			if parsed := ParseCodexModelsCache(data); len(parsed) > 0 {
				return parsed, nil
			}
		}
	}
	return nil, errors.New("codex model discovery unavailable (app-server failed and no models_cache.json found)")
}

func discoverCodexViaAppServer(ctx context.Context, codexBin string, env []string) ([]ModelInfo, error) {
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, codexBin, "app-server")
	cmd.Env = env
	reqPayload := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"gtg-template","version":"1.0.0"}}}`,
		`{"jsonrpc":"2.0","method":"initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"model/list","params":{"includeHidden":false}}`,
	}, "\n") + "\n"
	cmd.Stdin = strings.NewReader(reqPayload)

	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	_ = cmd.Run()

	sc := bufio.NewScanner(bytes.NewReader(outBuf.Bytes()))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var resp struct {
			ID     any `json:"id"`
			Result struct {
				Data []struct {
					ID                     string `json:"id"`
					Model                  string `json:"model"`
					Slug                   string `json:"slug"`
					DisplayName            string `json:"displayName"`
					DefaultReasoningEffort string `json:"defaultReasoningEffort"`
					Hidden                 bool   `json:"hidden"`
				} `json:"data"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			continue
		}
		if len(resp.Result.Data) == 0 {
			continue
		}
		models := make([]ModelInfo, 0, len(resp.Result.Data))
		for _, m := range resp.Result.Data {
			if m.Hidden {
				continue
			}
			id := m.Model
			if id == "" {
				id = m.Slug
			}
			if id == "" {
				id = m.ID
			}
			if id == "" {
				continue
			}
			models = append(models, ModelInfo{
				ID:            id,
				DisplayName:   m.DisplayName,
				Provider:      "codex",
				DefaultEffort: m.DefaultReasoningEffort,
			})
		}
		if len(models) > 0 {
			return models, nil
		}
	}
	return nil, errors.New("no model/list response from codex app-server")
}

// ParseCodexModelsCache parses Codex CLI's models_cache.json file.
func ParseCodexModelsCache(data []byte) []ModelInfo {
	var cache struct {
		Models []struct {
			Slug                  string `json:"slug"`
			ID                    string `json:"id"`
			DisplayName           string `json:"display_name"`
			Visibility            string `json:"visibility"`
			DefaultReasoningLevel string `json:"default_reasoning_level"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil
	}
	out := make([]ModelInfo, 0, len(cache.Models))
	for _, m := range cache.Models {
		if m.Visibility == "hide" {
			continue
		}
		id := m.Slug
		if id == "" {
			id = m.ID
		}
		if id == "" {
			continue
		}
		out = append(out, ModelInfo{
			ID:            id,
			DisplayName:   m.DisplayName,
			Provider:      "codex",
			DefaultEffort: m.DefaultReasoningLevel,
		})
	}
	return out
}
