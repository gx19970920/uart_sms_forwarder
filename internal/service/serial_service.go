package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"github.com/dushixiang/uart_sms_forwarder/internal/models"
	"github.com/go-orz/cache"
	"github.com/google/uuid"
	"github.com/jpillora/backoff"
	"go.bug.st/serial"
	"go.uber.org/zap"
)

const (
	// 缓存键
	CacheKeyDeviceStatus = "device_status"
	// 缓存刷新间隔
	CacheRefreshInterval = 10 * time.Second
	// 缓存过期时间
	CacheTTL = 5 * time.Minute
)

type ScheduledTaskStatusUpdater func(ctx context.Context, msgID string, status models.LastRunStatus) error

// SerialService 串口管理服务
type SerialService struct {
	logger                     *zap.Logger
	config                     config.SerialConfig
	deviceID                   string
	deviceName                 string
	configuredPhoneNumber      string
	strictPort                 bool
	simDiscovery               *simDiscovery
	expectedICCID              string
	identityRevalidation       atomic.Bool
	port                       serial.Port
	portMu                     sync.Mutex
	textMsgService             *TextMessageService
	notifier                   *Notifier
	propertyService            *PropertyService
	deviceAlertService         *DeviceAlertService
	recordingService           *CallRecordingService
	notificationOutbox         *NotificationOutbox
	handlers                   map[string]messageHandler
	scheduledTaskStatusUpdater ScheduledTaskStatusUpdater
	wg                         sync.WaitGroup
	// 设备信息缓存
	deviceCache cache.Cache[string, *StatusData]
	// 连接状态管理
	mu            sync.RWMutex
	portName      string // 当前使用的串口名称
	connected     bool   // 连接状态
	everConnected bool   // successful initial connection completed

	recoveryMu          sync.Mutex
	recoveryRequired    bool
	expectedRebootUntil time.Time
	rebootRecoveryUntil time.Time

	// 设备的飞行模式查询永远返回 false，无奈只能在应用层处理
	flyMode atomic.Bool
}

// NewSerialService 创建串口服务实例
func NewSerialService(
	logger *zap.Logger,
	config config.SerialConfig,
	textMsgService *TextMessageService,
	notifier *Notifier,
	propertyService *PropertyService,
	deviceAlertConfig config.DeviceAlertConfig,
) *SerialService {
	return newSerialService(logger, config, textMsgService, notifier, propertyService, deviceAlertConfig, "default", "默认设备", "", false, nil)
}

func newSerialService(
	logger *zap.Logger,
	serialConfig config.SerialConfig,
	textMsgService *TextMessageService,
	notifier *Notifier,
	propertyService *PropertyService,
	deviceAlertConfig config.DeviceAlertConfig,
	deviceID, deviceName, configuredPhoneNumber string,
	strictPort bool,
	recordingService *CallRecordingService,
) *SerialService {
	if deviceID == "" {
		deviceID = "default"
	}
	if deviceName == "" {
		deviceName = deviceID
	}
	if recordingService == nil {
		recordingService = NewCallRecordingService(logger, "./data/recordings")
	}
	service := &SerialService{
		logger:                logger.With(zap.String("device_id", deviceID), zap.String("device_name", deviceName)),
		config:                serialConfig,
		deviceID:              deviceID,
		deviceName:            deviceName,
		configuredPhoneNumber: strings.TrimSpace(configuredPhoneNumber),
		strictPort:            strictPort,
		textMsgService:        textMsgService,
		notifier:              notifier,
		propertyService:       propertyService,
		deviceAlertService:    NewDeviceAlertService(logger, deviceAlertConfig, notifier),
		recordingService:      recordingService,
		deviceCache:           cache.New[string, *StatusData](CacheTTL),
	}
	service.initMessageHandlers()
	return service
}

func (s *SerialService) DeviceID() string { return s.deviceID }

func (s *SerialService) DeviceName() string { return s.deviceName }

func (s *SerialService) devicePortLabel(port string) string {
	if port == "" {
		return s.deviceName
	}
	return s.deviceName + " (" + port + ")"
}

func (s *SerialService) recordingID(rawID string) string {
	return s.deviceID + "_" + rawID
}

func (s *SerialService) SetScheduledTaskStatusUpdater(updater ScheduledTaskStatusUpdater) {
	s.scheduledTaskStatusUpdater = updater
}

