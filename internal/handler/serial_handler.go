package handler

import (
	"net/http"

	"github.com/dushixiang/uart_sms_forwarder/internal/service"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

type SerialHandler struct {
	logger        *zap.Logger
	serialManager *service.SerialManager
}

func NewSerialHandler(logger *zap.Logger, serialManager *service.SerialManager) *SerialHandler {
	return &SerialHandler{logger: logger, serialManager: serialManager}
}

type SendSMSRequest struct {
	DeviceID string `json:"deviceId"`
	To       string `json:"to"`
	Content  string `json:"content"`
}

func (h *SerialHandler) SendSMS(c echo.Context) error {
	var req SendSMSRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "请求参数错误"})
	}
	if req.To == "" || req.Content == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "手机号和内容不能为空"})
	}
	serialService, err := h.serialManager.Device(req.DeviceID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	if _, err := serialService.SendSMS(req.To, req.Content); err != nil {
		h.logger.Error("发送短信失败", zap.String("device_id", serialService.DeviceID()), zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "发送失败"})
	}
	return c.JSON(http.StatusOK, map[string]string{"message": "发送成功"})
}

// GetStatus keeps the original single-device response shape. device_id is
// optional and defaults to the configured default device.
func (h *SerialHandler) GetStatus(c echo.Context) error {
	data, err := h.serialManager.GetStatus(c.QueryParam("device_id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, data)
}

func (h *SerialHandler) GetStatuses(c echo.Context) error {
	data, err := h.serialManager.GetAllStatuses()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, data)
}

type SetFlymodeRequest struct {
	DeviceID string `json:"deviceId"`
	Enabled  bool   `json:"enabled"`
}

func (h *SerialHandler) SetFlymode(c echo.Context) error {
	var req SetFlymodeRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "请求参数错误"})
	}
	serialService, err := h.serialManager.Device(req.DeviceID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	if err := serialService.SetFlymode(req.Enabled); err != nil {
		h.logger.Error("设置飞行模式失败", zap.String("device_id", serialService.DeviceID()), zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	go serialService.RequestCacheUpdate()
	return c.JSON(http.StatusOK, map[string]any{})
}

type SetCallRecordingRequest struct {
	DeviceID   string `json:"deviceId"`
	AutoAnswer bool   `json:"autoAnswer"`
	Record     bool   `json:"record"`
}

func (h *SerialHandler) SetCallRecording(c echo.Context) error {
	var req SetCallRecordingRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "请求参数错误"})
	}
	serialService, err := h.serialManager.Device(req.DeviceID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	if err := serialService.SetCallRecording(req.AutoAnswer, req.Record); err != nil {
		h.logger.Error("设置通话录音失败", zap.String("device_id", serialService.DeviceID()), zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{})
}

func (h *SerialHandler) RebootMcu(c echo.Context) error {
	serialService, err := h.serialManager.Device(c.QueryParam("device_id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	if err := serialService.RebootMcu(); err != nil {
		h.logger.Error("重启模块失败", zap.String("device_id", serialService.DeviceID()), zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	go serialService.RequestCacheUpdate()
	return c.JSON(http.StatusOK, map[string]any{})
}
