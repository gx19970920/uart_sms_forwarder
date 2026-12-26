package service

import (
	"context"
	"testing"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
)

func TestDeviceAlertIgnoresFlymode(t *testing.T) {
	events := make(chan deviceAlertEvent, 2)
	svc := newDeviceAlertServiceForTest(config.DeviceAlertConfig{Enabled: true}, func(_ context.Context, event deviceAlertEvent) {
		events <- event
	})
	now := time.Now()
	s := statusWithNetwork(true, false, "234331234567890")
	s.Flymode = true

	svc.ObserveStatus(s, now)
	svc.ObserveStatus(s, now.Add(10*time.Second))
	svc.ObserveStatus(s, now.Add(20*time.Second))
	assertNoDeviceAlert(t, events)
}