func (s *SerialService) RecordingService() *CallRecordingService {
	return s.recordingService
}

// UpdateDeviceAlertConfig updates monitoring behaviour without restarting the
// serial connection, then records the current connection as its new baseline.
func (s *SerialService) UpdateDeviceAlertConfig(cfg config.DeviceAlertConfig) {
	s.deviceAlertService.UpdateConfig(cfg)
	portName, connected := s.getConnectionInfo()
	s.deviceAlertService.ObserveConnection(connected, s.devicePortLabel(portName))
	if status, ok := s.deviceCache.Get(CacheKeyDeviceStatus); ok {
		s.deviceAlertService.ObserveStatus(status, time.Now())
	}
}

// Start 启动串口服务（使用 backoff 重连机制）
func (s *SerialService) Start() {

	// 启动主循环
	b := &backoff.Backoff{
		Min:    5 * time.Second,
		Max:    1 * time.Minute,
		Factor: 2,
		Jitter: true,
	}

	for {
		err := s.runOnce(b.Reset)

		// 连接失败或断开，使用 backoff 重试
		if err != nil {
			s.setConnected(false)
			portName, _ := s.getConnectionInfo()
			if !s.isRebootRecoveryInProgress() {
				s.deviceAlertService.ObserveConnection(false, s.devicePortLabel(portName))
			}
			retryAfter := b.Duration()
			s.logger.Warn("串口连接异常，将重试",
				zap.Error(err),
				zap.Duration("retry_after", retryAfter))
			s.deviceCache.Delete(CacheKeyDeviceStatus)

			if s.simDiscovery == nil {
				time.Sleep(retryAfter)
			} else {
				timer := time.NewTimer(retryAfter)
				select {
				case <-timer.C:
				case <-s.simDiscovery.wake[s.expectedICCID]:
				}
				timer.Stop()
			}
		}
	}
}

// setConnected 设置连接状态
func (s *SerialService) setConnected(connected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connected = connected
}

// setPortName 设置串口名称
func (s *SerialService) setPortName(portName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.portName = portName
}

// getConnectionInfo 获取连接信息
func (s *SerialService) getConnectionInfo() (portName string, connected bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.portName, s.connected
}

