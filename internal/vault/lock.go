package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

var ErrVaultLocked = errors.New("vault: session is already locked by another process (AUTH_KEY_DUPLICATED guard)")

// FileLock acquires an exclusive sidecar .proc.lock file next to the MTProto
// vault so two processes can never open the same authorization key
// simultaneously. Uses ".proc.lock" to avoid colliding with GTG/session's
// transient ".lock" file used internally by LoadFile/SaveFile.
type FileLock struct {
	path string
	file *os.File
	once sync.Once
	err  error
}

func Acquire(vaultPath string) (*FileLock, error) {
	if vaultPath == "" {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(vaultPath), 0o700); err != nil {
		return nil, err
	}
	lockPath := vaultPath + ".proc.lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("%w: %s", ErrVaultLocked, lockPath)
		}
		return nil, err
	}
	_, _ = fmt.Fprintf(f, "pid=%d\n", os.Getpid())
	_ = f.Sync()
	return &FileLock{path: lockPath, file: f}, nil
}

func (l *FileLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	l.once.Do(func() {
		_ = l.file.Close()
		if err := os.Remove(l.path); !errors.Is(err, os.ErrNotExist) {
			l.err = err
		}
	})
	return l.err
}
