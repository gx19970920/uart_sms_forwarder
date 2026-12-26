package service

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
)

func TestCallRecordingSeqDedupAndAtomicMeta(t *testing.T) {
	root := t.TempDir()
	svc := NewCallRecordingService(zap.NewNop(), root)
	ctx := context.Background()

	if err := svc.Start(ctx, CallRecordingMeta{ID: "rec1", SampleRate: 8000}); err != nil {
		t.Fatalf("Start error: %v", err)
	}

	pcm1 := base64.StdEncoding.EncodeToString([]byte{1, 0, 2, 0})
	pcm2 := base64.StdEncoding.EncodeToString([]byte{3, 0, 4, 0})
	if err := svc.AppendChunk(ctx, "rec1", "uplink", 1, pcm1); err != nil {
		t.Fatalf("AppendChunk 1 error: %v", err)
	}
	// Duplicate seq=1 must be ignored.
	if err := svc.AppendChunk(ctx, "rec1", "uplink", 1, pcm2); err != nil {
		t.Fatalf("AppendChunk dup error: %v", err)
	}
	// Independent downlink seq=1 must still be accepted.
	if err := svc.AppendChunk(ctx, "rec1", "downlink", 1, pcm2); err != nil {
		t.Fatalf("AppendChunk downlink error: %v", err)
	}

	meta, err := svc.loadMetaLocked("rec1")
	if err != nil {
		t.Fatalf("loadMeta error: %v", err)
	}
	if meta.UplinkBytes != 4 || meta.DownBytes != 4 || meta.Chunks != 2 {
		t.Fatalf("unexpected meta after dedup: %+v", meta)
	}

	mixedPath, err := svc.FilePath("rec1", "mixed")
	if err != nil {
		t.Fatalf("FilePath mixed error: %v", err)
	}
	if _, err := os.Stat(mixedPath); err != nil {
		t.Fatalf("mixed.pcm missing: %v", err)
	}
	// Calling FilePath("mixed") again should reuse cached file.
	info1, _ := os.Stat(mixedPath)
	if _, err := svc.FilePath("rec1", "mixed"); err != nil {
		t.Fatalf("second FilePath mixed error: %v", err)
	}
	info2, _ := os.Stat(mixedPath)
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatalf("expected cached mixed.pcm not rewritten")
	}

	// Ensure no leftover .tmp-* files in recording dir.
	entries, _ := os.ReadDir(filepath.Join(root, "rec1"))
	for _, e := range entries {
		if filepath.Ext(e.Name()) == "" && e.Name()[0] == '.' {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}
