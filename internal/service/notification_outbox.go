package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	outboxDefaultMaxAttempts = 5
	outboxPollInterval       = 5 * time.Second
	outboxBatchSize          = 20
)

// NotificationOutbox persists outgoing notifications for deduped, bounded-retry delivery.
type NotificationOutbox struct {
	logger          *zap.Logger
	db              *gorm.DB
	propertyService *PropertyService
	notifier        *Notifier

	triggerCh chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

func NewNotificationOutbox(logger *zap.Logger, db *gorm.DB, propertyService *PropertyService, notifier *Notifier) *NotificationOutbox {
	ctx, cancel := context.WithCancel(context.Background())
	return &NotificationOutbox{
		logger:          logger,
		db:              db,
		propertyService: propertyService,
		notifier:        notifier,
		triggerCh:       make(chan struct{}, 1),
		ctx:             ctx,
		cancel:          cancel,
	}
}

func (o *NotificationOutbox) Start() {
	o.wg.Add(1)
	go func() {
		defer o.wg.Done()
		ticker := time.NewTicker(outboxPollInterval)
		defer ticker.Stop()

		o.processDue()
		for {
			select {
			case <-o.ctx.Done():
				return
			case <-o.triggerCh:
				o.processDue()
			case <-ticker.C:
				o.processDue()
			}
		}
	}()
}

func (o *NotificationOutbox) Stop() {
	o.cancel()
	o.wg.Wait()
}

// Enqueue writes one delivery row per enabled channel using dedupKey+channelType.
func (o *NotificationOutbox) Enqueue(ctx context.Context, eventKey string, msg NotificationMessage) error {
	channels, err := o.propertyService.GetNotificationChannelConfigs(ctx)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	now := time.Now().UnixMilli()
	enqueued := 0
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		row := models.NotificationDelivery{
			ID:          uuid.NewString(),
			DedupKey:    fmt.Sprintf("%s:%s", eventKey, ch.Type),
			ChannelType: ch.Type,
			PayloadJSON: string(payload),
			Status:      models.NotificationDeliveryPending,
			Attempts:    0,
			MaxAttempts: outboxDefaultMaxAttempts,
			NextRetryAt: now,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		res := o.db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "dedup_key"}},
			DoNothing: true,
		}).Create(&row)
		if res.Error != nil {
			o.logger.Error("enqueue notification delivery failed",
				zap.String("channel", ch.Type),
				zap.Error(res.Error))
			continue
		}
		if res.RowsAffected > 0 {
			enqueued++
		}
	}
	if enqueued > 0 {
		select {
		case o.triggerCh <- struct{}{}:
		default:
		}
	}
	return nil
}

func (o *NotificationOutbox) processDue() {
	now := time.Now().UnixMilli()
	var due []models.NotificationDelivery
	if err := o.db.WithContext(o.ctx).
		Where("status = ? AND next_retry_at <= ?", models.NotificationDeliveryPending, now).
		Order("next_retry_at ASC").
		Limit(outboxBatchSize).
		Find(&due).Error; err != nil {
		o.logger.Error("query due notifications failed", zap.Error(err))
		return
	}
	if len(due) == 0 {
		return
	}

	channels, err := o.propertyService.GetNotificationChannelConfigs(o.ctx)
	if err != nil {
		o.logger.Error("load notification channels failed", zap.Error(err))
		return
	}
	channelMap := make(map[string]models.NotificationChannelConfig, len(channels))
	for _, ch := range channels {
		channelMap[ch.Type] = ch
	}

	for _, row := range due {
		if o.ctx.Err() != nil {
			return
		}
		o.deliverOne(row, channelMap)
	}
}

func (o *NotificationOutbox) deliverOne(row models.NotificationDelivery, channelMap map[string]models.NotificationChannelConfig) {
	ch, ok := channelMap[row.ChannelType]
	if !ok || !ch.Enabled {
		_ = o.db.WithContext(o.ctx).Model(&models.NotificationDelivery{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
			"status":     models.NotificationDeliveryFailed,
			"last_error": "channel disabled or missing",
			"updated_at": time.Now().UnixMilli(),
		}).Error
		return
	}

	var msg NotificationMessage
	if err := json.Unmarshal([]byte(row.PayloadJSON), &msg); err != nil {
		_ = o.db.WithContext(o.ctx).Model(&models.NotificationDelivery{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
			"status":     models.NotificationDeliveryFailed,
			"last_error": "invalid payload",
			"updated_at": time.Now().UnixMilli(),
		}).Error
		return
	}

	sendErr := o.dispatchChannelSafe(ch, msg)
	now := time.Now().UnixMilli()
	if sendErr == nil {
		_ = o.db.WithContext(o.ctx).Model(&models.NotificationDelivery{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
			"status":     models.NotificationDeliverySent,
			"attempts":   row.Attempts + 1,
			"last_error": "",
			"updated_at": now,
		}).Error
		o.logger.Info("通知投递成功", zap.String("channel", row.ChannelType), zap.String("delivery_id", row.ID))
		return
	}

	attempts := row.Attempts + 1
	status := models.NotificationDeliveryPending
	nextRetry := now + backoffDuration(attempts).Milliseconds()
	if attempts >= row.MaxAttempts {
		status = models.NotificationDeliveryFailed
	}
	_ = o.db.WithContext(o.ctx).Model(&models.NotificationDelivery{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
		"status":        status,
		"attempts":      attempts,
		"next_retry_at": nextRetry,
		"last_error":    truncateForLog(sendErr.Error(), 300),
		"updated_at":    now,
	}).Error
	o.logger.Error("通知投递失败",
		zap.String("channel", row.ChannelType),
		zap.String("delivery_id", row.ID),
		zap.Int("attempts", attempts),
		zap.Error(sendErr))
}

func (o *NotificationOutbox) dispatchChannelSafe(ch models.NotificationChannelConfig, msg NotificationMessage) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("notification panic: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(o.ctx, 15*time.Second)
	defer cancel()

	message := msg.String()
	switch ch.Type {
	case "dingtalk":
		return o.notifier.SendDingTalkByConfig(ctx, ch.Config, message)
	case "wecom":
		return o.notifier.SendWeComByConfig(ctx, ch.Config, message)
	case "feishu":
		return o.notifier.SendFeishuByConfig(ctx, ch.Config, message)
	case "webhook":
		return o.notifier.SendWebhookByConfig(ctx, ch.Config, msg)
	case "email":
		return o.notifier.SendEmail(ctx, ch.Config, msg)
	case "telegram":
		return o.notifier.SendTelegramByConfig(ctx, ch.Config, message)
	default:
		return fmt.Errorf("unsupported notification channel: %s", ch.Type)
	}
}

func backoffDuration(attempt int) time.Duration {
	if attempt <= 0 {
		return 10 * time.Second
	}
	d := 10 * time.Second << (attempt - 1)
	if d > 10*time.Minute {
		return 10 * time.Minute
	}
	return d
}
