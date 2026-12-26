package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"github.com/dushixiang/uart_sms_forwarder/internal/models"
	"github.com/dushixiang/uart_sms_forwarder/internal/repo"
	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, sqlErr := db.DB()
	if sqlErr == nil {
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	for _, p := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	} {
		if err := db.Exec(p).Error; err != nil {
			t.Fatalf("pragma %s: %v", p, err)
		}
	}
	if err := db.AutoMigrate(
		&models.Property{},
		&models.TextMessage{},
		&models.ScheduledTask{},
		&models.TaskRun{},
		&models.TaskRunItem{},
		&models.NotificationDelivery{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestIntegrationTaskRunMultiSIMNoOverwrite(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	taskRepo := repo.NewScheduledTaskRepo(db)
	runRepo := repo.NewTaskRunRepo(db)

	task := &models.ScheduledTask{
		ID:            "task-1",
		Name:          "keepalive",
		Enabled:       true,
		IntervalDays:  30,
		PhoneNumber:   "+447700900001",
		Content:       "hi",
		DeviceIDs:     []string{"giffgaff", "ctexcel"},
		LastRunStatus: models.LastRunStatusUnknown,
	}
	if err := taskRepo.Create(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}

	run := &models.TaskRun{
		ID:        "run-1",
		TaskID:    task.ID,
		Status:    models.LastRunStatusPending,
		Total:     2,
		Pending:   2,
		StartedAt: time.Now().UnixMilli(),
	}
	items := []models.TaskRunItem{
		{ID: "i1", RunID: "run-1", TaskID: task.ID, DeviceID: "giffgaff", DeviceName: "giffgaff", MsgID: "msg-a", Status: models.LastRunStatusPending},
		{ID: "i2", RunID: "run-1", TaskID: task.ID, DeviceID: "ctexcel", DeviceName: "CTExcel", MsgID: "msg-b", Status: models.LastRunStatusPending},
	}
	if err := runRepo.CreateRunWithItems(ctx, run, items); err != nil {
		t.Fatalf("CreateRunWithItems: %v", err)
	}

	// Card A fails first.
	updated, err := runRepo.UpdateItemStatusByMsgID(ctx, "msg-a", models.LastRunStatusFailed, "no signal")
	if err != nil || !updated {
		t.Fatalf("update msg-a: updated=%v err=%v", updated, err)
	}
	gotTask, _ := taskRepo.FindById(ctx, task.ID)
	if gotTask.LastRunStatus != models.LastRunStatusPending {
		t.Fatalf("expected pending while card B is pending, got %s", gotTask.LastRunStatus)
	}

	// Card B succeeds later — MUST yield partial_failed, NOT overwrite card A failure!
	updated, err = runRepo.UpdateItemStatusByMsgID(ctx, "msg-b", models.LastRunStatusSuccess, "")
	if err != nil || !updated {
		t.Fatalf("update msg-b: updated=%v err=%v", updated, err)
	}
	gotTask, _ = taskRepo.FindById(ctx, task.ID)
	if gotTask.LastRunStatus != models.LastRunStatusPartialFailed {
		t.Fatalf("expected partial_failed, got %s", gotTask.LastRunStatus)
	}

	// Verify selectDevicesForRetry only returns failed card A!
	sA := &SerialService{deviceID: "giffgaff"}
	sB := &SerialService{deviceID: "ctexcel"}
	sched := NewSchedulerService(zap.NewNop(), db, nil)
	retry := sched.selectDevicesForRetry(ctx, gotTask, []*SerialService{sA, sB})
	if len(retry) != 1 || retry[0].DeviceID() != "giffgaff" {
		t.Fatalf("expected retry only giffgaff, got %d devices", len(retry))
	}
}

func TestIntegrationNotificationOutboxDedupAndRetry(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	propSvc := NewPropertyService(zap.NewNop(), db)

	var hits atomic.Int32
	var shouldFail atomic.Bool
	shouldFail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if shouldFail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	channels := []models.NotificationChannelConfig{
		{
			Type:    "webhook",
			Enabled: true,
			Config: map[string]interface{}{
				"url":         srv.URL,
				"method":      "POST",
				"contentType": "application/json",
				"body":        `{"from":"{{from}}","content":"{{content}}"}`,
			},
		},
	}
	if err := propSvc.Set(ctx, PropertyIDNotificationChannels, "通知渠道配置", channels); err != nil {
		t.Fatalf("save channels: %v", err)
	}

	notifier := &Notifier{
		logger:           zap.NewNop(),
		httpClient:       srv.Client(),
		weComAPIBaseURL:  srv.URL,
		disableSSRFCheck: true,
		weComToken:       make(map[string]cachedWeComToken),
	}
	outbox := NewNotificationOutbox(zap.NewNop(), db, propSvc, notifier)

	msg := NotificationMessage{Type: "sms", DeviceName: "giffgaff", From: "+447700900001", Content: "OTP 123456", Timestamp: time.Now().Unix()}
	if err := outbox.Enqueue(ctx, "sms:evt-1", msg); err != nil {
		t.Fatalf("enqueue 1: %v", err)
	}
	// Duplicate enqueue with identical event key must be ignored.
	if err := outbox.Enqueue(ctx, "sms:evt-1", msg); err != nil {
		t.Fatalf("enqueue dup: %v", err)
	}

	var count int64
	db.Model(&models.NotificationDelivery{}).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 deduped delivery row, got %d", count)
	}

	// First attempt fails -> status stays pending with attempts=1 and future next_retry_at.
	outbox.processDue()
	var row models.NotificationDelivery
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if row.Status != models.NotificationDeliveryPending || row.Attempts != 1 || row.NextRetryAt <= time.Now().UnixMilli() {
		t.Fatalf("unexpected row after failure: %+v", row)
	}

	// Simulate retry window reached and upstream recovered.
	shouldFail.Store(false)
	db.Model(&models.NotificationDelivery{}).Where("id = ?", row.ID).Update("next_retry_at", time.Now().Add(-time.Second).UnixMilli())
	outbox.processDue()
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	if row.Status != models.NotificationDeliverySent || row.Attempts != 2 || hits.Load() != 2 {
		t.Fatalf("expected sent after 2 attempts, got status=%s attempts=%d hits=%d", row.Status, row.Attempts, hits.Load())
	}
}

func TestIntegrationTextMessageStatsAndSweep(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	msgRepo := repo.NewTextMessageRepo(db)
	svc := NewTextMessageService(zap.NewNop(), msgRepo)

	now := time.Now()
	yesterday := now.Add(-48 * time.Hour).UnixMilli()
	staleSending := now.Add(-10 * time.Minute).UnixMilli()
	freshSending := now.Add(-10 * time.Second).UnixMilli()

	rows := []*models.TextMessage{
		{ID: "m1", DeviceID: "giffgaff", DeviceName: "giffgaff", From: "+441234", Content: "old", Type: models.MessageTypeIncoming, Status: models.MessageStatusReceived, CreatedAt: yesterday},
		{ID: "m2", DeviceID: "giffgaff", DeviceName: "giffgaff", From: "+441234", Content: "today in", Type: models.MessageTypeIncoming, Status: models.MessageStatusReceived, CreatedAt: now.UnixMilli()},
		{ID: "m3", DeviceID: "ctexcel", DeviceName: "CTExcel", To: "+441234", Content: "stuck", Type: models.MessageTypeOutgoing, Status: models.MessageStatusSending, CreatedAt: staleSending},
		{ID: "m4", DeviceID: "ctexcel", DeviceName: "CTExcel", To: "+445678", Content: "fresh", Type: models.MessageTypeOutgoing, Status: models.MessageStatusSending, CreatedAt: freshSending},
	}
	for _, r := range rows {
		if err := svc.Save(ctx, r); err != nil {
			t.Fatalf("save %s: %v", r.ID, err)
		}
	}

	stats, err := svc.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if stats.TotalCount != 4 || stats.IncomingCount != 2 || stats.OutgoingCount != 2 || stats.TodayCount != 3 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Same peer across different SIMs must NOT merge into 1 conversation.
	convs, err := svc.GetConversations(ctx)
	if err != nil {
		t.Fatalf("GetConversations: %v", err)
	}
	if len(convs) != 3 {
		t.Fatalf("expected 3 conversations (2 SIMs for +441234 + 1 for +445678), got %d", len(convs))
	}

	// Sweep marks only stale m3 as failed; m4 remains sending.
	swept, err := svc.SweepStaleSendingMessages(ctx, 5*time.Minute)
	if err != nil || swept != 1 {
		t.Fatalf("SweepStaleSendingMessages: swept=%d err=%v", swept, err)
	}
	var m3, m4 models.TextMessage
	_ = db.First(&m3, "id = ?", "m3").Error
	_ = db.First(&m4, "id = ?", "m4").Error
	if m3.Status != models.MessageStatusFailed || m4.Status != models.MessageStatusSending {
		t.Fatalf("unexpected statuses after sweep: m3=%s m4=%s", m3.Status, m4.Status)
	}
}

func TestIntegrationOriginalMainLuaV106CompatibilityAndGetStatusRace(t *testing.T) {
	db := openTestDB(t)
	msgRepo := repo.NewTextMessageRepo(db)
	textSvc := NewTextMessageService(zap.NewNop(), msgRepo)
	propSvc := NewPropertyService(zap.NewNop(), db)
	notifier := NewNotifier(zap.NewNop())

	serialSvc := newSerialService(
		zap.NewNop(),
		config.SerialConfig{},
		textSvc,
		notifier,
		propSvc,
		config.DeviceAlertConfig{Enabled: false},
		"giffgaff",
		"giffgaff",
		"",
		true,
		NewCallRecordingService(zap.NewNop(), t.TempDir()),
	)
	serialSvc.notificationOutbox = NewNotificationOutbox(zap.NewNop(), db, propSvc, notifier)

	// Exact frames emitted by untouched main.lua v1.0.6:
	frames := []string{
		`SMS_START:{"type":"system_ready","project":"uart_sms_forwarder","version":"1.0.6","data_disabled":true}:SMS_END`,
		`SMS_START:{"type":"heartbeat","rssi":-70,"signal_level":25,"signal_desc":"强","net_reg":true,"flymode":false,"sim_ready":true,"mem":512}:SMS_END`,
		`SMS_START:{"type":"status_response","timestamp":1760000000,"mem_kb":480,"version":"1.0.6","mobile":{"sim_ready":true,"iccid":"8944110000000000001","imsi":"234100000000001","csq":24,"rssi":-65,"rsrp":-95,"rsrq":-10,"is_registered":true,"flymode":false}}:SMS_END`,
		`SMS_START:{"type":"incoming_sms","timestamp":1760000001,"from":"+447700900123","content":"hello from v1.0.6"}:SMS_END`,
		`SMS_START:{"type":"call_record_error","timestamp":1760000002,"error":"voice init retry"}:SMS_END`,
	}
	for _, f := range frames {
		serialSvc.processReceivedData(f)
	}

	// Verify incoming SMS was persisted cleanly.
	var msgs []models.TextMessage
	if err := db.Find(&msgs).Error; err != nil {
		t.Fatalf("find msgs: %v", err)
	}
	if len(msgs) != 1 || msgs[0].From != "+447700900123" || msgs[0].Content != "hello from v1.0.6" {
		t.Fatalf("unexpected persisted SMS: %+v", msgs)
	}

	// Stress concurrent GetStatus() + status_response writes (regression test for pointer race).
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				st, err := serialSvc.GetStatus()
				if err != nil || st == nil {
					t.Errorf("GetStatus failed: %v", err)
					return
				}
				_ = st.Connected
				_ = st.PortName
				_ = st.Flymode
			}
		}()
	}
	for j := 0; j < 100; j++ {
		raw, _ := json.Marshal(map[string]any{
			"type":      "status_response",
			"timestamp": 1760000000 + j,
			"mem_kb":    480 + (j % 10),
			"version":   "1.0.6",
			"mobile": map[string]any{
				"sim_ready":     true,
				"is_registered": true,
				"imsi":          "234100000000001",
			},
		})
		serialSvc.processReceivedData("SMS_START:" + string(raw) + ":SMS_END")
	}
	wg.Wait()
}
