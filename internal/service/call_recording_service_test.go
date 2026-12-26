package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
)

func TestCallRecordingDirRejectsTraversalAndDot(t *testing.T) {
	root := t.TempDir()
	svc := NewCallRecordingService(zap.NewNop(), root)

	sentinel := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("ok"), 0600); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}

	invalidIDs := []string{"", ".", "..", "../escape", "a/b", `a\b`, "a/../b"}
	for _, id := range invalidIDs {
		if _, err := svc.recordingDir(id); err == nil {
			t.Errorf("recordingDir(%q) expected error, got nil", id)
		}
		if err := svc.Delete(context.Background(), id); err == nil {
			t.Errorf("Delete(%q) expected error, got nil", id)
		}
	}

	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("sentinel file was removed or unreadable: %v", err)
	}

	dir, err := svc.recordingDir("dev1_12345")
	if err != nil {
		t.Fatalf("expected valid recording id, got error: %v", err)
	}
	if filepath.Base(dir) != "dev1_12345" {
		t.Fatalf("unexpected recording dir: %s", dir)
	}
}
