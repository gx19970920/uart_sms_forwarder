package service

import (
	"context"
	"testing"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
)

func TestDeviceAlertServiceDeviceOfflineTransition(t *testing.T) {
	events := make(chan deviceAlertEvent, 4)
	service := newDeviceAlertServiceForTest(config.DeviceAlertConfig{Enabled: true}, func(_ context.Context, event deviceAlertEvent) {
		events <- event
	})

	service.ObserveConnection(false, "/dev/ttyACM2")
	assertNoDeviceAlert(t, events)

	service.ObserveConnection(true, "/dev/ttyACM2")
	assertNoDeviceAlert(t, events)
	service.ObserveConnection(false, "/dev/ttyACM2")
	assertDeviceAlertKind(t, events, deviceAlertDeviceOffline)

	service.ObserveConnection(false, "/dev/ttyACM2")
	assertNoDeviceAlert(t, events)

	service.ObserveConnection(true, "/dev/ttyACM2")
	assertDeviceAlertKind(t, events, deviceAlertDeviceRecovered)
	service.ObserveConnection(false, "/dev/ttyACM2")
	assertDeviceAlertKind(t, events, deviceAlertDeviceOffline)
}

func TestDeviceAlertServiceMobileNetworkTransitionAndTimeout(t *testing.T) {
	events := make(chan deviceAlertEvent, 5)
	service := newDeviceAlertServiceForTest(config.DeviceAlertConfig{
		Enabled:                     true,
		NetworkStatusTimeoutSeconds: 45,
	}, func(_ context.Context, event deviceAlertEvent) {
		events <- event
	})
	now := time.Date(2026, time.August, 1, 10, 0, 0, 0, time.FixedZone("CST", 8*60*60))

	service.ObserveStatus(statusWithNetwork(true, true, "234331234567890"), now)
	assertNoDeviceAlert(t, events)

	service.ObserveStatus(statusWithNetwork(true, false, "234331234567890"), now.Add(time.Second))
	assertNoDeviceAlert(t, events)

	service.ObserveStatus(statusWithNetwork(true, true, "234331234567890"), now.Add(2*time.Second))
	assertNoDeviceAlert(t, events)

	service.ObserveStatus(statusWithNetwork(true, false, "234331234567890"), now.Add(10*time.Second))
	assertNoDeviceAlert(t, events)
	service.ObserveStatus(statusWithNetwork(true, false, "234331234567890"), now.Add(20*time.Second))
	assertDeviceAlertKind(t, events, deviceAlertMobileNetworkFailed)
	service.ObserveStatus(statusWithNetwork(true, false, "234331234567890"), now.Add(21*time.Second))
	assertNoDeviceAlert(t, events)

	service.ObserveStatus(statusWithNetwork(true, true, "234331234567890"), now.Add(22*time.Second))
	assertDeviceAlertKind(t, events, deviceAlertMobileNetworkReady)
	service.CheckNetworkStatus(now.Add(68*time.Second), true, "/dev/ttyACM2")
	assertDeviceAlertKind(t, events, deviceAlertMobileNetworkFailed)

	service.ObserveStatus(statusWithNetwork(true, true, "234331234567890"), now.Add(69*time.Second))
	assertDeviceAlertKind(t, events, deviceAlertMobileNetworkReady)
	service.CheckNetworkStatus(now.Add(100*time.Second), false, "/dev/ttyACM2")
	assertNoDeviceAlert(t, events)
}

func TestDeviceAlertServiceTreatsUnknownIMSIAsNetworkFailure(t *testing.T) {
	events := make(chan deviceAlertEvent, 1)
	service := newDeviceAlertServiceForTest(config.DeviceAlertConfig{Enabled: true}, func(_ context.Context, event deviceAlertEvent) {
		events <- event
	})

	service.ObserveStatus(statusWithNetwork(true, true, "unknown"), time.Now())
	assertNoDeviceAlert(t, events)
	service.ObserveStatus(statusWithNetwork(true, true, "unknown"), time.Now().Add(10*time.Second))
	assertDeviceAlertKind(t, events, deviceAlertMobileNetworkFailed)
}

func statusWithNetwork(simReady, registered bool, imsi string) *StatusData {
	status := &StatusData{}
	status.Mobile.SimReady = simReady
	status.Mobile.IsRegistered = registered
	status.Mobile.Imsi = imsi
	status.Mobile.Operator = "CTExcel / EE UK"
	return status
}

func assertDeviceAlertKind(t *testing.T, events <-chan deviceAlertEvent, want deviceAlertKind) {
	t.Helper()
	select {
	case event := <-events:
		if event.kind != want {
			t.Fatalf("event kind = %q, want %q", event.kind, want)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for alert %q", want)
	}
}

func assertNoDeviceAlert(t *testing.T, events <-chan deviceAlertEvent) {
	t.Helper()
	select {
	case event := <-events:
		t.Fatalf("unexpected alert %q", event.kind)
	case <-time.After(30 * time.Millisecond):
	}
}
