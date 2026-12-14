package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// IsolatedHome describes an agent-scoped HOME / CODEX_HOME directory that reuses
// the host's OAuth credentials without sharing chat history, sessions, or locks.
type IsolatedHome struct {
	Provider   string
	Profile    string
	HomeDir    string
	CodexHome  string
	ConfigDir  string
	RuntimeDir string
}

// Env returns a process environment slice routed into the isolated HOME.
func (h IsolatedHome) Env() []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+6)
	skip := map[string]bool{
		"HOME": true, "USERPROFILE": true, "CODEX_HOME": true,
		"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true,
	}
	for _, kv := range base {
		if eq := strings.IndexByte(kv, '='); eq > 0 && skip[kv[:eq]] {
			continue
		}
		out = append(out, kv)
	}
	if h.HomeDir != "" {
		out = append(out, "HOME="+h.HomeDir)
		if runtime.GOOS == "windows" {
			out = append(out, "USERPROFILE="+h.HomeDir)
		}
		out = append(out,
			"XDG_CONFIG_HOME="+filepath.Join(h.HomeDir, ".config"),
			"XDG_DATA_HOME="+filepath.Join(h.HomeDir, ".local", "share"),
			"XDG_CACHE_HOME="+filepath.Join(h.HomeDir, ".cache"),
		)
	}
	if h.CodexHome != "" {
		out = append(out, "CODEX_HOME="+h.CodexHome)
	}
	return out
}

// EnsureCodexHome prepares an isolated CODEX_HOME under baseDir/codex/<profile>
// and links (or 0600-copies on Windows) the host's ~/.codex/auth.json so Codex
// OAuth stays valid while keeping threads and session state completely separate.
func EnsureCodexHome(baseDir, profile, sourceCodexDir string) (IsolatedHome, error) {
	profile = sanitizeProfile(profile)
	if sourceCodexDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return IsolatedHome{}, fmt.Errorf("ai: user home: %w", err)
		}
		sourceCodexDir = filepath.Join(home, ".codex")
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return IsolatedHome{}, err
	}
	homeDir := filepath.Join(absBase, "codex", profile)
	codexDir := filepath.Join(homeDir, ".codex")
	if err := ensureContained(absBase, codexDir); err != nil {
		return IsolatedHome{}, err
	}
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		return IsolatedHome{}, fmt.Errorf("ai: mkdir codex home: %w", err)
	}

	srcAuth := filepath.Join(sourceCodexDir, "auth.json")
	dstAuth := filepath.Join(codexDir, "auth.json")
	if info, err := os.Stat(srcAuth); err == nil && !info.IsDir() {
		if _, lerr := os.Lstat(dstAuth); errors.Is(lerr, os.ErrNotExist) {
			if err := os.Symlink(srcAuth, dstAuth); err != nil {
				// Windows without Developer Mode may disallow symlinks; copy with 0600.
				if cerr := copyFileStrict(srcAuth, dstAuth); cerr != nil {
					return IsolatedHome{}, fmt.Errorf("ai: link/copy codex auth.json: %w", cerr)
				}
			}
		}
	}

	return IsolatedHome{
		Provider:   "codex",
		Profile:    profile,
		HomeDir:    homeDir,
		CodexHome:  codexDir,
		RuntimeDir: codexDir,
	}, nil
}

var agyAuthFiles = []string{
	"settings.json",
	"antigravity_state.pbtxt",
	"installation_id",
	"antigravity-oauth-token",
	"jetski_state.pbtxt",
}

// EnsureAGYHome prepares an isolated HOME under baseDir/agy/<profile> with
// 0600 copies of Antigravity OAuth files from ~/.gemini/antigravity-cli and an
// optional per-profile mcp_config.json so multiple agents never mix chats.
func EnsureAGYHome(baseDir, profile, sourceGeminiDir string, mcpURLs map[string]string) (IsolatedHome, error) {
	profile = sanitizeProfile(profile)
	if sourceGeminiDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return IsolatedHome{}, fmt.Errorf("ai: user home: %w", err)
		}
		sourceGeminiDir = filepath.Join(home, ".gemini")
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return IsolatedHome{}, err
	}
	homeDir := filepath.Join(absBase, "agy", profile)
	runtimeDir := filepath.Join(homeDir, ".gemini", "antigravity-cli")
	configDir := filepath.Join(homeDir, ".gemini", "config")
	if err := ensureContained(absBase, runtimeDir); err != nil {
		return IsolatedHome{}, err
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return IsolatedHome{}, fmt.Errorf("ai: mkdir agy runtime: %w", err)
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return IsolatedHome{}, fmt.Errorf("ai: mkdir agy config: %w", err)
	}

	srcCLI := filepath.Join(sourceGeminiDir, "antigravity-cli")
	for _, name := range agyAuthFiles {
		src := filepath.Join(srcCLI, name)
		dst := filepath.Join(runtimeDir, name)
		if info, err := os.Stat(src); err == nil && !info.IsDir() {
			if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
				if err := copyFileStrict(src, dst); err != nil {
					return IsolatedHome{}, fmt.Errorf("ai: copy %s: %w", name, err)
				}
			}
		}
	}

	if len(mcpURLs) > 0 {
		servers := make(map[string]map[string]string, len(mcpURLs))
		for name, u := range mcpURLs {
			servers[name] = map[string]string{"url": u}
		}
		payload, err := json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
		if err != nil {
			return IsolatedHome{}, err
		}
		cfgPath := filepath.Join(configDir, "mcp_config.json")
		if err := os.WriteFile(cfgPath, append(payload, '\n'), 0o600); err != nil {
			return IsolatedHome{}, fmt.Errorf("ai: write mcp_config.json: %w", err)
		}
	}

	return IsolatedHome{
		Provider:   "agy",
		Profile:    profile,
		HomeDir:    homeDir,
		ConfigDir:  configDir,
		RuntimeDir: runtimeDir,
	}, nil
}

func sanitizeProfile(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "default"
	}
	var b strings.Builder
	b.Grow(len(p))
	for i := 0; i < len(p); i++ {
		c := p[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func ensureContained(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return errors.New("ai: isolated home escapes base directory")
	}
	return nil
}

func copyFileStrict(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Chmod(0o600)
}
