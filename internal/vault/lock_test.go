package vault

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/i-execute/GTG/session"
)

func TestAcquireBlocksConcurrentAndAllowsSessionSaveLoad(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), "bot-vault.bin")
	lock, err := Acquire(vaultPath)
	if err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	defer func() { _ = lock.Release() }()

	if _, err := Acquire(vaultPath); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked on second Acquire, got: %v", err)
	}

	cred, err := session.NewMachineCredential([]byte("0123456789abcdef0123456789abcdef"), []byte("bot-test"))
	if err != nil {
		t.Fatalf("NewMachineCredential: %v", err)
	}
	defer cred.Destroy()

	store := session.NewStore()
	defer store.Destroy()
	acc := session.Account{
		Kind:    session.BotAccount,
		DCID:    2,
		DCs:     session.ProductionDCs(),
		AuthKey: make([]byte, 256),
		Updates: session.Updates{Channels: make(map[int64]int32)},
	}
	defer acc.Destroy()
	if err := store.Put("bot", acc); err != nil {
		t.Fatalf("store.Put: %v", err)
	}
	if err := session.SaveFile(vaultPath, store, cred); err != nil {
		t.Fatalf("SaveFile while .proc.lock held failed: %v", err)
	}
	loaded, err := session.LoadFile(vaultPath, cred)
	if err != nil {
		t.Fatalf("LoadFile while .proc.lock held failed: %v", err)
	}
	loaded.Destroy()

	if err := lock.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	lock2, err := Acquire(vaultPath)
	if err != nil {
		t.Fatalf("Acquire after Release failed: %v", err)
	}
	_ = lock2.Release()
}
