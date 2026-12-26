package models

type NotificationDeliveryStatus string

const (
	NotificationDeliveryPending NotificationDeliveryStatus = "pending"
	NotificationDeliverySent    NotificationDeliveryStatus = "sent"
	NotificationDeliveryFailed  NotificationDeliveryStatus = "failed"
)

// NotificationDelivery 通知发件箱记录（支持去重与限次退避重试）
type NotificationDelivery struct {
	ID          string                     `gorm:"primaryKey" json:"id"`
	DedupKey    string                     `gorm:"uniqueIndex;not null" json:"dedupKey"`
	ChannelType string                     `gorm:"index;not null" json:"channelType"`
	PayloadJSON string                     `gorm:"type:text;not null" json:"payloadJson"`
	Status      NotificationDeliveryStatus `gorm:"index;not null" json:"status"`
	Attempts    int                        `json:"attempts"`
	MaxAttempts int                        `json:"maxAttempts"`
	NextRetryAt int64                      `gorm:"index" json:"nextRetryAt"`
	LastError   string                     `gorm:"type:text" json:"lastError"`
	CreatedAt   int64                      `gorm:"autoCreateTime:milli" json:"createdAt"`
	UpdatedAt   int64                      `gorm:"autoUpdateTime:milli" json:"updatedAt"`
}

func (NotificationDelivery) TableName() string {
	return "notification_deliveries"
}
