package service

import (
	"fmt"
	"strings"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"go.uber.org/zap"
)

// ManagedDeviceStatus is the stable API representation for one configured
// modem. Status is always returned even while that modem is reconnecting.
type ManagedDeviceStatus struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Port   string      `json:"port"`
	Status *StatusData `json:"status"`
}

// SerialManager owns one isolated SerialService per physical modem.
type SerialManager struct {
	services         map[string]*SerialService
	order            []string
	defaultDeviceID  string
	recordingService *CallRecordingService
}

func NewSerialManager(
	logger *zap.Logger,
	serialConfig config.SerialConfig,
	textMsgService *TextMessageService,
	notifier *Notifier,
	propertyService *PropertyService,
	deviceAlertConfig config.DeviceAlertConfig,
) (*SerialManager, error) {
	devices, defaultID, err := normalizeSerialDevices(serialConfig)
	if err != nil {
		return nil, err
	}

	manager := &SerialManager{
		services:         make(map[string]*SerialService, len(devices)),
		defaultDeviceID:  defaultID,
		recordingService: NewCallRecordingService(logger, "./data/recordings"),
	}
	var discovery *simDiscovery
	if len(devices) > 0 && devices[0].ICCID != "" {
		discovery = newSIMDiscovery(devices)
	}
	for _, device := range devices {
		serviceConfig := config.SerialConfig{Port: device.Port}
		manager.services[device.ID] = newSerialService(
			logger,
			serviceConfig,
			textMsgService,
			notifier,
			propertyService,
			deviceAlertConfig,
			device.ID,
			device.Name,
			device.PhoneNumber,
			len(devices) > 1,
			manager.recordingService,
		)
		manager.services[device.ID].simDiscovery = discovery
		manager.services[device.ID].expectedICCID = device.ICCID
		manager.order = append(manager.order, device.ID)
	}
	return manager, nil
}

func normalizeSerialDevices(serialConfig config.SerialConfig) ([]config.SerialDeviceConfig, string, error) {
	devices := append([]config.SerialDeviceConfig(nil), serialConfig.Devices...)
	if len(devices) == 0 {
		devices = []config.SerialDeviceConfig{{ID: "default", Name: "默认设备", Port: serialConfig.Port}}
	}

	seen := make(map[string]struct{}, len(devices))
	seenPorts := make(map[string]string, len(devices))
	seenICCIDs := make(map[string]struct{}, len(devices))
	identityMode := strings.TrimSpace(devices[0].ICCID) != ""
	for index := range devices {
		devices[index].ID = strings.TrimSpace(devices[index].ID)
		devices[index].Name = strings.TrimSpace(devices[index].Name)
		devices[index].Port = strings.TrimSpace(devices[index].Port)
		devices[index].ICCID = normalizeSIMIdentity(devices[index].ICCID)
		if (devices[index].ICCID != "") != identityMode {
			return nil, "", fmt.Errorf("all serial devices must specify ICCID when identity discovery is enabled")
		}
		if identityMode {
			if !validSIMIdentity(devices[index].ICCID) {
				return nil, "", fmt.Errorf("serial device %q has invalid ICCID", devices[index].ID)
			}
			if _, exists := seenICCIDs[devices[index].ICCID]; exists {
				return nil, "", fmt.Errorf("duplicate SIM identity in serial configuration")
			}
			seenICCIDs[devices[index].ICCID] = struct{}{}
		}
		if devices[index].ID == "" {
			return nil, "", fmt.Errorf("serial device %d id is required", index+1)
		}
		if strings.ContainsAny(devices[index].ID, "/\\") {
			return nil, "", fmt.Errorf("serial device id %q contains an invalid character", devices[index].ID)
		}
		if devices[index].Name == "" {
			devices[index].Name = devices[index].ID
		}
		if _, exists := seen[devices[index].ID]; exists {
			return nil, "", fmt.Errorf("duplicate serial device id %q", devices[index].ID)
		}
		seen[devices[index].ID] = struct{}{}
		if !identityMode && len(devices) > 1 && devices[index].Port == "" {
			return nil, "", fmt.Errorf("serial device %q requires an explicit port in multi-device mode", devices[index].ID)
		}
		if owner, exists := seenPorts[devices[index].Port]; exists && devices[index].Port != "" {
			return nil, "", fmt.Errorf("serial devices %q and %q use the same port %q", owner, devices[index].ID, devices[index].Port)
		}
		if devices[index].Port != "" {
			seenPorts[devices[index].Port] = devices[index].ID
		}
	}

	defaultID := strings.TrimSpace(serialConfig.DefaultDeviceID)
	if defaultID == "" {
		defaultID = devices[0].ID
	}
	if _, exists := seen[defaultID]; !exists {
		return nil, "", fmt.Errorf("default serial device %q is not configured", defaultID)
	}
	return devices, defaultID, nil
}

func (m *SerialManager) Start() {
	for _, id := range m.order {
		go m.services[id].Start()
	}
}

func (m *SerialManager) Default() *SerialService {
	return m.services[m.defaultDeviceID]
}

func (m *SerialManager) DefaultDeviceID() string {
	return m.defaultDeviceID
}

func (m *SerialManager) SetScheduledTaskStatusUpdater(updater ScheduledTaskStatusUpdater) {
	for _, id := range m.order {
		m.services[id].SetScheduledTaskStatusUpdater(updater)
	}
}

func (m *SerialManager) RecordingService() *CallRecordingService {
	return m.recordingService
}

func (m *SerialManager) Device(id string) (*SerialService, error) {
	if id == "" {
		id = m.defaultDeviceID
	}
	service, ok := m.services[id]
	if !ok {
		return nil, fmt.Errorf("unknown serial device %q", id)
	}
	return service, nil
}

func (m *SerialManager) GetStatus(id string) (*StatusData, error) {
	service, err := m.Device(id)
	if err != nil {
		return nil, err
	}
	return service.GetStatus()
}

func (m *SerialManager) GetAllStatuses() ([]ManagedDeviceStatus, error) {
	items := make([]ManagedDeviceStatus, 0, len(m.order))
	for _, id := range m.order {
		service := m.services[id]
		status, err := service.GetStatus()
		if err != nil {
			return nil, err
		}
		port := service.config.Port
		if service.simDiscovery != nil {
			port = status.PortName
		}
		items = append(items, ManagedDeviceStatus{ID: id, Name: service.DeviceName(), Port: port, Status: status})
	}
	return items, nil
}

func (m *SerialManager) UpdateDeviceAlertConfig(cfg config.DeviceAlertConfig) {
	for _, service := range m.services {
		service.UpdateDeviceAlertConfig(cfg)
	}
}

func (m *SerialManager) SetNotificationOutbox(outbox *NotificationOutbox) {
	for _, service := range m.services {
		service.notificationOutbox = outbox
	}
}
