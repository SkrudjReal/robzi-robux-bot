package bot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkrudjReal/robzi-robux-bot/internal/broker"
	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/config"
	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
	"github.com/SkrudjReal/robzi-robux-bot/internal/storage/memory"
	"github.com/i-execute/GTG/entities"
	"github.com/i-execute/GTG/session"
)

func TestBotIDFromToken(t *testing.T) {
	id, ok := botIDFromToken("123456789:AAExampleTokenValue")
	if !ok || id != 123456789 {
		t.Fatalf("botIDFromToken valid = (%d, %v)", id, ok)
	}
	if _, ok := botIDFromToken("not-a-token"); ok {
		t.Fatal("expected invalid token to return ok=false")
	}
	if _, ok := botIDFromToken("0:abc"); ok {
		t.Fatal("expected zero bot id to return ok=false")
	}
}

func TestExistingCorruptVaultIsNotSilentlyOverwritten(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), "bot-vault.bin")
	if err := os.WriteFile(vaultPath, []byte("corrupted-vault-bytes"), 0o600); err != nil {
		t.Fatalf("write corrupt vault: %v", err)
	}
	eng := NewEngine(config.Config{
		AppName:      "test-bot",
		APIID:        12345,
		APIHash:      "0123456789abcdef0123456789abcdef",
		BotToken:     "123456:AAFake",
		VaultPath:    vaultPath,
		VaultKey:     "secret-pass",
		DC:           2,
		DBDriver:     "memory",
		CacheDriver:  "memory",
		BrokerDriver: "noop",
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), memory.New(), cache.NewMemory(16), broker.NoopPublisher{}, observability.NewMetrics("test_vault"))

	_, _, err := eng.loadOrBootstrapConfig(context.Background())
	if !errors.Is(err, errVaultCorrupt) {
		t.Fatalf("expected errVaultCorrupt on corrupt existing vault, got: %v", err)
	}

	raw, readErr := os.ReadFile(vaultPath)
	if readErr != nil || string(raw) != "corrupted-vault-bytes" {
		t.Fatalf("existing vault was modified on failed load: err=%v len=%d", readErr, len(raw))
	}
}

func TestVaultPeerPersistenceRoundTrip(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), "bot-vault.bin")
	cfg := config.Config{
		AppName:      "test-bot",
		APIID:        12345,
		APIHash:      "0123456789abcdef0123456789abcdef",
		BotToken:     "123456:AAFake",
		VaultPath:    vaultPath,
		VaultKey:     "secret-pass",
		DC:           4,
		DBDriver:     "memory",
		CacheDriver:  "memory",
		BrokerDriver: "noop",
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng1 := NewEngine(cfg, log, memory.New(), cache.NewMemory(16), broker.NoopPublisher{}, observability.NewMetrics("test_peers_1"))
	_ = eng1.entities.Put(entities.Entity{ID: 2000001234, AccessHash: 999888777, Kind: entities.Channel})
	_ = eng1.entities.Put(entities.Entity{ID: 2000009999, AccessHash: 111222333, Kind: entities.Channel, Min: true}) // min must not be persisted
	_ = eng1.entities.Put(entities.Entity{ID: 100001, AccessHash: 444555666, Kind: entities.User})

	cred, err := eng1.vaultCredential()
	if err != nil {
		t.Fatalf("vaultCredential: %v", err)
	}
	defer cred.Destroy()

	key := make([]byte, 256)
	key[0] = 1
	store := session.NewStore()
	defer store.Destroy()
	acc := session.Account{
		Kind:    session.BotAccount,
		DCID:    4,
		DCs:     session.ProductionDCs(),
		AuthKey: key,
		UserID:  123456,
		Peers:   eng1.snapshotPeers(),
		Updates: session.Updates{Channels: make(map[int64]int32)},
	}
	defer acc.Destroy()
	if err := store.Put("bot", acc); err != nil {
		t.Fatalf("store.Put: %v", err)
	}
	if err := session.SaveFile(vaultPath, store, cred); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}

	eng2 := NewEngine(cfg, log, memory.New(), cache.NewMemory(16), broker.NoopPublisher{}, observability.NewMetrics("test_peers_2"))
	gotCfg, loaded, err := eng2.loadOrBootstrapConfig(context.Background())
	if err != nil || !loaded {
		t.Fatalf("loadOrBootstrapConfig failed: loaded=%v err=%v", loaded, err)
	}
	if gotCfg.DC != 4 || gotCfg.Endpoint != "149.154.167.91:443" {
		t.Fatalf("unexpected DC4 restored config: dc=%d ep=%s", gotCfg.DC, gotCfg.Endpoint)
	}
	// Bot API -100... lookup must succeed immediately after restart!
	if ch, ok := eng2.entities.ChannelByID(-1002000001234); !ok || ch.Fields["access_hash"] != int64(999888777) {
		t.Fatalf("persisted private channel not restored for Bot API ID: %+v ok=%v", ch, ok)
	}
	if _, ok := eng2.entities.GetID(2000009999); ok {
		t.Fatal("min entity should not have been persisted into vault peers")
	}
}
