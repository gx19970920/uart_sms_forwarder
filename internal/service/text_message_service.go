package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/internal/models"
	"github.com/dushixiang/uart_sms_forwarder/internal/repo"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// TextMessageService 短信服务
type TextMessageService struct {
	repo   *repo.TextMessageRepo
	logger *zap.Logger
}

// NewTextMessageService 创建短信服务实例
func NewTextMessageService(logger *zap.Logger, repo *repo.TextMessageRepo) *TextMessageService {
	return &TextMessageService{
		repo:   repo,
		logger: logger,
	}
}

// Stats 统计信息
type Stats struct {
	TotalCount    int64 `json:"totalCount"`
	IncomingCount int64 `json:"incomingCount"`
	OutgoingCount int64 `json:"outgoingCount"`
	TodayCount    int64 `json:"todayCount"`
}

// Conversation 会话信息
type Conversation struct {
	DeviceID     string              `json:"deviceId"`
	DeviceName   string              `json:"deviceName"`
	Peer         string              `json:"peer"`         // 对方号码
	LastMessage  *models.TextMessage `json:"lastMessage"`  // 最后一条消息
	MessageCount int64               `json:"messageCount"` // 消息总数
	UnreadCount  int64               `json:"unreadCount"`  // 未读数量（暂时为0）
}

// Save 保存短信记录
func (s *TextMessageService) Save(ctx context.Context, msg *models.TextMessage) error {
	if err := s.repo.Save(ctx, msg); err != nil {
		s.logger.Error("保存短信记录失败", zap.Error(err), zap.String("id", msg.ID))
		return fmt.Errorf("保存短信记录失败: %w", err)
	}
	return nil
}

// Get 获取单条短信记录
func (s *TextMessageService) Get(ctx context.Context, id string) (*models.TextMessage, error) {
	msg, err := s.repo.FindById(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("短信记录不存在")
		}
		s.logger.Error("获取短信记录失败", zap.Error(err), zap.String("id", id))
		return nil, fmt.Errorf("获取短信记录失败: %w", err)
	}
	return &msg, nil
}

// Delete 删除单条短信记录
func (s *TextMessageService) Delete(ctx context.Context, id string) error {
	if err := s.repo.DeleteById(ctx, id); err != nil {
		s.logger.Error("删除短信记录失败", zap.Error(err), zap.String("id", id))
		return fmt.Errorf("删除短信记录失败: %w", err)
	}
	s.logger.Info("删除短信记录成功", zap.String("id", id))
	return nil
}

// Clear 清空所有短信记录
func (s *TextMessageService) Clear(ctx context.Context) error {
	db := s.repo.GetDB(ctx)
	if err := db.Where("1 = 1").Delete(&models.TextMessage{}).Error; err != nil {
		s.logger.Error("清空短信记录失败", zap.Error(err))
		return fmt.Errorf("清空短信记录失败: %w", err)
	}
	s.logger.Info("清空短信记录成功")
	return nil
}

// GetStats 获取统计信息（单次条件聚合查询，使用本地时区今日零点）
func (s *TextMessageService) GetStats(ctx context.Context) (*Stats, error) {
	db := s.repo.GetDB(ctx)
	now := time.Now().In(notificationLocation())
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()

	var row struct {
		TotalCount    int64
		IncomingCount int64
		OutgoingCount int64
		TodayCount    int64
	}
	err := db.Model(&models.TextMessage{}).
		Select(
			"COUNT(*) AS total_count, "+
				"COALESCE(SUM(CASE WHEN type = ? THEN 1 ELSE 0 END), 0) AS incoming_count, "+
				"COALESCE(SUM(CASE WHEN type = ? THEN 1 ELSE 0 END), 0) AS outgoing_count, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS today_count",
			models.MessageTypeIncoming,
			models.MessageTypeOutgoing,
			todayStart,
		).
		Scan(&row).Error
	if err != nil {
		return nil, fmt.Errorf("统计短信数量失败: %w", err)
	}
	return &Stats{
		TotalCount:    row.TotalCount,
		IncomingCount: row.IncomingCount,
		OutgoingCount: row.OutgoingCount,
		TodayCount:    row.TodayCount,
	}, nil
}

