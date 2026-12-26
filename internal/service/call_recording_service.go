package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

type CallRecordingMeta struct {
	ID          string `json:"id"`
	DeviceID    string `json:"deviceId,omitempty"`
	DeviceName  string `json:"deviceName,omitempty"`
	From        string `json:"from"`
	StartedAt   int64  `json:"startedAt"`
	EndedAt     int64  `json:"endedAt,omitempty"`
	SampleRate  int    `json:"sampleRate"`
	Format      string `json:"format"`
	Quality     string `json:"quality,omitempty"`
	UplinkBytes     int64  `json:"uplinkBytes"`
	DownBytes       int64  `json:"downlinkBytes"`
	LastUplinkSeq   int64  `json:"lastUplinkSeq,omitempty"`
	LastDownlinkSeq int64  `json:"lastDownlinkSeq,omitempty"`
	Chunks          int64  `json:"chunks"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
}

type CallRecordingService struct {
	logger *zap.Logger
	root   string
	mu     sync.Mutex
}

func NewCallRecordingService(logger *zap.Logger, root string) *CallRecordingService {
	return &CallRecordingService{logger: logger, root: root}
}

func (s *CallRecordingService) Start(ctx context.Context, meta CallRecordingMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if meta.ID == "" {
		return fmt.Errorf("recording id is empty")
	}
	if meta.StartedAt == 0 {
		meta.StartedAt = time.Now().Unix()
	}
	if meta.Format == "" {
		meta.Format = "pcm_s16le"
	}
	if meta.SampleRate == 0 {
		meta.SampleRate = 8000
	}
	meta.Status = "recording"

	dir, err := s.recordingDir(meta.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return s.saveMetaLocked(meta)
}

func (s *CallRecordingService) AppendChunk(ctx context.Context, recordID, direction string, seq int64, encoded string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if recordID == "" {
		return fmt.Errorf("recording id is empty")
	}
	if direction != "uplink" && direction != "downlink" {
		return fmt.Errorf("invalid recording direction: %s", direction)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return fmt.Errorf("decode recording chunk: %w", err)
	}
	if len(data) == 0 {
		return nil
	}

	meta, err := s.loadMetaLocked(recordID)
	if err != nil {
		return err
	}
	// Skip duplicate or out-of-order chunks for the same direction when seq is positive.
	if seq > 0 {
		if direction == "uplink" && meta.LastUplinkSeq > 0 && seq <= meta.LastUplinkSeq {
			return nil
		}
		if direction == "downlink" && meta.LastDownlinkSeq > 0 && seq <= meta.LastDownlinkSeq {
			return nil
		}
	}
	dir, err := s.recordingDir(recordID)
	if err != nil {
		return err
	}
	fileName := direction + ".pcm"
	path := filepath.Join(dir, fileName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}

	meta.Chunks++
	if direction == "uplink" {
		meta.UplinkBytes += int64(len(data))
		if seq > meta.LastUplinkSeq {
			meta.LastUplinkSeq = seq
		}
	} else {
		meta.DownBytes += int64(len(data))
		if seq > meta.LastDownlinkSeq {
			meta.LastDownlinkSeq = seq
		}
	}
	return s.saveMetaLocked(meta)
}

func (s *CallRecordingService) Finish(ctx context.Context, recordID string, endedAt int64, status string, errorMessage string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	meta, err := s.loadMetaLocked(recordID)
	if err != nil {
		return err
	}
	if endedAt == 0 {
		endedAt = time.Now().Unix()
	}
	if status == "" {
		status = "finished"
	}
	meta.EndedAt = endedAt
	meta.Status = status
	meta.Error = errorMessage
	if err := s.saveMetaLocked(meta); err != nil {
		return err
	}
	return nil
}

func (s *CallRecordingService) List(ctx context.Context) ([]CallRecordingMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.root)
	if os.IsNotExist(err) {
		return []CallRecordingMeta{}, nil
	}
	if err != nil {
		return nil, err
	}

	items := make([]CallRecordingMeta, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		meta, err := s.loadMetaLocked(entry.Name())
		if err != nil {
			s.logger.Warn("skip invalid recording metadata", zap.String("id", entry.Name()), zap.Error(err))
			continue
		}
		items = append(items, meta)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].StartedAt > items[j].StartedAt
	})
	return items, nil
}

func (s *CallRecordingService) FilePath(recordID, direction string) (string, error) {
	if direction != "uplink" && direction != "downlink" && direction != "mixed" {
		return "", fmt.Errorf("invalid recording direction: %s", direction)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dir, err := s.recordingDir(recordID)
	if err != nil {
		return "", err
	}
	if direction == "mixed" {
		if err := s.buildMixedLocked(recordID); err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, direction+".pcm"), nil
}

func (s *CallRecordingService) Delete(ctx context.Context, recordID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir, err := s.recordingDir(recordID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return fmt.Errorf("recording not found")
	}
	return os.RemoveAll(dir)
}

func (s *CallRecordingService) buildMixedLocked(recordID string) error {
	dir, err := s.recordingDir(recordID)
	if err != nil {
		return err
	}

	upPath := filepath.Join(dir, "uplink.pcm")
	downPath := filepath.Join(dir, "downlink.pcm")
	mixedPath := filepath.Join(dir, "mixed.pcm")

	upInfo, upStatErr := os.Stat(upPath)
	downInfo, downStatErr := os.Stat(downPath)
	if upStatErr != nil && downStatErr != nil {
		return fmt.Errorf("recording audio not found")
	}
	// Reuse cached mixed.pcm when it is at least as new as both source tracks.
	if mixedInfo, err := os.Stat(mixedPath); err == nil && mixedInfo.Size() > 0 {
		upFresh := upStatErr != nil || !upInfo.ModTime().After(mixedInfo.ModTime())
		downFresh := downStatErr != nil || !downInfo.ModTime().After(mixedInfo.ModTime())
		if upFresh && downFresh {
			return nil
		}
	}

	uplink, upErr := os.ReadFile(upPath)
	downlink, downErr := os.ReadFile(downPath)
	if upErr != nil && downErr != nil {
		return fmt.Errorf("recording audio not found")
	}

	mixed := mixPCM16LE(uplink, downlink)
	if len(mixed) == 0 {
		return fmt.Errorf("recording audio is empty")
	}
	return writeFileAtomic(mixedPath, mixed, 0600)
}

func mixPCM16LE(a, b []byte) []byte {
	maxLen := len(a)
	if len(b) > maxLen {
		maxLen = len(b)
	}
	maxLen -= maxLen % 2
	if maxLen <= 0 {
		return []byte{}
	}

	out := make([]byte, maxLen)
	for i := 0; i < maxLen; i += 2 {
		av, aok := pcmSample(a, i)
		bv, bok := pcmSample(b, i)
		var mixed int16
		switch {
		case aok && bok:
			mixed = int16((int32(av) + int32(bv)) / 2)
		case aok:
			mixed = av
		case bok:
			mixed = bv
		}
		out[i] = byte(mixed)
		out[i+1] = byte(uint16(mixed) >> 8)
	}
	return out
}

func pcmSample(data []byte, offset int) (int16, bool) {
	if offset+1 >= len(data) {
		return 0, false
	}
	value := uint16(data[offset]) | uint16(data[offset+1])<<8
	return int16(value), true
}

func (s *CallRecordingService) recordingDir(recordID string) (string, error) {
	if recordID == "" || recordID == "." || recordID == ".." ||
		strings.Contains(recordID, "..") || strings.ContainsAny(recordID, `/\`) ||
		filepath.Base(recordID) != recordID {
		return "", fmt.Errorf("invalid recording id")
	}
	rootAbs, err := filepath.Abs(s.root)
	if err != nil {
		return "", fmt.Errorf("invalid recording root: %w", err)
	}
	dirAbs, err := filepath.Abs(filepath.Join(rootAbs, recordID))
	if err != nil {
		return "", fmt.Errorf("invalid recording id")
	}
	rel, err := filepath.Rel(rootAbs, dirAbs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid recording id")
	}
	return dirAbs, nil
}

func (s *CallRecordingService) metaPath(recordID string) (string, error) {
	dir, err := s.recordingDir(recordID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "metadata.json"), nil
}

func (s *CallRecordingService) loadMetaLocked(recordID string) (CallRecordingMeta, error) {
	path, err := s.metaPath(recordID)
	if err != nil {
		return CallRecordingMeta{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return CallRecordingMeta{}, err
	}
	var meta CallRecordingMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return CallRecordingMeta{}, err
	}
	return meta, nil
}

func (s *CallRecordingService) saveMetaLocked(meta CallRecordingMeta) error {
	path, err := s.metaPath(meta.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
