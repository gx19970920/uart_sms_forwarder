package models

type LastRunStatus string

const (
	LastRunStatusUnknown       LastRunStatus = "unknown"
	LastRunStatusPending       LastRunStatus = "pending"
	LastRunStatusSuccess       LastRunStatus = "success"
	LastRunStatusPartialFailed LastRunStatus = "partial_failed"
	LastRunStatusFailed        LastRunStatus = "failed"
)

// ScheduledTask 定时任务
type ScheduledTask struct {
	ID           string   `gorm:"primaryKey" json:"id"`                                    // UUID
	Name         string   `json:"name"`                                                    // 任务名称
	Enabled      bool     `gorm:"index" json:"enabled"`                                    // 是否启用
	IntervalDays int      `json:"intervalDays"`                                            // 执行间隔天数，例如 90 表示每90天执行一次
	PhoneNumber  string   `json:"phoneNumber"`                                             // 目标手机号
	Content      string   `gorm:"type:text" json:"content"`                                // 短信内容
	DeviceIDs    []string `gorm:"serializer:json;type:text;default:'[]'" json:"deviceIds"` // 执行任务的 SIM 设备
	CreatedAt    int64    `json:"createdAt" gorm:"autoCreateTime:milli"`                   // 创建时间（时间戳毫秒）
	UpdatedAt    int64    `json:"updatedAt" gorm:"autoUpdateTime:milli"`                   // 更新时间（时间戳毫秒）

	LastMsgId     string        `json:"lastMsgId"`     // 上次发送的短信ID（逗号分隔，保留兼容）
	LastRunAt     int64         `json:"lastRunAt"`     // 上次执行时间（时间戳毫秒）
	LastRunStatus LastRunStatus `json:"lastRunStatus"` // 上次执行汇总状态
}

func (ScheduledTask) TableName() string {
	return "scheduled_tasks"
}

// TaskRun 定时任务单次批次执行记录
type TaskRun struct {
	ID        string        `gorm:"primaryKey" json:"id"`
	TaskID    string        `gorm:"index;not null" json:"taskId"`
	Status    LastRunStatus `gorm:"index;not null" json:"status"`
	Total     int           `json:"total"`
	Succeeded int           `json:"succeeded"`
	Failed    int           `json:"failed"`
	Pending   int           `json:"pending"`
	StartedAt int64         `gorm:"index" json:"startedAt"`
	UpdatedAt int64         `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (TaskRun) TableName() string {
	return "task_runs"
}

// TaskRunItem 批次内每张 SIM 卡的独立执行记录
type TaskRunItem struct {
	ID         string        `gorm:"primaryKey" json:"id"`
	RunID      string        `gorm:"index;not null" json:"runId"`
	TaskID     string        `gorm:"index;not null" json:"taskId"`
	DeviceID   string        `gorm:"index;not null" json:"deviceId"`
	DeviceName string        `json:"deviceName"`
	MsgID      string        `gorm:"index" json:"msgId"`
	Status     LastRunStatus `gorm:"index;not null" json:"status"`
	ErrorMsg   string        `gorm:"type:text" json:"errorMsg"`
	UpdatedAt  int64         `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (TaskRunItem) TableName() string {
	return "task_run_items"
}