// runOnce 执行一次连接尝试
func (s *SerialService) runOnce(resetBackoff func()) error {
	// 获取串口列表
	ports, err := serial.GetPortsList()
	if err != nil {
		return fmt.Errorf("获取串口列表失败: %w", err)
	}

	if len(ports) == 0 {
		return fmt.Errorf("未发现可用串口")
	}

	s.logger.Debug("发现可用串口", zap.Strings("ports", ports))

	// 确定使用的串口
	// Keep an explicitly configured port compatible on the first startup.
	// After any disconnect, validate all currently discovered ports because USB
	// re-enumeration may have changed the ttyACM number.
	selectedPort := ""
	var pendingFrames []string
	if s.simDiscovery != nil {
		port, portName, key, frames, err := s.simDiscovery.acquire(s.expectedICCID)
		if err != nil {
			return err
		}
		defer s.simDiscovery.release(key)
		s.portMu.Lock()
		s.port = port
		s.portMu.Unlock()
		selectedPort = portName
		pendingFrames = frames
		s.logger.Info("matched SIM to serial port", zap.String("port", selectedPort))
	} else if s.strictPort && s.config.Port != "" {
		if err := s.connectSerial(s.config.Port); err != nil {
			return fmt.Errorf("connect configured serial port %q: %w", s.config.Port, err)
		}
		selectedPort = s.config.Port
		s.logger.Info("connected configured serial port", zap.String("port", selectedPort))
	} else if shouldUseConfiguredPort(s.config.Port, s.everConnected) {
		if err := s.connectSerial(s.config.Port); err == nil {
			selectedPort = s.config.Port
			s.logger.Info("connected configured serial port", zap.String("port", selectedPort))
		} else {
			s.logger.Warn("configured serial port could not be opened; falling back to detection",
				zap.String("configured_port", s.config.Port),
				zap.Error(err))
		}
	}

	if selectedPort == "" {
		candidates := prioritizeSerialPort(s.config.Port, ports)
		if s.config.Port != "" && candidates[0] != s.config.Port {
			s.logger.Warn("configured serial port is unavailable; falling back to detection",
				zap.String("configured_port", s.config.Port),
				zap.Strings("available_ports", ports))
		}
		s.logger.Info("probing serial ports for Air780 device", zap.Strings("ports", candidates))
		var detectErr error
		selectedPort, detectErr = s.autoDetectPort(candidates)
		if detectErr != nil {
			return fmt.Errorf("serial auto detection failed: %w", detectErr)
		}
		s.logger.Info("detected responsive serial port", zap.String("port", selectedPort))
		if err := s.connectSerial(selectedPort); err != nil {
			return fmt.Errorf("connect serial: %w", err)
		}
	}

	s.setPortName(selectedPort)
	s.setConnected(true)
	s.everConnected = true
	s.clearRebootRecovery()
	s.deviceAlertService.ObserveConnection(true, s.devicePortLabel(selectedPort))

	// 重置 backoff（连接成功）
	resetBackoff()

	s.logger.Info("串口连接成功", zap.String("port", selectedPort))
	for _, frame := range pendingFrames {
		s.processReceivedData(frame)
	}

	// 为本次连接创建独立的 context，用于管理连接的生命周期
	connCtx, connCancel := context.WithCancel(context.Background())
	defer connCancel() // 确保退出时取消 context

	// 启动监听 goroutine
	// An unexpected USB reconnect can leave the modem's SMS stack alive enough
	// to answer status probes but unable to receive SMS. Recover it once here.
	if s.consumeRecoveryRequired() {
		s.scheduleModuleRecovery(connCtx, selectedPort)
	}

	s.wg.Add(1)
	go s.listenSerialData(connCtx, connCancel)

	// 启动定时更新缓存的 goroutine
	s.wg.Add(1)
	go s.periodicCacheUpdate(connCtx)

	// 首次立即发送缓存更新请求
	go s.RequestCacheUpdate()

	// 等待连接断开
	s.wg.Wait()

	// 连接已断开，更新状态
	s.setConnected(false)
	if s.identityRevalidation.Swap(false) {
		s.deviceAlertService.ObserveConnection(false, s.devicePortLabel(selectedPort))
	} else if s.consumeExpectedRebootDisconnect() {
		s.logger.Info("serial disconnect expected after module reboot", zap.String("port", selectedPort))
	} else {
		s.markRecoveryRequired()
		s.deviceAlertService.ObserveConnection(false, s.devicePortLabel(selectedPort))
	}

	return nil
}

func (s *SerialService) markRecoveryRequired() {
	s.recoveryMu.Lock()
	s.recoveryRequired = true
	s.recoveryMu.Unlock()
}

func (s *SerialService) consumeRecoveryRequired() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	if !s.recoveryRequired {
		return false
	}
	s.recoveryRequired = false
	return true
}

func (s *SerialService) expectModuleReboot() {
	s.recoveryMu.Lock()
	s.expectedRebootUntil = time.Now().Add(90 * time.Second)
	s.rebootRecoveryUntil = s.expectedRebootUntil
	s.recoveryMu.Unlock()
}

func (s *SerialService) clearExpectedModuleReboot() {
	s.recoveryMu.Lock()
	s.expectedRebootUntil = time.Time{}
	s.rebootRecoveryUntil = time.Time{}
	s.recoveryMu.Unlock()
}

func (s *SerialService) isRebootRecoveryInProgress() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return time.Now().Before(s.rebootRecoveryUntil)
}

func (s *SerialService) clearRebootRecovery() {
	s.recoveryMu.Lock()
	s.rebootRecoveryUntil = time.Time{}
	s.recoveryMu.Unlock()
}

func (s *SerialService) consumeExpectedRebootDisconnect() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	if s.expectedRebootUntil.IsZero() {
		return false
	}
	expected := time.Now().Before(s.expectedRebootUntil)
	s.expectedRebootUntil = time.Time{}
	return expected
}

func (s *SerialService) scheduleModuleRecovery(connCtx context.Context, portName string) {
	s.logger.Warn("unexpected device reconnect; scheduling one modem reboot to restore SMS service", zap.String("port", portName))
	go func() {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-connCtx.Done():
			s.markRecoveryRequired()
			return
		case <-timer.C:
		}
		if err := s.RebootMcu(); err != nil {
			s.markRecoveryRequired()
			s.logger.Error("automatic modem recovery reboot failed", zap.String("port", portName), zap.Error(err))
			return
		}
		s.logger.Warn("automatic modem recovery reboot sent", zap.String("port", portName))
	}()
}

