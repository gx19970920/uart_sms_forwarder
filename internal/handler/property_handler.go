package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/internal/models"
	"github.com/dushixiang/uart_sms_forwarder/internal/service"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

var notificationSecretFields = map[string][]string{
	"dingtalk": {"secretKey", "signSecret"},
	"wecom":    {"secretKey"},
	"feishu":   {"secretKey", "signSecret"},
	"email":    {"password"},
	"telegram": {"apiToken", "proxyPassword"},
}

var allowedNotificationTypes = map[string]bool{
	"dingtalk": true,
	"wecom":    true,
	"feishu":   true,
	"webhook":  true,
	"email":    true,
	"telegram": true,
}

type PropertyHandler struct {
	logger   *zap.Logger
	service  *service.PropertyService
	notifier *service.Notifier
}

func NewPropertyHandler(logger *zap.Logger, service *service.PropertyService, notifier *service.Notifier) *PropertyHandler {
	return &PropertyHandler{
		logger:   logger,
		service:  service,
		notifier: notifier,
	}
}

func maskNotificationChannels(raw string) ([]models.NotificationChannelConfig, error) {
	if raw == "" {
		return []models.NotificationChannelConfig{}, nil
	}
	var channels []models.NotificationChannelConfig
	if err := json.Unmarshal([]byte(raw), &channels); err != nil {
		return nil, err
	}
	masked := make([]models.NotificationChannelConfig, len(channels))
	for i, ch := range channels {
		cfgCopy := make(map[string]interface{}, len(ch.Config)+2)
		for k, v := range ch.Config {
			cfgCopy[k] = v
		}
		for _, secretKey := range notificationSecretFields[ch.Type] {
			val, _ := cfgCopy[secretKey].(string)
			configured := strings.TrimSpace(val) != ""
			cfgCopy[secretKey] = ""
			cfgCopy[secretKey+"Configured"] = configured
		}
		masked[i] = models.NotificationChannelConfig{
			Type:    ch.Type,
			Enabled: ch.Enabled,
			Config:  cfgCopy,
		}
	}
	return masked, nil
}

func validateAndMergeNotificationChannels(raw interface{}, existing []models.NotificationChannelConfig) ([]models.NotificationChannelConfig, error) {
	payload, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("无效的通知渠道配置")
	}
	var incoming []models.NotificationChannelConfig
	if err := json.Unmarshal(payload, &incoming); err != nil {
		return nil, fmt.Errorf("通知渠道配置格式错误")
	}

	existingByType := make(map[string]models.NotificationChannelConfig, len(existing))
	for _, ch := range existing {
		existingByType[ch.Type] = ch
	}

	result := make([]models.NotificationChannelConfig, 0, len(incoming))
	seen := make(map[string]bool, len(incoming))
	for _, ch := range incoming {
		if !allowedNotificationTypes[ch.Type] {
			return nil, fmt.Errorf("不支持的通知渠道类型: %s", ch.Type)
		}
		if seen[ch.Type] {
			return nil, fmt.Errorf("存在重复的通知渠道类型: %s", ch.Type)
		}
		seen[ch.Type] = true

		cfg := make(map[string]interface{}, len(ch.Config))
		for k, v := range ch.Config {
			if strings.HasSuffix(k, "Configured") || strings.HasPrefix(k, "clear") {
				continue
			}
			cfg[k] = v
		}

		// Preserve stored secrets when the client submits an empty value without explicitly clearing.
		if prev, ok := existingByType[ch.Type]; ok {
			for _, secretKey := range notificationSecretFields[ch.Type] {
				clearFlagKey := "clear" + strings.ToUpper(secretKey[:1]) + secretKey[1:]
				shouldClear, _ := ch.Config[clearFlagKey].(bool)
				submitted, _ := cfg[secretKey].(string)
				if shouldClear {
					cfg[secretKey] = ""
					continue
				}
				if submitted == "" {
					if prevVal, ok := prev.Config[secretKey].(string); ok && prevVal != "" {
						cfg[secretKey] = prevVal
					}
				}
			}
		}

		if ch.Type == "webhook" {
			if rawURL, _ := cfg["url"].(string); rawURL != "" {
				parsed, err := url.Parse(rawURL)
				if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
					return nil, fmt.Errorf("Webhook URL 必须是有效的 http/https 地址")
				}
			}
		}

		if ch.Type == "telegram" {
			if proxyEnabled, _ := cfg["proxyEnabled"].(bool); proxyEnabled {
				if proxyURL, _ := cfg["proxyUrl"].(string); strings.TrimSpace(proxyURL) != "" {
					parsed, err := url.Parse(proxyURL)
					if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "socks5") || parsed.Host == "" {
						return nil, fmt.Errorf("Telegram 代理地址必须是有效的 http/https/socks5 URL")
					}
				}
			}
		}

		result = append(result, models.NotificationChannelConfig{
			Type:    ch.Type,
			Enabled: ch.Enabled,
			Config:  cfg,
		})
	}
	return result, nil
}

