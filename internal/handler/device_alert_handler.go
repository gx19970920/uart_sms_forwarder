package handler

import (
	"net/http"
	"strings"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"github.com/dushixiang/uart_sms_forwarder/internal/service"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

type DeviceAlertHandler struct {
	logger          *zap.Logger
	propertyService *service.PropertyService
	serialManager   *service.SerialManager
	notifier        *service.Notifier
}

func NewDeviceAlertHandler(logger *zap.Logger, propertyService *service.PropertyService, serialManager *service.SerialManager, notifier *service.Notifier) *DeviceAlertHandler {
	return &DeviceAlertHandler{
		logger:          logger,
		propertyService: propertyService,
		serialManager:   serialManager,
		notifier:        notifier,
	}
}

type deviceAlertWeComAppInput struct {
	CorpID  string `json:"corpId"`
	AgentID int    `json:"agentId"`
	Secret  string `json:"secret"`
	ToUser  string `json:"toUser"`
}

type deviceAlertConfigInput struct {
	Enabled                     bool                     `json:"enabled"`
	DeviceOfflineEnabled        bool                     `json:"deviceOfflineEnabled"`
	MobileNetworkEnabled        bool                     `json:"mobileNetworkEnabled"`
	NetworkStatusTimeoutSeconds int                      `json:"networkStatusTimeoutSeconds"`
	WeComBotWebhook             string                   `json:"weComBotWebhook"`
	ClearWeComBotWebhook        bool                     `json:"clearWeComBotWebhook"`
	WeComApp                    deviceAlertWeComAppInput `json:"weComApp"`
	ClearWeComAppSecret         bool                     `json:"clearWeComAppSecret"`
}

type deviceAlertWeComAppResponse struct {
	CorpID           string `json:"corpId"`
	AgentID          int    `json:"agentId"`
	ToUser           string `json:"toUser"`
	SecretConfigured bool   `json:"secretConfigured"`
}

type deviceAlertConfigResponse struct {
	Enabled                     bool                        `json:"enabled"`
	DeviceOfflineEnabled        bool                        `json:"deviceOfflineEnabled"`
	MobileNetworkEnabled        bool                        `json:"mobileNetworkEnabled"`
	NetworkStatusTimeoutSeconds int                         `json:"networkStatusTimeoutSeconds"`
	WeComBotWebhookConfigured   bool                        `json:"weComBotWebhookConfigured"`
	WeComApp                    deviceAlertWeComAppResponse `json:"weComApp"`
}

func deviceAlertResponse(cfg config.DeviceAlertConfig) deviceAlertConfigResponse {
	return deviceAlertConfigResponse{
		Enabled:                     cfg.Enabled,
		DeviceOfflineEnabled:        cfg.DeviceOfflineEnabled,
		MobileNetworkEnabled:        cfg.MobileNetworkEnabled,
		NetworkStatusTimeoutSeconds: cfg.NetworkStatusTimeoutSeconds,
		WeComBotWebhookConfigured:   strings.TrimSpace(cfg.WeComBotWebhook) != "",
		WeComApp: deviceAlertWeComAppResponse{
			CorpID:           cfg.WeComApp.CorpID,
			AgentID:          cfg.WeComApp.AgentID,
			ToUser:           cfg.WeComApp.ToUser,
			SecretConfigured: strings.TrimSpace(cfg.WeComApp.Secret) != "",
		},
	}
}

func (h *DeviceAlertHandler) Get(c echo.Context) error {
	cfg, err := h.propertyService.GetDeviceAlertConfig(c.Request().Context())
	if err != nil {
		h.logger.Error("get device alert config failed", zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "获取设备告警配置失败"})
	}
	return c.JSON(http.StatusOK, deviceAlertResponse(cfg))
}

func (h *DeviceAlertHandler) Update(c echo.Context) error {
	var req deviceAlertConfigInput
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "设备告警配置格式无效"})
	}
	if req.NetworkStatusTimeoutSeconds < 15 || req.NetworkStatusTimeoutSeconds > 3600 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "网络状态超时必须在 15 到 3600 秒之间"})
	}
	if req.WeComApp.AgentID < 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "AgentId 不能为负数"})
	}

	previous, err := h.propertyService.GetDeviceAlertConfig(c.Request().Context())
	if err != nil {
		h.logger.Error("get device alert config before update failed", zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "读取现有设备告警配置失败"})
	}

	cfg := config.DeviceAlertConfig{
		Enabled:                     req.Enabled,
		DeviceOfflineEnabled:        req.DeviceOfflineEnabled,
		MobileNetworkEnabled:        req.MobileNetworkEnabled,
		NetworkStatusTimeoutSeconds: req.NetworkStatusTimeoutSeconds,
		WeComApp: config.WeComAppConfig{
			CorpID:  strings.TrimSpace(req.WeComApp.CorpID),
			AgentID: req.WeComApp.AgentID,
			ToUser:  strings.TrimSpace(req.WeComApp.ToUser),
		},
	}
	if cfg.Enabled && !cfg.DeviceOfflineEnabled && !cfg.MobileNetworkEnabled {
		cfg.Enabled = false
	}

	if req.ClearWeComBotWebhook {
		cfg.WeComBotWebhook = ""
	} else if webhook := strings.TrimSpace(req.WeComBotWebhook); webhook != "" {
		cfg.WeComBotWebhook = webhook
	} else {
		cfg.WeComBotWebhook = previous.WeComBotWebhook
	}

	if req.ClearWeComAppSecret {
		cfg.WeComApp.Secret = ""
	} else if secret := strings.TrimSpace(req.WeComApp.Secret); secret != "" {
		cfg.WeComApp.Secret = secret
	} else {
		cfg.WeComApp.Secret = previous.WeComApp.Secret
	}

	cfg = service.NormalizeDeviceAlertConfig(cfg)
	if err := h.propertyService.SaveDeviceAlertConfig(c.Request().Context(), cfg); err != nil {
		h.logger.Error("save device alert config failed", zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "保存设备告警配置失败"})
	}
	h.serialManager.UpdateDeviceAlertConfig(cfg)

	return c.JSON(http.StatusOK, deviceAlertResponse(cfg))
}

func (h *DeviceAlertHandler) Test(c echo.Context) error {
	cfg, err := h.propertyService.GetDeviceAlertConfig(c.Request().Context())
	if err != nil {
		h.logger.Error("get device alert config before test failed", zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "读取设备告警配置失败"})
	}

	const message = "🔔 设备异常提醒测试\n----\n企业微信通知通道连接正常"
	switch c.Param("channel") {
	case "bot":
		if err := h.notifier.SendWeComWebhook(c.Request().Context(), cfg.WeComBotWebhook, message); err != nil {
			h.logger.Error("test device alert bot failed", zap.Error(err))
			return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
	case "app":
		if err := h.notifier.SendWeComApp(c.Request().Context(), cfg.WeComApp, message); err != nil {
			h.logger.Error("test device alert application failed", zap.Error(err))
			return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
	default:
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "不支持的测试通道"})
	}

	return c.JSON(http.StatusOK, map[string]string{"message": "测试通知已发送"})
}
