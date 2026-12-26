package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"go.uber.org/zap"
)

const defaultNetworkStatusTimeout = 45 * time.Second
const networkFailureConfirmations = 2

type deviceAlertKind string

const (
	deviceAlertDeviceOffline       deviceAlertKind = "device_offline"
	deviceAlertDeviceRecovered     deviceAlertKind = "device_recovered"
	deviceAlertMobileNetworkFailed deviceAlertKind = "mobile_network_unavailable"
	deviceAlertMobileNetworkReady  deviceAlertKind = "mobile_network_recovered"
)

type deviceAlertEvent struct {
	kind    deviceAlertKind
	message string
}

type DeviceAlertService struct {
	logger   *zap.Logger
	config   config.DeviceAlertConfig
	notifier *Notifier
	send     func(context.Context, deviceAlertEvent)

	mu                         sync.Mutex
	hasConnected               bool
	deviceOffline              bool
	networkObserved            bool
	networkUnavailable         bool
	consecutiveNetworkFailures int
	lastStatusAt               time.Time
}

func NewDeviceAlertService(logger *zap.Logger, cfg config.DeviceAlertConfig, notifier *Notifier) *DeviceAlertService {
	cfg = NormalizeDeviceAlertConfig(cfg)
	service := &DeviceAlertService{
		logger:   logger,
		config:   cfg,
		notifier: notifier,
	}
	service.send = service.sendEvent
	if cfg.Enabled {
		logger.Info("device alert notifications enabled",
			zap.Bool("device_offline_enabled", cfg.DeviceOfflineEnabled),
			zap.Bool("mobile_network_enabled", cfg.MobileNetworkEnabled),
			zap.Bool("wecom_bot_configured", strings.TrimSpace(cfg.WeComBotWebhook) != ""),
			zap.Bool("wecom_app_configured", isWeComAppConfigured(cfg.WeComApp)),
			zap.Duration("network_status_timeout", networkStatusTimeout(cfg)))
	}
	return service
}

func newDeviceAlertServiceForTest(cfg config.DeviceAlertConfig, send func(context.Context, deviceAlertEvent)) *DeviceAlertService {
	return &DeviceAlertService{
		logger: zap.NewNop(),
		config: NormalizeDeviceAlertConfig(cfg),
		send:   send,
	}
}

// NormalizeDeviceAlertConfig provides stable defaults for both file and web
// configurations. Existing versions only had one enabled flag, so when alerts
// are enabled and both event switches are missing, both stay enabled.
func NormalizeDeviceAlertConfig(cfg config.DeviceAlertConfig) config.DeviceAlertConfig {
	if cfg.NetworkStatusTimeoutSeconds <= 0 {
		cfg.NetworkStatusTimeoutSeconds = int(defaultNetworkStatusTimeout.Seconds())
	}
	if strings.TrimSpace(cfg.WeComApp.ToUser) == "" {
		cfg.WeComApp.ToUser = "@all"
	}
	if cfg.Enabled && !cfg.DeviceOfflineEnabled && !cfg.MobileNetworkEnabled {
		cfg.DeviceOfflineEnabled = true
		cfg.MobileNetworkEnabled = true
	}
	return cfg
}

// UpdateConfig applies saved web settings immediately. Existing alarm state is
// retained so an already-reported fault is not repeatedly sent after edits.
func (s *DeviceAlertService) UpdateConfig(cfg config.DeviceAlertConfig) {
	cfg = NormalizeDeviceAlertConfig(cfg)
	s.mu.Lock()
	s.config = cfg
	if !cfg.Enabled || !cfg.DeviceOfflineEnabled {
		s.deviceOffline = false
	}
	if !cfg.Enabled || !cfg.MobileNetworkEnabled {
		s.networkUnavailable = false
		s.consecutiveNetworkFailures = 0
	}
	s.mu.Unlock()
}

func (s *DeviceAlertService) ObserveConnection(connected bool, portName string) {
	var event *deviceAlertEvent
	s.mu.Lock()
	cfg := s.config
	if !cfg.Enabled || !cfg.DeviceOfflineEnabled {
		s.mu.Unlock()
		return
	}
	if connected {
		wasOffline := s.deviceOffline
		s.hasConnected = true
		s.deviceOffline = false
		if wasOffline {
			event = &deviceAlertEvent{
				kind: deviceAlertDeviceRecovered,
				message: fmt.Sprintf("✅ 设备恢复上线\n----\nSIM/设备: %s\n时间: %s",
					nonEmpty(portName, "未知"),
					formatNotificationTime(time.Now().Unix())),
			}
		}
	} else if s.hasConnected && !s.deviceOffline {
		s.deviceOffline = true
		event = &deviceAlertEvent{
			kind: deviceAlertDeviceOffline,
			message: fmt.Sprintf("🔌 设备掉线告警\n----\nSIM/设备: %s\n时间: %s",
				nonEmpty(portName, "未知"),
				formatNotificationTime(time.Now().Unix())),
		}
	}
	s.mu.Unlock()

	if event != nil {
		s.dispatch(*event)
	}
}

