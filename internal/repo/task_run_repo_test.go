package repo

import (
	"testing"

	"github.com/dushixiang/uart_sms_forwarder/internal/models"
)

func TestAggregateTaskRunItems(t *testing.T) {
	// One failed card + one succeeded card MUST yield partial_failed regardless of order.
	items := []models.TaskRunItem{
		{DeviceID: "giffgaff", Status: models.LastRunStatusFailed},
		{DeviceID: "ctexcel", Status: models.LastRunStatusSuccess},
	}
	status, okCount, failCount, pendCount := AggregateTaskRunItems(items)
	if status != models.LastRunStatusPartialFailed || okCount != 1 || failCount != 1 || pendCount != 0 {
		t.Fatalf("got (%s, %d, %d, %d)", status, okCount, failCount, pendCount)
	}

	// Reversed order must yield the exact same result.
	items[0], items[1] = items[1], items[0]
	status, _, _, _ = AggregateTaskRunItems(items)
	if status != models.LastRunStatusPartialFailed {
		t.Fatalf("expected partial_failed when success arrives after failure, got %s", status)
	}

	// Pending card keeps run pending until all receipts settle.
	items = append(items, models.TaskRunItem{DeviceID: "sim3", Status: models.LastRunStatusPending})
	status, _, _, pendCount = AggregateTaskRunItems(items)
	if status != models.LastRunStatusPending || pendCount != 1 {
		t.Fatalf("expected pending, got %s (%d pending)", status, pendCount)
	}

	// All succeeded.
	status, _, _, _ = AggregateTaskRunItems([]models.TaskRunItem{
		{Status: models.LastRunStatusSuccess},
		{Status: models.LastRunStatusSuccess},
	})
	if status != models.LastRunStatusSuccess {
		t.Fatalf("expected success, got %s", status)
	}

	// All failed.
	status, _, _, _ = AggregateTaskRunItems([]models.TaskRunItem{
		{Status: models.LastRunStatusFailed},
	})
	if status != models.LastRunStatusFailed {
		t.Fatalf("expected failed, got %s", status)
	}
}
