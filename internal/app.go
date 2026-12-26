package internal

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"github.com/dushixiang/uart_sms_forwarder/internal/handler"
	"github.com/dushixiang/uart_sms_forwarder/internal/middleware"
	"github.com/dushixiang/uart_sms_forwarder/internal/models"
	"github.com/dushixiang/uart_sms_forwarder/internal/repo"
	"github.com/dushixiang/uart_sms_forwarder/internal/service"
	"github.com/dushixiang/uart_sms_forwarder/internal/version"
	"github.com/dushixiang/uart_sms_forwarder/web"
	"github.com/go-orz/orz"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	echomiddleware "github.com/labstack/echo/v4/middleware"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Handlers 所有Handler的集合
type Handlers struct {
	Auth          *handler.AuthHandler
	Property      *handler.PropertyHandler
	TextMessage   *handler.TextMessageHandler
	Serial        *handler.SerialHandler
	ScheduledTask *handler.ScheduledTaskHandler
	CallRecording *handler.CallRecordingHandler
	DeviceAlert   *handler.DeviceAlertHandler
}

func Run(configPath string) {
	err := orz.Quick(configPath, setup)
	if err != nil {
		log.Fatal(err)
	}
}

func setup(app *orz.App) error {
	logger := app.Logger()
	db := app.GetDatabase()

	// Check the data mount before migrations or configuration writes touch it.
	storageGuard, err := service.NewStorageGuard("./data")
	if err != nil {
		return fmt.Errorf("persistent data storage is unavailable: %w", err)
	}
	// 1. SQLite 并发与可靠性配置（WAL、busy_timeout、单写连接池）+ 数据库迁移
	if err := configureSQLite(db, logger); err != nil {
		logger.Warn("配置 SQLite PRAGMA 失败", zap.Error(err))
	}
	if err := autoMigrate(db); err != nil {
		logger.Error("数据库迁移失败", zap.Error(err))
		return err
	}

	// 2. 读取应用配置
	var appConfig config.AppConfig
	_config := app.GetConfig()
	if _config != nil {
		if err := _config.App.Unmarshal(&appConfig); err != nil {
			logger.Error("读取配置失败", zap.Error(err))
			return err
		}
	}

	// 3. 设置默认值
	setDefaultConfig(&appConfig, logger)

	// 4. 初始化 Repository
	textMessageRepo := repo.NewTextMessageRepo(db)

	// 5. 初始化 Service
	propertyService := service.NewPropertyService(logger, db)
	notifier := service.NewNotifier(logger)
	notificationOutbox := service.NewNotificationOutbox(logger, db, propertyService, notifier)
	textMessageService := service.NewTextMessageService(logger, textMessageRepo)

	// 初始化默认配置
	ctx := context.Background()
	if err := propertyService.InitializeDefaultConfigs(ctx); err != nil {
		logger.Error("初始化默认配置失败", zap.Error(err))
	}

	// 6. 初始化串口服务
	if err := propertyService.InitializeDeviceAlertConfig(ctx, appConfig.DeviceAlert); err != nil {
		logger.Error("初始化设备告警配置失败", zap.Error(err))
	}
	deviceAlertConfig, err := propertyService.GetDeviceAlertConfig(ctx)
	if err != nil {
		logger.Error("读取设备告警配置失败，使用文件配置", zap.Error(err))
		deviceAlertConfig = service.NormalizeDeviceAlertConfig(appConfig.DeviceAlert)
	}

	serialManager, err := service.NewSerialManager(
		logger,
		appConfig.Serial,
		textMessageService,
		notifier,
		propertyService,
		deviceAlertConfig,
	)
	if err != nil {
		return err
	}
	// 7. 初始化定时任务服务
	schedulerService := service.NewSchedulerService(
		logger,
		db,
		serialManager,
	)
	serialManager.SetScheduledTaskStatusUpdater(schedulerService.UpdateLastRunStatusByMsgId)
	serialManager.SetNotificationOutbox(notificationOutbox)

	// 8. 初始化 OIDC 和 Account Service
	oidcService := service.NewOIDCService(logger, &appConfig)
	accountService := service.NewAccountService(logger, oidcService, &appConfig)

	// 9. 初始化 Handler
	authHandler := handler.NewAuthHandler(logger, accountService)
	propertyHandler := handler.NewPropertyHandler(logger, propertyService, notifier)
	textMessageHandler := handler.NewTextMessageHandler(logger, textMessageService, textMessageRepo)
	serialHandler := handler.NewSerialHandler(logger, serialManager)
	scheduledTaskHandler := handler.NewScheduledTaskHandler(logger, schedulerService)
	callRecordingHandler := handler.NewCallRecordingHandler(logger, serialManager.RecordingService())
	deviceAlertHandler := handler.NewDeviceAlertHandler(logger, propertyService, serialManager, notifier)

	handlers := &Handlers{
		Auth:          authHandler,
		Property:      propertyHandler,
		TextMessage:   textMessageHandler,
		Serial:        serialHandler,
		ScheduledTask: scheduledTaskHandler,
		CallRecording: callRecordingHandler,
		DeviceAlert:   deviceAlertHandler,
	}

	// 10. 设置 API 路由
	setupApi(app, handlers, &appConfig, logger)

	// 11. 启动后台服务
	background := context.Background()
	// 启动串口服务
	// A removable storage mount is recovered through one Docker-managed restart.
	go storageGuard.Monitor(background, func(reason error) {
		logger.Error("persistent storage changed; restarting container to recover", zap.Error(reason))
		os.Exit(1)
	})

	notificationOutbox.Start()
	go serialManager.Start()

	// 启动定时任务服务
	if err := schedulerService.Start(background); err != nil {
		logger.Error("启动定时任务服务失败", zap.Error(err))
	} else {
		logger.Info("定时任务服务启动成功")
	}

	logger.Info("应用启动完成")
	return nil
}