func (s *DeviceAlertService) ObserveStatus(status *StatusData, observedAt time.Time) {
	if status == nil {
		return
	}

	var event *deviceAlertEvent

	s.mu.Lock()
	cfg := s.config
	if !cfg.Enabled || !cfg.MobileNetworkEnabled {
		s.mu.Unlock()
		return
	}
	s.networkObserved = true
	s.lastStatusAt = observedAt
	// 飞行模式为人工或定时任务主动开启，不应触发移动网络不可用误告警。
	if status.Flymode {
		s.consecutiveNetworkFailures = 0
		s.mu.Unlock()
		return
	}
	available := mobileNetworkAvailable(status)
	if available {
		s.consecutiveNetworkFailures = 0
		wasUnavailable := s.networkUnavailable
		s.networkUnavailable = false
		if wasUnavailable {
			event = &deviceAlertEvent{
				kind:    deviceAlertMobileNetworkReady,
				message: mobileNetworkRecoveryMessage(status, observedAt),
			}
		}
	} else {
		s.consecutiveNetworkFailures++
		if !s.networkUnavailable && s.consecutiveNetworkFailures >= networkFailureConfirmations {
			s.networkUnavailable = true
			event = &deviceAlertEvent{
				kind:    deviceAlertMobileNetworkFailed,
				message: mobileNetworkAlertMessage(status, "连续状态响应异常", observedAt),
			}
		}
	}
	s.mu.Unlock()

	if event != nil {
		s.dispatch(*event)
	}
}

func (s *DeviceAlertService) CheckNetworkStatus(now time.Time, serialConnected bool, portName string) {
	if !serialConnected {
		return
	}

	var event *deviceAlertEvent
	s.mu.Lock()
	cfg := s.config
	if !cfg.Enabled || !cfg.MobileNetworkEnabled {
		s.mu.Unlock()
		return
	}
	timeout := networkStatusTimeout(cfg)
	if s.networkObserved && !s.networkUnavailable && now.Sub(s.lastStatusAt) >= timeout {
		s.networkUnavailable = true
		s.consecutiveNetworkFailures = 0
		event = &deviceAlertEvent{
			kind: deviceAlertMobileNetworkFailed,
			message: fmt.Sprintf("📡 移动网络信息异常\n----\nSIM/设备: %s\n原因: %d 秒未收到有效设备状态\n时间: %s",
				nonEmpty(portName, "未知"),
				int(timeout.Seconds()),
				formatNotificationTime(now.Unix())),
		}
	}
	s.mu.Unlock()

	if event != nil {
		s.dispatch(*event)
	}
}

func networkStatusTimeout(cfg config.DeviceAlertConfig) time.Duration {
	return time.Duration(cfg.NetworkStatusTimeoutSeconds) * time.Second
}

func (s *DeviceAlertService) dispatch(event deviceAlertEvent) {
	go s.send(context.Background(), event)
}

func (s *DeviceAlertService) sendEvent(ctx context.Context, event deviceAlertEvent) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	s.mu.Lock()
	cfg := s.config
	s.mu.Unlock()

	if webhook := strings.TrimSpace(cfg.WeComBotWebhook); webhook != "" {
		if err := s.notifier.SendWeComWebhook(ctx, webhook, event.message); err != nil {
			s.logger.Error("device alert WeCom bot delivery failed",
				zap.String("kind", string(event.kind)),
				zap.Error(err))
		}
	}
	if isWeComAppConfigured(cfg.WeComApp) {
		if err := s.notifier.SendWeComApp(ctx, cfg.WeComApp, event.message); err != nil {
			s.logger.Error("device alert WeCom app delivery failed",
				zap.String("kind", string(event.kind)),
				zap.Error(err))
		}
	}
}

func isWeComAppConfigured(cfg config.WeComAppConfig) bool {
	return strings.TrimSpace(cfg.CorpID) != "" && strings.TrimSpace(cfg.Secret) != "" && cfg.AgentID != 0
}

func mobileNetworkAvailable(status *StatusData) bool {
	imsi := strings.TrimSpace(status.Mobile.Imsi)
	return status.Mobile.SimReady && status.Mobile.IsRegistered && imsi != "" && !strings.EqualFold(imsi, "unknown")
}

func mobileNetworkAlertMessage(status *StatusData, reason string, observedAt time.Time) string {
	return fmt.Sprintf("📡 移动网络信息异常\n----\n设备: %s\n原因: %s\nSIM就绪: %t\n已注册网络: %t\n运营商: %s\n时间: %s",
		deviceNameForAlert(status),
		reason,
		status.Mobile.SimReady,
		status.Mobile.IsRegistered,
		nonEmpty(status.Mobile.Operator, "未知"),
		formatNotificationTime(observedAt.Unix()))
}

func mobileNetworkRecoveryMessage(status *StatusData, observedAt time.Time) string {
	return fmt.Sprintf("📶 移动网络恢复正常\n----\n设备: %s\nSIM就绪: %t\n已注册网络: %t\n运营商: %s\n时间: %s",
		deviceNameForAlert(status),
		status.Mobile.SimReady,
		status.Mobile.IsRegistered,
		nonEmpty(status.Mobile.Operator, "未知"),
		formatNotificationTime(observedAt.Unix()),
	)
}

func deviceNameForAlert(status *StatusData) string {
	if status == nil {
		return "未知"
	}
	if strings.TrimSpace(status.DeviceName) != "" {
		return status.DeviceName
	}
	return nonEmpty(status.PortName, "未知")
}

func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
