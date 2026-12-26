package service

import (
	"reflect"
	"testing"
	"time"
)

func TestPrioritizeSerialPort(t *testing.T) {
	ports := []string{"/dev/ttyACM0", "/dev/ttyACM1", "/dev/ttyACM2"}
	if got, want := prioritizeSerialPort("/dev/ttyACM2", ports), []string{"/dev/ttyACM2", "/dev/ttyACM0", "/dev/ttyACM1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("prioritizeSerialPort() = %v, want %v", got, want)
	}
	if got, want := prioritizeSerialPort("/dev/ttyACM9", ports), ports; !reflect.DeepEqual(got, want) {
		t.Fatalf("prioritizeSerialPort() fallback = %v, want %v", got, want)
	}
}

func TestShouldUseConfiguredPort(t *testing.T) {
	if !shouldUseConfiguredPort("/dev/ttyACM2", false) {
		t.Fatal("configured port should be used on the initial connection")
	}
	if shouldUseConfiguredPort("/dev/ttyACM2", true) {
		t.Fatal("configured port should be revalidated after a disconnect")
	}
	if shouldUseConfiguredPort("", false) {
		t.Fatal("empty configured port should not bypass detection")
	}
}

func TestIsValidResponse(t *testing.T) {
	response := "SMS_START:{\"type\":\"status_response\"}:SMS_END\r\n"
	if !isValidResponse(response) {
		t.Fatal("status response should be accepted during port detection")
	}
}

func TestReconnectRecoveryState(t *testing.T) {
	service := &SerialService{}
	service.markRecoveryRequired()
	if !service.consumeRecoveryRequired() {
		t.Fatal("recovery should be required after an unexpected disconnect")
	}
	if service.consumeRecoveryRequired() {
		t.Fatal("recovery should be consumed only once")
	}
	service.expectModuleReboot()
	if !service.isRebootRecoveryInProgress() {
		t.Fatal("expected reboot must suppress offline alerts while USB re-enumerates")
	}
	if !service.consumeExpectedRebootDisconnect() {
		t.Fatal("module reboot disconnect should be expected")
	}
	if !service.isRebootRecoveryInProgress() {
		t.Fatal("consuming the expected disconnect must not end reboot recovery")
	}
	if service.consumeExpectedRebootDisconnect() {
		t.Fatal("expected reboot marker should be consumed only once")
	}
	service.clearRebootRecovery()
	if service.isRebootRecoveryInProgress() {
		t.Fatal("successful reconnection must end reboot recovery")
	}
	service.expectedRebootUntil = time.Now().Add(-time.Second)
	if service.consumeExpectedRebootDisconnect() {
		t.Fatal("expired reboot marker must not suppress recovery")
	}
	service.rebootRecoveryUntil = time.Now().Add(-time.Second)
	if service.isRebootRecoveryInProgress() {
		t.Fatal("an expired reboot window must not hide a persistent outage")
	}
}