// connectSerial 连接串口

// shouldUseConfiguredPort preserves existing configured deployments for their
// initial connection. Reconnects use protocol detection to survive tty renumbering.
func shouldUseConfiguredPort(configured string, everConnected bool) bool {
	return configured != "" && !everConnected
}

// prioritizeSerialPort puts the configured port first while retaining every
// discovered candidate as a recovery fallback after USB re-enumeration.
func prioritizeSerialPort(configured string, ports []string) []string {
	if configured == "" {
		return append([]string(nil), ports...)
	}

	candidates := make([]string, 0, len(ports))
	for _, port := range ports {
		if port == configured {
			candidates = append(candidates, port)
			break
		}
	}
	for _, port := range ports {
		if port != configured {
			candidates = append(candidates, port)
		}
	}
	return candidates
}

func (s *SerialService) connectSerial(portName string) error {
	mode := &serial.Mode{
		BaudRate: 115200,
		DataBits: 8,
		StopBits: serial.OneStopBit,
		Parity:   serial.NoParity,
	}

	port, err := serial.Open(portName, mode)
	if err != nil {
		return err
	}

	s.portMu.Lock()
	defer s.portMu.Unlock()
	s.port = port
	return nil
}

// autoDetectPort 自动检测可用串口
func (s *SerialService) autoDetectPort(ports []string) (string, error) {
	for _, portName := range ports {
		s.logger.Debug("测试串口", zap.String("port", portName))

		mode := &serial.Mode{
			BaudRate: 115200,
			DataBits: 8,
			StopBits: serial.OneStopBit,
			Parity:   serial.NoParity,
		}

		port, err := serial.Open(portName, mode)
		if err != nil {
			s.logger.Debug("打开串口失败", zap.String("port", portName), zap.Error(err))
			continue
		}

		// 设置读取超时
		port.SetReadTimeout(250 * time.Millisecond)

		testCmd := map[string]string{"action": "get_status"}
		jsonData, _ := json.Marshal(testCmd)
		message := fmt.Sprintf("CMD_START:%s:CMD_END\r\n", string(jsonData))
		if _, err = port.Write([]byte(message)); err != nil {
			port.Close()
			continue
		}

		// Serial reads may split one response into multiple chunks. Accumulate
		// until the protocol frame is complete instead of accepting only one read.
		deadline := time.Now().Add(2 * time.Second)
		var response strings.Builder
		found := false
		for time.Now().Before(deadline) {
			buffer := make([]byte, 4096)
			n, readErr := port.Read(buffer)
			if n > 0 {
				response.Write(buffer[:n])
				if isValidResponse(response.String()) {
					found = true
					break
				}
			}
			if readErr == nil && n == 0 {
				time.Sleep(25 * time.Millisecond)
			}
		}
		port.Close()
		if found {
			s.logger.Debug("detected responsive serial port", zap.String("port", portName))
			return portName, nil
		}

	}

	return "", fmt.Errorf("未检测到可用串口")
}

