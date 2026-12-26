package repo

import (
	"context"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/internal/models"
	"gorm.io/gorm"
)

type TaskRunRepo struct {
	db *gorm.DB
}

func NewTaskRunRepo(db *gorm.DB) *TaskRunRepo {
	return &TaskRunRepo{db: db}
}

func (r *TaskRunRepo) CreateRunWithItems(ctx context.Context, run *models.TaskRun, items []models.TaskRunItem) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(run).Error; err != nil {
			return err
		}
		if len(items) > 0 {
			if err := tx.Create(&items).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateItemStatusByMsgID updates the exact per-SIM item matching msgID, then
// recomputes the parent TaskRun and ScheduledTask.LastRunStatus atomically.
func (r *TaskRunRepo) UpdateItemStatusByMsgID(ctx context.Context, msgID string, status models.LastRunStatus, errMsg string) (updated bool, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item models.TaskRunItem
		findErr := tx.Where("msg_id = ?", msgID).Order("updated_at DESC").First(&item).Error
		if findErr != nil {
			if findErr == gorm.ErrRecordNotFound {
				return nil
			}
			return findErr
		}
		now := time.Now().UnixMilli()
		if err := tx.Model(&models.TaskRunItem{}).Where("id = ?", item.ID).Updates(map[string]interface{}{
			"status":     status,
			"error_msg":  errMsg,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		updated = true

		var items []models.TaskRunItem
		if err := tx.Where("run_id = ?", item.RunID).Find(&items).Error; err != nil {
			return err
		}
		aggStatus, succeeded, failed, pending := AggregateTaskRunItems(items)
		if err := tx.Model(&models.TaskRun{}).Where("id = ?", item.RunID).Updates(map[string]interface{}{
			"status":     aggStatus,
			"succeeded":  succeeded,
			"failed":     failed,
			"pending":    pending,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		return tx.Model(&models.ScheduledTask{}).Where("id = ?", item.TaskID).Updates(map[string]interface{}{
			"last_run_status": aggStatus,
			"updated_at":      now,
		}).Error
	})
	return updated, err
}

func (r *TaskRunRepo) GetLatestRunWithItems(ctx context.Context, taskID string) (*models.TaskRun, []models.TaskRunItem, error) {
	var run models.TaskRun
	if err := r.db.WithContext(ctx).Where("task_id = ?", taskID).Order("started_at DESC").First(&run).Error; err != nil {
		return nil, nil, err
	}
	var items []models.TaskRunItem
	if err := r.db.WithContext(ctx).Where("run_id = ?", run.ID).Find(&items).Error; err != nil {
		return nil, nil, err
	}
	return &run, items, nil
}

// AggregateTaskRunItems computes the batch status without allowing a late
// success to overwrite another card's failure.
func AggregateTaskRunItems(items []models.TaskRunItem) (status models.LastRunStatus, succeeded, failed, pending int) {
	for _, it := range items {
		switch it.Status {
		case models.LastRunStatusSuccess:
			succeeded++
		case models.LastRunStatusFailed:
			failed++
		default:
			pending++
		}
	}
	switch {
	case len(items) == 0:
		return models.LastRunStatusUnknown, 0, 0, 0
	case pending > 0:
		return models.LastRunStatusPending, succeeded, failed, pending
	case failed == 0 && succeeded > 0:
		return models.LastRunStatusSuccess, succeeded, failed, pending
	case failed > 0 && succeeded > 0:
		return models.LastRunStatusPartialFailed, succeeded, failed, pending
	default:
		return models.LastRunStatusFailed, succeeded, failed, pending
	}
}
