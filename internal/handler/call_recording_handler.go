package handler

import (
	"net/http"

	"github.com/dushixiang/uart_sms_forwarder/internal/service"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

type CallRecordingHandler struct {
	logger  *zap.Logger
	service *service.CallRecordingService
}

func NewCallRecordingHandler(logger *zap.Logger, service *service.CallRecordingService) *CallRecordingHandler {
	return &CallRecordingHandler{logger: logger, service: service}
}

func (h *CallRecordingHandler) List(c echo.Context) error {
	items, err := h.service.List(c.Request().Context())
	if err != nil {
		h.logger.Error("list call recordings failed", zap.Error(err))
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "获取录音列表失败"})
	}
	return c.JSON(http.StatusOK, items)
}

func (h *CallRecordingHandler) Download(c echo.Context) error {
	id := c.Param("id")
	direction := c.Param("direction")
	path, err := h.service.FilePath(id, direction)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.Attachment(path, id+"-"+direction+".pcm")
}

func (h *CallRecordingHandler) Delete(c echo.Context) error {
	id := c.Param("id")
	if err := h.service.Delete(c.Request().Context(), id); err != nil {
		h.logger.Error("delete call recording failed", zap.String("id", id), zap.Error(err))
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]string{"message": "deleted"})
}