// listenSerialData 监听串口数据（在独立 goroutine 中运行）
func (s *SerialService) listenSerialData(connCtx context.Context, connCancel context.CancelFunc) {
	defer s.wg.Done()
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("串口监听 goroutine panic", zap.Any("recover", r))
		}
		// 关闭串口
		s.portMu.Lock()
		if s.port != nil {
			s.port.Close()
			s.port = nil
		}
		s.portMu.Unlock()
		// 取消连接 context，通知其他 goroutine 连接已断开
		connCancel()
	}()

	s.portMu.Lock()
	port := s.port
	s.portMu.Unlock()
	if port == nil {
		s.logger.Warn("serial port is not connected; listener stopped")
		return
	}
	reader := bufio.NewReader(port)
	const maxSerialLineBytes = 1024 * 1024 // 1 MiB guard against newline-less noise
	const iccidMismatchConfirmations = 2
	consecutiveICCIDFailures := 0

	for {
		select {
		case <-connCtx.Done():
			s.logger.Info("串口监听停止")
			return
		default:
			line, tooLong, err := readLineBounded(reader, maxSerialLineBytes)
			if err != nil {
				if err == io.EOF {
					// EOF 可能表示设备断开
					s.logger.Warn("串口读取 EOF，设备可能已断开")
					return
				}
				// 检查 context 是否已取消
				if connCtx.Err() != nil {
					return
				}
				// 其他错误，可能是设备断开或硬件错误
				s.logger.Error("读取串口数据错误，退出监听", zap.Error(err))
				return
			}
			if tooLong {
				s.logger.Warn("串口单行数据超长已丢弃", zap.String("device_id", s.deviceID), zap.Int("max_bytes", maxSerialLineBytes))
				continue
			}

			line = strings.TrimSpace(line)
			if s.expectedICCID != "" {
				msg, parseErr := parseSMSFrame(line)
				if parseErr == nil && msg.Type == "sim_event" {
					s.logger.Warn("SIM event detected; reconnecting to revalidate identity")
					s.identityRevalidation.Store(true)
					return
				}
				if parseErr == nil && msg.Type == "status_response" {
					var status StatusData
					if json.Unmarshal([]byte(msg.JSON), &status) != nil || !status.Mobile.SimReady || normalizeSIMIdentity(status.Mobile.Iccid) != s.expectedICCID {
						consecutiveICCIDFailures++
						if consecutiveICCIDFailures >= iccidMismatchConfirmations {
							s.logger.Warn("SIM identity unavailable or changed; disconnecting", zap.Int("failures", consecutiveICCIDFailures))
							s.identityRevalidation.Store(true)
							return
						}
						s.logger.Warn("transient SIM identity mismatch; waiting for confirmation", zap.Int("failures", consecutiveICCIDFailures))
						continue
					}
					consecutiveICCIDFailures = 0
				}
			}
			s.processReceivedData(line)
		}
	}
}

func readLineBounded(reader *bufio.Reader, maxBytes int) (string, bool, error) {
	var buf strings.Builder
	for {
		fragment, err := reader.ReadSlice('\n')
		if err == nil {
			if buf.Len()+len(fragment) > maxBytes {
				return "", true, nil
			}
			buf.Write(fragment)
			return buf.String(), false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if buf.Len()+len(fragment) > maxBytes {
				// Discard the remainder of the oversized line until '\n'.
				for errors.Is(err, bufio.ErrBufferFull) {
					_, err = reader.ReadSlice('\n')
				}
				if err != nil {
					return "", true, err
				}
				return "", true, nil
			}
			buf.Write(fragment)
			continue
		}
		if buf.Len()+len(fragment) <= maxBytes {
			buf.Write(fragment)
		}
		return buf.String(), false, err
	}
}

// periodicCacheUpdate 定时更新缓存
func (s *SerialService) periodicCacheUpdate(connCtx context.Context) {
	defer s.wg.Done()
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("定时更新缓存 goroutine panic", zap.Any("recover", r))
		}
	}()

	ticker := time.NewTicker(CacheRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-connCtx.Done():
			s.logger.Info("停止定时更新缓存")
			return
		case <-ticker.C:
			s.RequestCacheUpdate()
			portName, connected := s.getConnectionInfo()
			s.deviceAlertService.CheckNetworkStatus(time.Now(), connected, s.devicePortLabel(portName))
		}
	}
}

// RequestCacheUpdate 请求更新缓存（只发送命令，不等待响应）
func (s *SerialService) RequestCacheUpdate() {
	s.logger.Debug("发送缓存更新请求")

	// 发送获取设备状态命令（包含移动网络信息）
	if err := s.sendJSONCommand(map[string]string{"action": "get_status"}); err != nil {
		s.logger.Error("发送设备状态请求失败", zap.Error(err))
	}
}

// processReceivedData 处理接收到的数据
func (s *SerialService) processReceivedData(data string) {
	msg, err := parseSMSFrame(data)
	if err != nil {
		if errors.Is(err, errNotSMSFrame) {
			return
		}
		if errors.Is(err, errMissingType) {
			s.logger.Warn("消息类型缺失", zap.String("data", data))
			return
		}
		s.logger.Error("解析串口消息失败", zap.Error(err), zap.String("data", data))
		return
	}
	if msg.Type != "status_response" {
		s.logger.Debug("received serial frame", zap.String("device_id", s.deviceID), zap.String("type", msg.Type), zap.Int("bytes", len(data)))
	}

	s.routeMessage(msg)
}

