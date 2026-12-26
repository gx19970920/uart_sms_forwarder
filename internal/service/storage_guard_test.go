package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStorageGuardChecksMountedDirectory(t *testing.T) {
	guard, err := NewStorageGuard(t.TempDir())
	if err != nil {
		t.Fatalf("NewStorageGuard() error = %v", err)
	}
	if err := guard.Check(); err != nil {
		t.Fatalf("Check() error = %v", err)
	}
}

func TestStorageGuardRejectsMissingDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	if _, err := NewStorageGuard(root); err == nil {
		t.Fatal("NewStorageGuard() error = nil, want missing directory error")
	}
}

func TestStorageGuardDetectsReplacedStorage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	guard, err := NewStorageGuard(root)
	if err != nil {
		t.Fatalf("NewStorageGuard() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, storageMarkerName), []byte("different-volume\n"), 0600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := guard.Check(); err == nil {
		t.Fatal("Check() error = nil, want changed storage marker error")
	}
}