// GetProperty 获取属性（返回 JSON 值）
func (h *PropertyHandler) GetProperty(c echo.Context) error {
	id := c.Param("id")
	if id == service.PropertyIDDeviceAlertConfig {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "配置不存在"})
	}

	property, err := h.service.Get(c.Request().Context(), id)
	if err != nil {
		h.logger.Error("获取属性失败", zap.String("id", id), zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "获取属性失败",
		})
	}

	var value interface{}
	if id == service.PropertyIDNotificationChannels {
		masked, err := maskNotificationChannels(property.Value)
		if err != nil {
			h.logger.Error("解析通知渠道配置失败", zap.String("id", id), zap.Error(err))
			return c.JSON(http.StatusInternalServerError, map[string]string{
				"error": "解析属性值失败",
			})
		}
		value = masked
	} else if property.Value != "" {
		if err := json.Unmarshal([]byte(property.Value), &value); err != nil {
			h.logger.Error("解析属性值失败", zap.String("id", id), zap.Error(err))
			return c.JSON(http.StatusInternalServerError, map[string]string{
				"error": "解析属性值失败",
			})
		}
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"id":    property.ID,
		"name":  property.Name,
		"value": value,
	})
}

// SetProperty 设置属性
func (h *PropertyHandler) SetProperty(c echo.Context) error {
	id := c.Param("id")
	if id == service.PropertyIDDeviceAlertConfig {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "配置不存在"})
	}

	var req struct {
		Name  string      `json:"name"`
		Value interface{} `json:"value"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "无效的请求参数",
		})
	}

	valueToSave := req.Value
	if id == service.PropertyIDNotificationChannels {
		existing, err := h.service.GetNotificationChannelConfigs(c.Request().Context())
		if err != nil {
			existing = nil
		}
		merged, err := validateAndMergeNotificationChannels(req.Value, existing)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{
				"error": err.Error(),
			})
		}
		valueToSave = merged
	}

	if err := h.service.Set(c.Request().Context(), id, req.Name, valueToSave); err != nil {
		h.logger.Error("设置属性失败", zap.String("id", id), zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "设置属性失败",
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"message": "设置成功",
	})
}

// TestNotificationChannel 测试通知渠道（从数据库读取配置）
func (h *PropertyHandler) TestNotificationChannel(c echo.Context) error {
	channelType := c.Param("type")
	if channelType == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "缺少渠道类型参数",
		})
	}

	ctx := c.Request().Context()

	channels, err := h.service.GetNotificationChannelConfigs(c.Request().Context())
	if err != nil {
		h.logger.Error("获取通知渠道配置失败", zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "获取通知渠道配置失败",
		})
	}

	// 查找指定类型的渠道
	var targetChannel *models.NotificationChannelConfig
	for i := range channels {
		if channels[i].Type == channelType {
			targetChannel = &channels[i]
			break
		}
	}

	if targetChannel == nil {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "通知渠道不存在，请先配置",
		})
	}

	if !targetChannel.Enabled {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "通知渠道未启用",
		})
	}

	// 发送测试消息
	message := "这是一条测试通知消息"

	var sendErr error
	switch targetChannel.Type {
	case "dingtalk":
		sendErr = h.notifier.SendDingTalkByConfig(ctx, targetChannel.Config, message)
	case "wecom":
		sendErr = h.notifier.SendWeComByConfig(ctx, targetChannel.Config, message)
	case "feishu":
		sendErr = h.notifier.SendFeishuByConfig(ctx, targetChannel.Config, message)
	case "webhook":
		sendErr = h.notifier.SendWebhookByConfig(ctx, targetChannel.Config, service.NotificationMessage{
			Type:      "sms",
			From:      "13800001234",
			Content:   message,
			Timestamp: time.Now().Unix(),
		})
	case "email":
		sendErr = h.notifier.SendEmailByConfig(ctx, targetChannel.Config, message)
	case "telegram":
		sendErr = h.notifier.SendTelegramByConfig(ctx, targetChannel.Config, message)

	default:
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "不支持的通知渠道类型",
		})
	}

	if sendErr != nil {
		h.logger.Error("发送测试通知失败", zap.String("type", channelType), zap.Error(sendErr))
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "发送测试通知失败: " + sendErr.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"message": "测试通知已发送",
	})
}