// SweepStaleSendingMessages marks outgoing SMS stuck in "sending" beyond maxAge as failed.
func (s *TextMessageService) SweepStaleSendingMessages(ctx context.Context, maxAge time.Duration) (int64, error) {
	if maxAge <= 0 {
		maxAge = 5 * time.Minute
	}
	cutoff := time.Now().Add(-maxAge).UnixMilli()
	res := s.repo.GetDB(ctx).Model(&models.TextMessage{}).
		Where("status = ? AND created_at < ?", models.MessageStatusSending, cutoff).
		Updates(map[string]interface{}{
			"status":     models.MessageStatusFailed,
			"updated_at": time.Now().UnixMilli(),
		})
	return res.RowsAffected, res.Error
}

func (s *TextMessageService) UpdateStatusById(ctx context.Context, id string, status models.MessageStatus) error {
	return s.repo.UpdateColumnsById(ctx, id, map[string]interface{}{
		"status":     status,
		"updated_at": time.Now().UnixMilli(),
	})
}

// GetConversations 获取会话列表（按对方号码与 SIM 卡分组）
func (s *TextMessageService) GetConversations(ctx context.Context) ([]*Conversation, error) {
	db := s.repo.GetDB(ctx)

	var messages []models.TextMessage
	if err := db.Order("created_at DESC").Find(&messages).Error; err != nil {
		s.logger.Error("获取短信记录失败", zap.Error(err))
		return nil, fmt.Errorf("获取短信记录失败: %w", err)
	}

	// Group by SIM card and peer so the same contact never merges across cards.
	conversationMap := make(map[string]*Conversation)
	for i := range messages {
		msg := &messages[i]

		var peer string
		if msg.Type == models.MessageTypeIncoming {
			peer = msg.From
		} else {
			peer = msg.To
		}
		if peer == "" {
			continue
		}

		deviceID := strings.TrimSpace(msg.DeviceID)
		conversationKey := deviceID + "\x00" + peer

		if _, exists := conversationMap[conversationKey]; !exists {
			conversationMap[conversationKey] = &Conversation{
				DeviceID:     deviceID,
				DeviceName:   strings.TrimSpace(msg.DeviceName),
				Peer:         peer,
				LastMessage:  msg,
				MessageCount: 0,
				UnreadCount:  0,
			}
		}

		conversationMap[conversationKey].MessageCount++
		if msg.CreatedAt > conversationMap[conversationKey].LastMessage.CreatedAt {
			conversationMap[conversationKey].LastMessage = msg
		}
	}

	conversations := make([]*Conversation, 0, len(conversationMap))
	for _, conv := range conversationMap {
		conversations = append(conversations, conv)
	}
	sort.Slice(conversations, func(i, j int) bool {
		return conversations[i].LastMessage.CreatedAt > conversations[j].LastMessage.CreatedAt
	})

	return conversations, nil
}

// GetConversationMessages 获取指定会话的所有消息
func (s *TextMessageService) GetConversationMessages(ctx context.Context, peer, deviceID string) ([]models.TextMessage, error) {
	db := s.repo.GetDB(ctx)

	var messages []models.TextMessage
	query := db.Where("(type = ? AND \"from\" = ?) OR (type = ? AND \"to\" = ?)",
		models.MessageTypeIncoming, peer,
		models.MessageTypeOutgoing, peer,
	)
	if strings.TrimSpace(deviceID) != "" {
		query = query.Where("device_id = ?", deviceID)
	}
	if err := query.Order("created_at ASC").Find(&messages).Error; err != nil {
		s.logger.Error("获取会话消息失败", zap.Error(err), zap.String("peer", maskPhone(peer)))
		return nil, fmt.Errorf("获取会话消息失败: %w", err)
	}

	return messages, nil
}

// DeleteConversation 删除整个会话（与某个联系人的所有消息）
func (s *TextMessageService) DeleteConversation(ctx context.Context, peer, deviceID string) error {
	db := s.repo.GetDB(ctx)

	query := db.Where("(type = ? AND \"from\" = ?) OR (type = ? AND \"to\" = ?)",
		models.MessageTypeIncoming, peer,
		models.MessageTypeOutgoing, peer,
	)
	if strings.TrimSpace(deviceID) != "" {
		query = query.Where("device_id = ?", deviceID)
	}
	result := query.Delete(&models.TextMessage{})
	if result.Error != nil {
		s.logger.Error("删除会话失败", zap.Error(result.Error), zap.String("peer", maskPhone(peer)))
		return fmt.Errorf("删除会话失败: %w", result.Error)
	}

	s.logger.Info("删除会话成功", zap.String("peer", maskPhone(peer)), zap.Int64("deleted_count", result.RowsAffected))
	return nil
}
