package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	storageCheckInterval = 15 * time.Second
	storageFailureLimit  = 2
	storageMarkerName    = ".uart-storage-guard"
)

// StorageGuard verifies that the persistent data mount remains the same
// writable filesystem. A marker is created once and only read afterwards, so
// normal checks do not add continual write load to removable storage.
type StorageGuard struct {
	root   string
	marker string
	token  string
}

func NewStorageGuard(root string) (*StorageGuard, error) {
	guard := &StorageGuard{
		root:   root,
		marker: filepath.Join(root, storageMarkerName),
	}
	if err := guard.initialize(); err != nil {
		return nil, err
	}
	return guard, nil
}

func (g *StorageGuard) initialize() error {
	info, err := os.Stat(g.root)
	if err != nil {
		return fmt.Errorf("stat persistent data directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("persistent data path is not a directory: %s", g.root)
	}

	data, err := os.ReadFile(g.marker)
	if err == nil {
		g.token = strings.TrimSpace(string(data))
		if g.token == "" {
			return fmt.Errorf("persistent storage marker is empty: %s", g.marker)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("read persistent storage marker: %w", err)
	}

	token, err := newStorageToken()
	if err != nil {
		return fmt.Errorf("generate persistent storage marker: %w", err)
	}
	file, err := os.OpenFile(g.marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create persistent storage marker: %w", err)
	}
	if _, err := file.WriteString(token + "\n"); err != nil {
		_ = file.Close()
		return fmt.Errorf("write persistent storage marker: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync persistent storage marker: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close persistent storage marker: %w", err)
	}
	g.token = token
	return nil
}

func newStorageToken() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", bytes), nil
}

func (g *StorageGuard) Check() error {
	info, err := os.Stat(g.root)
	if err != nil {
		return fmt.Errorf("stat persistent data directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("persistent data path is not a directory: %s", g.root)
	}
	data, err := os.ReadFile(g.marker)
	if err != nil {
		return fmt.Errorf("read persistent storage marker: %w", err)
	}
	if token := strings.TrimSpace(string(data)); token != g.token {
		return fmt.Errorf("persistent storage marker changed")
	}
	return nil
}

// Monitor invokes restart after persistent storage fails repeatedly, or after
// a failed mount check recovers. Restarting recreates SQLite and open file
// handles against the re-mounted filesystem.
func (g *StorageGuard) Monitor(ctx context.Context, restart func(error)) {
	ticker := time.NewTicker(storageCheckInterval)
	defer ticker.Stop()

	failures := 0
	sawFailure := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := g.Check()
			if err != nil {
				sawFailure = true
				failures++
				if failures >= storageFailureLimit {
					restart(fmt.Errorf("persistent storage unavailable after %d checks: %w", failures, err))
					return
				}
				continue
			}
			if sawFailure {
				restart(fmt.Errorf("persistent storage mount recovered; restarting to reopen data files"))
				return
			}
			failures = 0
		}
	}
}
