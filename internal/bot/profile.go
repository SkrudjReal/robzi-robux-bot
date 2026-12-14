package bot

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/i-execute/GTG/tl"
)

//go:embed assets/avatar.png
var defaultAvatarPNG []byte

const (
	DefaultBotName  = "Firefly ✦"
	DefaultBotAbout = "Quiet speed, luminous precision. Native MTProto 2.0 bot with Layer 236 Rich UI, Ephemeral replies & isolated AI."
	DefaultBotDesc  = "✦ Firefly — Native MTProto 2.0 Experience\n\n" +
		"Crafted for speed, clarity, and effortless interaction on Telegram Layer 236:\n\n" +
		"• RichMessage UI, live streaming drafts & private ephemeral replies\n" +
		"• Inline & Guest Mode cards usable across any chat\n" +
		"• Isolated AI agents (Codex & AGY), calibrated decisions & Mini App dashboard\n" +
		"• Automatic interface language detection with instant switching\n\n" +
		"Tap Start to begin."
)

// DefaultAvatarBytes returns a copy of the embedded template avatar PNG.
func DefaultAvatarBytes() []byte {
	return append([]byte(nil), defaultAvatarPNG...)
}

// SyncBotProfile applies the template's default English name, about,
// description (bots.setBotInfo) and embedded Firefly avatar
// (upload.saveFilePart + photos.uploadProfilePhoto) directly over MTProto.
// Uses a SHA-256 stamp beside the vault so restarts never re-upload unchanged data.
func (e *Engine) SyncBotProfile(ctx context.Context) error {
	name := strings.TrimSpace(e.cfg.BotName)
	if name == "" {
		name = DefaultBotName
	}
	about := strings.TrimSpace(e.cfg.BotAbout)
	if about == "" {
		about = DefaultBotAbout
	}
	desc := strings.TrimSpace(e.cfg.BotDescription)
	if desc == "" {
		desc = DefaultBotDesc
	}

	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write([]byte(about))
	h.Write([]byte{0})
	h.Write([]byte(desc))
	h.Write([]byte{0})
	h.Write(defaultAvatarPNG)
	digest := hex.EncodeToString(h.Sum(nil))

	stampPath := e.cfg.VaultPath + ".profile.sha256"
	if prev, err := os.ReadFile(stampPath); err == nil && strings.TrimSpace(string(prev)) == digest {
		return nil
	}

	if _, err := e.managed.Call(ctx, tl.Dynamic{
		Name: "bots.setBotInfo",
		Fields: map[string]any{
			"flags":       int32((1 << 3) | (1 << 0) | (1 << 1)),
			"lang_code":   "",
			"name":        name,
			"about":       about,
			"description": desc,
		},
	}); err != nil {
		return fmt.Errorf("bots.setBotInfo: %w", err)
	}

	if len(defaultAvatarPNG) > 0 {
		jpgBytes, err := encodeAvatarJPEG(defaultAvatarPNG)
		if err != nil {
			return fmt.Errorf("encode avatar jpeg: %w", err)
		}
		inFile, err := e.uploadSmallFile(ctx, "firefly_avatar.jpg", jpgBytes)
		if err != nil {
			return fmt.Errorf("upload avatar: %w", err)
		}
		if _, err := e.managed.Call(ctx, tl.Dynamic{
			Name: "photos.uploadProfilePhoto",
			Fields: map[string]any{
				"flags": int32(1 << 0),
				"file":  inFile,
			},
		}); err != nil {
			return fmt.Errorf("photos.uploadProfilePhoto: %w", err)
		}
	}

	_ = os.MkdirAll(filepath.Dir(stampPath), 0o700)
	_ = os.WriteFile(stampPath, []byte(digest+"\n"), 0o600)
	e.log.Info("bot profile synced over MTProto", "name", name)
	return nil
}

func (e *Engine) uploadSmallFile(ctx context.Context, name string, data []byte) (tl.Dynamic, error) {
	fileID := randomInt64()
	const chunkSize = 256 * 1024
	parts := 0
	for off := 0; off < len(data); off += chunkSize {
		end := off + chunkSize
		if end > len(data) {
			end = len(data)
		}
		if _, err := e.managed.Call(ctx, tl.Dynamic{
			Name: "upload.saveFilePart",
			Fields: map[string]any{
				"file_id":   fileID,
				"file_part": int32(parts),
				"bytes":     data[off:end],
			},
		}); err != nil {
			return tl.Dynamic{}, err
		}
		parts++
	}
	sum := md5.Sum(data)
	return tl.Dynamic{
		Name: "inputFile",
		Fields: map[string]any{
			"id":           fileID,
			"parts":        int32(parts),
			"name":         name,
			"md5_checksum": hex.EncodeToString(sum[:]),
		},
	}, nil
}

func encodeAvatarJPEG(pngBytes []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
