package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// RunnerConfig configures Codex OAuth and AGY OAuth CLI runners.
type RunnerConfig struct {
	HomesBaseDir    string
	CodexBin        string
	CodexModel      string
	CodexEffort     string
	AGYBin          string
	AGYModel        string
	AGYEffort       string
	MaxLiveSessions int
	Timeout         time.Duration
}

// AgentRunner executes Codex or AGY turns inside isolated per-profile HOME dirs
// with bounded concurrency and live token streaming (for Telegram RichMessage drafts).
type AgentRunner struct {
	cfg        RunnerConfig
	slots      chan struct{}
	modelMu    sync.RWMutex
	modelCache map[string]cachedModelList
}

func NewAgentRunner(cfg RunnerConfig) *AgentRunner {
	if cfg.HomesBaseDir == "" {
		cfg.HomesBaseDir = "./data/ai-homes"
	}
	if cfg.CodexBin == "" {
		cfg.CodexBin = "codex"
	}
	if cfg.CodexModel == "" {
		cfg.CodexModel = DefaultCodexModel
	}
	if cfg.CodexEffort == "" {
		cfg.CodexEffort = DefaultCodexEffort
	}
	if cfg.AGYBin == "" {
		cfg.AGYBin = "agy"
	}
	if cfg.AGYModel == "" {
		cfg.AGYModel = DefaultAGYModel
	}
	if cfg.AGYEffort == "" {
		cfg.AGYEffort = DefaultAGYEffort
	}
	if cfg.MaxLiveSessions <= 0 {
		cfg.MaxLiveSessions = 4
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 180 * time.Second
	}
	return &AgentRunner{
		cfg:        cfg,
		slots:      make(chan struct{}, cfg.MaxLiveSessions),
		modelCache: make(map[string]cachedModelList, 2),
	}
}

func (r *AgentRunner) DefaultCodexModel() string { return r.cfg.CodexModel }
func (r *AgentRunner) DefaultAGYModel() string   { return r.cfg.AGYModel }

// StreamCodex runs `codex exec --json` in an isolated CODEX_HOME for profile
// and emits text deltas to the returned channel.
func (r *AgentRunner) StreamCodex(ctx context.Context, profile, prompt string) (<-chan string, error) {
	iso, err := EnsureCodexHome(r.cfg.HomesBaseDir, profile, "")
	if err != nil {
		return nil, err
	}
	args := []string{
		"exec", "--json",
		"-m", r.cfg.CodexModel,
		"-c", "model_reasoning_effort=" + r.cfg.CodexEffort,
		"--skip-git-repo-check",
		prompt,
	}
	return r.streamSubprocess(ctx, r.cfg.CodexBin, args, iso.Env(), parseCodexJSONLine)
}

// StreamAGY runs `agy --output-format stream-json` in an isolated HOME for profile
// and emits text deltas to the returned channel.
func (r *AgentRunner) StreamAGY(ctx context.Context, profile, prompt string, mcpURLs map[string]string) (<-chan string, error) {
	iso, err := EnsureAGYHome(r.cfg.HomesBaseDir, profile, "", mcpURLs)
	if err != nil {
		return nil, err
	}
	args := []string{
		"-p", prompt,
		"--model", r.cfg.AGYModel,
		"--output-format", "stream-json",
	}
	if r.cfg.AGYEffort != "" {
		args = append(args, "--effort", r.cfg.AGYEffort)
	}
	return r.streamSubprocess(ctx, r.cfg.AGYBin, args, iso.Env(), parseAGYJSONLine)
}

func (r *AgentRunner) streamSubprocess(
	ctx context.Context,
	bin string,
	args []string,
	env []string,
	extract func(line string) string,
) (<-chan string, error) {
	if _, err := exec.LookPath(bin); err != nil {
		return nil, fmt.Errorf("ai: binary %q not found on PATH: %w", bin, err)
	}
	select {
	case r.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	runCtx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		<-r.slots
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		<-r.slots
		return nil, fmt.Errorf("ai: start %s: %w", bin, err)
	}

	out := make(chan string, 64)
	go func() {
		defer close(out)
		defer func() {
			_ = cmd.Wait()
			cancel()
			<-r.slots
		}()

		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			chunk := extract(sc.Text())
			if chunk == "" {
				continue
			}
			select {
			case out <- chunk:
			case <-runCtx.Done():
				return
			}
		}
	}()
	return out, nil
}

func parseCodexJSONLine(line string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return line + "\n"
	}
	if delta, ok := obj["delta"].(string); ok {
		return delta
	}
	if item, ok := obj["item"].(map[string]any); ok {
		if text, ok := item["text"].(string); ok {
			return text
		}
	}
	if msg, ok := obj["message"].(string); ok {
		return msg
	}
	return ""
}

func parseAGYJSONLine(line string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return line + "\n"
	}
	if delta, ok := obj["delta"].(string); ok {
		return delta
	}
	if text, ok := obj["text"].(string); ok {
		return text
	}
	if content, ok := obj["content"].(string); ok {
		return content
	}
	return ""
}

var ErrProviderDisabled = errors.New("ai: provider disabled")
