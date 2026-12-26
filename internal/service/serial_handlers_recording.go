package service

import (
	"context"
	"encoding/json"

	"go.uber.org/zap"
)

type callRecordStartedMessage struct {
	RecordID   string `json:"record_id"`
	From       string `json:"from"`
	Timestamp  int64  `json:"timestamp"`
	SampleRate int    `json:"sample_rate"`
	Format     string `json:"format"`
	Quality    string `json:"quality"`
}

type callRecordChunkMessage struct {
	RecordID  string `json:"record_id"`
	Direction string `json:"direction"`
	Seq       int64  `json:"seq"`
	Data      string `json:"data"`
}

type callRecordFinishedMessage struct {
	RecordID  string `json:"record_id"`
	Timestamp int64  `json:"timestamp"`
	Status    string `json:"status"`
	Error     string `json:"error"`
}

func (s *SerialService) handleCallRecordStarted(msg *ParsedMessage) {
	var data callRecordStartedMessage
	if err := json.Unmarshal([]byte(msg.JSON), &data); err != nil {
		s.logger.Error("call recording start message parse failed", zap.Error(err))
		return
	}

	meta := CallRecordingMeta{
		ID:         s.recordingID(data.RecordID),
		DeviceID:   s.deviceID,
		DeviceName: s.deviceName,
		From:       data.From,
		StartedAt:  data.Timestamp,
		SampleRate: data.SampleRate,
		Format:     data.Format,
		Quality:    data.Quality,
	}
	if err := s.recordingService.Start(context.Background(), meta); err != nil {
		s.logger.Error("start call recording failed", zap.String("record_id", data.RecordID), zap.Error(err))
		return
	}
	s.logger.Info("call recording started", zap.String("record_id", data.RecordID), zap.String("from", maskPhone(data.From)))
}

func (s *SerialService) handleCallRecordChunk(msg *ParsedMessage) {
	var data callRecordChunkMessage
	if err := json.Unmarshal([]byte(msg.JSON), &data); err != nil {
		s.logger.Error("call recording chunk message parse failed", zap.Error(err))
		return
	}
	if err := s.recordingService.AppendChunk(context.Background(), s.recordingID(data.RecordID), data.Direction, data.Seq, data.Data); err != nil {
		s.logger.Error("append call recording chunk failed", zap.String("record_id", data.RecordID), zap.String("direction", data.Direction), zap.Int64("seq", data.Seq), zap.Error(err))
	}
}

func (s *SerialService) handleCallRecordFinished(msg *ParsedMessage) {
	var data callRecordFinishedMessage
	if err := json.Unmarshal([]byte(msg.JSON), &data); err != nil {
		s.logger.Error("call recording finish message parse failed", zap.Error(err))
		return
	}
	status := data.Status
	if status == "" {
		status = "finished"
	}
	if err := s.recordingService.Finish(context.Background(), s.recordingID(data.RecordID), data.Timestamp, status, data.Error); err != nil {
		s.logger.Error("finish call recording failed", zap.String("record_id", data.RecordID), zap.Error(err))
		return
	}
	s.logger.Info("call recording finished", zap.String("record_id", data.RecordID), zap.String("status", status))
}

func (s *SerialService) handleCallRecordError(msg *ParsedMessage) {
	var data callRecordFinishedMessage
	if err := json.Unmarshal([]byte(msg.JSON), &data); err != nil {
		s.logger.Error("call recording error message parse failed", zap.Error(err))
		return
	}
	if data.RecordID == "" {
		s.logger.Error("call recording error without record_id", zap.String("device_id", s.deviceID), zap.String("error", data.Error))
		return
	}
	if err := s.recordingService.Finish(context.Background(), s.recordingID(data.RecordID), data.Timestamp, "error", data.Error); err != nil {
		s.logger.Error("mark call recording error failed", zap.String("record_id", data.RecordID), zap.Error(err))
	}
}