// setDefaultConfig 设置默认配置
func setDefaultConfig(appConfig *config.AppConfig, logger *zap.Logger) {
	// JWT 默认值
	if appConfig.JWT.Secret == "" {
		appConfig.JWT.Secret = uuid.NewString()
		logger.Warn("未配置JWT密钥，使用随机UUID")
	}
	if appConfig.JWT.ExpiresHours == 0 {
		appConfig.JWT.ExpiresHours = 168 // 7天
	}
}

// configureSQLite optimizes SQLite concurrency and durability for multi-goroutine access.
func configureSQLite(db *gorm.DB, logger *zap.Logger) error {
	if db.Dialector == nil || db.Dialector.Name() != "sqlite" {
		return nil
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, p := range pragmas {
		if err := db.Exec(p).Error; err != nil {
			logger.Warn("执行 SQLite PRAGMA 失败", zap.String("pragma", p), zap.Error(err))
			return err
		}
	}
	return nil
}

// autoMigrate 数据库迁移
func autoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&models.Property{},
		&models.TextMessage{},
		&models.ScheduledTask{},
		&models.TaskRun{},
		&models.TaskRunItem{},
		&models.NotificationDelivery{},
	)
}

// setupApi 设置API路由
func setupApi(app *orz.App, handlers *Handlers, appConfig *config.AppConfig, logger *zap.Logger) {
	e := app.GetEcho()
	e.Use(echomiddleware.BodyLimit("2M"))
	e.Use(echomiddleware.Secure())

	e.Use(echomiddleware.StaticWithConfig(echomiddleware.StaticConfig{
		Skipper: func(c echo.Context) bool {
			reqPath := c.Request().URL.Path
			if reqPath == "/api" || strings.HasPrefix(reqPath, "/api/") {
				return true
			}
			if reqPath == "/health" || strings.HasPrefix(reqPath, "/health/") {
				return true
			}
			return false
		},
		Index:      "index.html",
		HTML5:      true,
		Browse:     false,
		IgnoreBase: false,
		Filesystem: http.FS(web.Assets()),
	}))

	// 登录与认证路由限流（防暴力破解与 stateStore 刷爆）
	authLimiter := echomiddleware.RateLimiter(echomiddleware.NewRateLimiterMemoryStoreWithConfig(
		echomiddleware.RateLimiterMemoryStoreConfig{
			Rate:  2,
			Burst: 10,
		},
	))
	e.POST("/api/login", handlers.Auth.Login, authLimiter)
	e.GET("/api/auth/config", handlers.Auth.GetAuthConfig)
	e.GET("/api/auth/oidc/url", handlers.Auth.GetOIDCAuthURL, authLimiter)
	e.POST("/api/auth/oidc/callback", handlers.Auth.OIDCCallback, authLimiter)

	// API 路由组（需要认证）
	api := e.Group("/api")
	api.Use(middleware.JWTMiddleware(appConfig.JWT.Secret, logger))

	// Version
	api.GET("/version", func(c echo.Context) error {
		return c.JSON(http.StatusOK, echo.Map{
			"version": version.GetVersion(),
		})
	})

	// Property API
	api.GET("/properties/:id", handlers.Property.GetProperty)
	api.PUT("/properties/:id", handlers.Property.SetProperty)
	api.POST("/notifications/:type/test", handlers.Property.TestNotificationChannel)
	api.GET("/device-alert-config", handlers.DeviceAlert.Get)
	api.PUT("/device-alert-config", handlers.DeviceAlert.Update)
	api.POST("/device-alert-config/test/:channel", handlers.DeviceAlert.Test)

	// TextMessage API
	api.GET("/messages/stats", handlers.TextMessage.GetStats)
	api.GET("/messages/conversations", handlers.TextMessage.GetConversations)
	api.GET("/messages/conversations/:peer/messages", handlers.TextMessage.GetConversationMessages)
	api.DELETE("/messages/conversations/:peer", handlers.TextMessage.DeleteConversation)
	api.DELETE("/messages/:id", handlers.TextMessage.Delete)
	api.DELETE("/messages", handlers.TextMessage.Clear)

	// Serial API
	api.POST("/serial/sms", handlers.Serial.SendSMS)
	api.GET("/serial/status", handlers.Serial.GetStatus) // 包含移动网络信息
	api.GET("/serial/statuses", handlers.Serial.GetStatuses)
	api.POST("/serial/flymode", handlers.Serial.SetFlymode)
	api.POST("/serial/call-recording", handlers.Serial.SetCallRecording)
	api.POST("/serial/reboot", handlers.Serial.RebootMcu)

	// Call Recording API
	api.GET("/call-recordings", handlers.CallRecording.List)
	api.GET("/call-recordings/:id/:direction", handlers.CallRecording.Download)
	api.DELETE("/call-recordings/:id", handlers.CallRecording.Delete)

	// ScheduledTask API (RESTful)
	api.GET("/scheduled-tasks", handlers.ScheduledTask.List)
	api.GET("/scheduled-tasks/:id", handlers.ScheduledTask.Get)
	api.POST("/scheduled-tasks", handlers.ScheduledTask.Create)
	api.PUT("/scheduled-tasks/:id", handlers.ScheduledTask.Update)
	api.DELETE("/scheduled-tasks/:id", handlers.ScheduledTask.Delete)
	api.POST("/scheduled-tasks/:id/trigger", handlers.ScheduledTask.Trigger)

	// 健康检查接口（无需认证）
	e.GET("/health", func(c echo.Context) error {
		return c.JSON(200, map[string]string{
			"status": "ok",
		})
	})
}