// SendSMS 发送短信
func (s *SerialService) SendSMS(to, content string) (string, error) {
	// 先保存发送记录，状态为 "sending"
	ctx := context.Background()
	msgID := uuid.NewString()
	msg := &models.TextMessage{
		ID:         msgID,
		DeviceID:   s.deviceID,
		DeviceName: s.deviceName,
		From:       "", // 发送方是本机
		To:         to,
		Content:    content,
		Type:       models.MessageTypeOutgoing,
		Status:     models.MessageStatusSending, // 初始状态为发送中
		CreatedAt:  time.Now().UnixMilli(),
	}

	if err := s.textMsgService.Save(ctx, msg); err != nil {
		s.logger.Error("保存短信发送记录失败", zap.Error(err))
		return "", err
	}

	// 发送命令，使用消息 ID 作为 request_id
	cmd := map[string]any{
		"action":     "send_sms",
		"to":         to,
		"content":    content,
		"request_id": msgID,
	}

	if err := s.sendJSONCommand(cmd); err != nil {
		s.logger.Error("发送短信命令失败", zap.Error(err))
		// 更新状态为失败
		// 更新状态为失败
		_ = s.textMsgService.UpdateStatusById(ctx, msgID, models.MessageStatusFailed)
		return "", err
	}

	s.logger.Info("发送短信命令成功", zap.String("device_id", s.deviceID), zap.String("to", maskPhone(to)), zap.String("request_id", msgID))

	return msgID, nil
}

// GetStatus 获取设备状态（从缓存读取，包含 mobile 信息和串口连接状态）
func (s *SerialService) GetStatus() (*StatusData, error) {
	// 获取连接信息
	portName, connected := s.getConnectionInfo()

	// 从缓存读取并拷贝副本，避免并发读写共享指针发生数据竞态
	if cached, ok := s.deviceCache.Get(CacheKeyDeviceStatus); ok && cached != nil {
		status := *cached
		status.PortName = portName
		status.Connected = connected
		status.Flymode = s.FlyMode()
		status.DeviceID = s.deviceID
		status.DeviceName = s.deviceName
		return &status, nil
	}

	// 缓存未命中，但仍然返回连接状态
	status := &StatusData{
		PortName:   portName,
		Connected:  connected,
		DeviceID:   s.deviceID,
		DeviceName: s.deviceName,
	}
	return status, nil
}

func (s *SerialService) FlyMode() bool {
	// 返回当前飞行模式状态
	return s.flyMode.Load()
}

// SetFlymode 设置飞行模式
// enabled: true 表示启用飞行模式，false 表示禁用飞行模式
func (s *SerialService) SetFlymode(enabled bool) error {
	cmd := map[string]any{
		"action":  "set_flymode",
		"enabled": enabled,
	}
	if err := s.sendJSONCommand(cmd); err != nil {
		return err
	}
	// 更新飞行模式状态
	s.flyMode.Store(enabled)
	return nil
}

// SetCallRecording 设置来电自动接听和通话录音
func (s *SerialService) SetCallRecording(autoAnswer, record bool) error {
	cmd := map[string]any{
		"action":      "set_call_recording",
		"auto_answer": autoAnswer,
		"record":      record,
	}
	return s.sendJSONCommand(cmd)
}

// RebootMcu 重启模块
func (s *SerialService) RebootMcu() error {
	s.expectModuleReboot()
	cmd := map[string]string{"action": "reboot_mcu"}
	if err := s.sendJSONCommand(cmd); err != nil {
		s.clearExpectedModuleReboot()
		return err
	}
	s.flyMode.Store(false)
	return nil
}

func (s *SerialService) sendJSONCommand(cmd any) error {
	s.portMu.Lock()
	defer s.portMu.Unlock()

	if s.port == nil {
		return fmt.Errorf("串口未连接")
	}

	message, jsonData, err := buildCommandMessage(cmd)
	if err != nil {
		return err
	}

	_, err = s.port.Write(message)
	if err != nil {
		return fmt.Errorf("串口写入失败: %w", err)
	}
	s.logger.Debug("send command", zap.String("device_id", s.deviceID), zap.Int("bytes", len(jsonData)))

	return nil
}
