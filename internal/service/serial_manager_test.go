package service

import (
	"testing"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"go.uber.org/zap"
)

func TestNormalizeSerialDevicesLegacyConfig(t *testing.T) {
	devices, defaultID, err := normalizeSerialDevices(config.SerialConfig{Port: "/dev/ttyACM2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ID != "default" || devices[0].Port != "/dev/ttyACM2" {
		t.Fatalf("legacy device normalization = %#v", devices)
	}
	if defaultID != "default" {
		t.Fatalf("default id = %q", defaultID)
	}
}

func TestNormalizeSerialDevicesMultiDeviceConfig(t *testing.T) {
	cfg := config.SerialConfig{
		DefaultDeviceID: "ctexcel",
		Devices: []config.SerialDeviceConfig{
			{ID: "giffgaff", Name: "giffgaff", Port: "/dev/serial/by-id/giffgaff"},
			{ID: "ctexcel", Name: "CTExcel", Port: "/dev/serial/by-id/ctexcel"},
		},
	}
	devices, defaultID, err := normalizeSerialDevices(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 || defaultID != "ctexcel" {
		t.Fatalf("multi-device normalization = %#v, default=%q", devices, defaultID)
	}
}

func TestNormalizeSerialDevicesRejectsUnsafeMultiDeviceConfig(t *testing.T) {
	tests := []config.SerialConfig{
		{Devices: []config.SerialDeviceConfig{{ID: "giffgaff", Port: "/dev/ttyACM2"}, {ID: "ctexcel"}}},
		{Devices: []config.SerialDeviceConfig{{ID: "same", Port: "/dev/ttyACM2"}, {ID: "same", Port: "/dev/ttyACM5"}}},
		{Devices: []config.SerialDeviceConfig{{ID: "giffgaff", Port: "/dev/ttyACM2"}, {ID: "ctexcel", Port: "/dev/ttyACM2"}}},
		{Devices: []config.SerialDeviceConfig{{ID: "bad/id", Port: "/dev/ttyACM2"}}},
		{Devices: []config.SerialDeviceConfig{{ID: "giffgaff", Port: "/dev/ttyACM2"}}, DefaultDeviceID: "missing"},
	}
	for _, cfg := range tests {
		if _, _, err := normalizeSerialDevices(cfg); err == nil {
			t.Fatalf("expected config validation failure for %#v", cfg)
		}
	}
}

func TestMultiDeviceManagerLocksEachConfiguredPort(t *testing.T) {
	manager, err := NewSerialManager(zap.NewNop(), config.SerialConfig{Devices: []config.SerialDeviceConfig{
		{ID: "giffgaff", Port: "/dev/ttyACM2"},
		{ID: "ctexcel", Port: "/dev/ttyACM5"},
	}}, nil, nil, nil, config.DeviceAlertConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"giffgaff", "ctexcel"} {
		device, err := manager.Device(id)
		if err != nil {
			t.Fatal(err)
		}
		if !device.strictPort {
			t.Fatalf("multi-device service %q must never probe another modem port", id)
		}
	}
}

func TestMultiDeviceManagerKeepsConfiguredPhoneFallback(t *testing.T) {
	manager, err := NewSerialManager(zap.NewNop(), config.SerialConfig{Devices: []config.SerialDeviceConfig{
		{ID: "giffgaff", Port: "/dev/ttyACM2", PhoneNumber: "07700900001"},
	}}, nil, nil, nil, config.DeviceAlertConfig{})
	if err != nil {
		t.Fatal(err)
	}
	device, err := manager.Device("giffgaff")
	if err != nil {
		t.Fatal(err)
	}
	if device.configuredPhoneNumber != "07700900001" {
		t.Fatalf("configured phone fallback = %q", device.configuredPhoneNumber)
	}
}
