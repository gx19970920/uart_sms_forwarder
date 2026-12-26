package config

type AppConfig struct {
	JWT         JWTConfig         `json:"JWT"`
	Users       map[string]string `json:"Users"`  // 用户名 -> bcrypt加密的密码
	Serial      SerialConfig      `json:"Serial"` // 串口配置
	OIDC        *OIDCConfig       `json:"OIDC"`   // OIDC配置（可选）
	DeviceAlert DeviceAlertConfig `json:"DeviceAlert"`
}

// JWTConfig JWT配置
type JWTConfig struct {
	Secret       string `json:"Secret"`
	ExpiresHours int    `json:"ExpiresHours"`
}

// SerialConfig 串口配置
type SerialConfig struct {
	Port            string               `json:"Port"` // Legacy single-device port.
	Devices         []SerialDeviceConfig `json:"Devices"`
	DefaultDeviceID string               `json:"DefaultDeviceID"`
}

// SerialDeviceConfig identifies one physical Air780EHM module. Multi-device
// deployments must use stable, explicit ports to prevent probe collisions.
type SerialDeviceConfig struct {
	ID          string `json:"ID"`
	Name        string `json:"Name"`
	Port        string `json:"Port"`
	ICCID       string `json:"ICCID"`       // Identifies the SIM when auto discovery is enabled.
	PhoneNumber string `json:"PhoneNumber"` // Optional fallback when the carrier does not expose MSISDN.
}

// OIDCConfig OIDC认证配置
type OIDCConfig struct {
	Enabled      bool     `json:"Enabled"`      // 是否启用OIDC
	Issuer       string   `json:"Issuer"`       // OIDC Provider的Issuer URL
	ClientID     string   `json:"ClientID"`     // Client ID
	ClientSecret string   `json:"ClientSecret"` // Client Secret
	RedirectURL  string   `json:"RedirectURL"`  // 回调URL
	AllowedUsers []string `json:"AllowedUsers"` // 可选允许登录的用户列表（邮箱或用户名）
}

// DeviceAlertConfig controls the dedicated notifications for device and mobile
// network failures. Credentials belong in the private config.yaml, not source code.
type DeviceAlertConfig struct {
	Enabled                     bool           `json:"Enabled"`
	DeviceOfflineEnabled        bool           `json:"DeviceOfflineEnabled"`
	MobileNetworkEnabled        bool           `json:"MobileNetworkEnabled"`
	NetworkStatusTimeoutSeconds int            `json:"NetworkStatusTimeoutSeconds"`
	WeComBotWebhook             string         `json:"WeComBotWebhook"`
	WeComApp                    WeComAppConfig `json:"WeComApp"`
}

// WeComAppConfig configures Enterprise WeCom application messages.
type WeComAppConfig struct {
	CorpID  string `json:"CorpID"`
	AgentID int    `json:"AgentID"`
	Secret  string `json:"Secret"`
	ToUser  string `json:"ToUser"`
}
