package handler

import (
	"encoding/json"
	"testing"

	"github.com/dushixiang/uart_sms_forwarder/internal/models"
)

func TestMaskNotificationChannels(t *testing.T) {
	raw := `[
		{"type":"telegram","enabled":true,"config":{"apiToken":"secret-token-123","userid":"42","proxyEnabled":true,"proxyUrl":"http://127.0.0.1:7890","proxyUsername":"u","proxyPassword":"pw"}},
		{"type":"dingtalk","enabled":false,"config":{"secretKey":"dt-key","signSecret":""}}
	]`

	masked, err := maskNotificationChannels(raw)
	if err != nil {
		t.Fatalf("maskNotificationChannels error: %v", err)
	}
	if len(masked) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(masked))
	}

	tg := masked[0].Config
	if tg["apiToken"] != "" || tg["apiTokenConfigured"] != true {
		t.Fatalf("telegram apiToken not properly masked: %#v", tg)
	}
	if tg["proxyPassword"] != "" || tg["proxyPasswordConfigured"] != true {
		t.Fatalf("telegram proxyPassword not properly masked: %#v", tg)
	}
	if tg["userid"] != "42" {
		t.Fatalf("non-secret field userid should be preserved, got %#v", tg["userid"])
	}

	dt := masked[1].Config
	if dt["secretKey"] != "" || dt["secretKeyConfigured"] != true {
		t.Fatalf("dingtalk secretKey not properly masked: %#v", dt)
	}
	if dt["signSecret"] != "" || dt["signSecretConfigured"] != false {
		t.Fatalf("dingtalk signSecretConfigured should be false, got %#v", dt)
	}
}

func TestValidateAndMergeNotificationChannels(t *testing.T) {
	existing := []models.NotificationChannelConfig{
		{
			Type:    "telegram",
			Enabled: true,
			Config: map[string]interface{}{
				"apiToken":      "existing-token",
				"proxyPassword": "existing-proxy-password",
				"userid":        "99",
			},
		},
	}

	// Empty submitted secrets preserve stored values unless clear* is true.
	merged, err := validateAndMergeNotificationChannels([]map[string]interface{}{
		{
			"type":    "telegram",
			"enabled": true,
			"config": map[string]interface{}{
				"apiToken":           "",
				"apiTokenConfigured": true,
				"clearProxyPassword": true,
				"proxyPassword":      "",
				"userid":             "99",
				"proxyEnabled":       false,
			},
		},
	}, existing)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if merged[0].Config["apiToken"] != "existing-token" {
		t.Fatalf("expected existing apiToken preserved, got %#v", merged[0].Config["apiToken"])
	}
	if merged[0].Config["proxyPassword"] != "" {
		t.Fatalf("expected proxyPassword cleared, got %#v", merged[0].Config["proxyPassword"])
	}
	if _, leaked := merged[0].Config["apiTokenConfigured"]; leaked {
		t.Fatalf("UI metadata flag should not be persisted")
	}

	// Reject unknown channel type.
	if _, err := validateAndMergeNotificationChannels([]map[string]interface{}{
		{"type": "unknown", "enabled": true, "config": map[string]interface{}{}},
	}, nil); err == nil {
		t.Fatalf("expected error for unknown channel type")
	}

	// Reject non-http(s) webhook URL.
	if _, err := validateAndMergeNotificationChannels([]map[string]interface{}{
		{"type": "webhook", "enabled": true, "config": map[string]interface{}{"url": "file:///etc/passwd"}},
	}, nil); err == nil {
		t.Fatalf("expected error for invalid webhook scheme")
	}

	// Reject non-array value.
	var bad json.RawMessage = []byte(`"not-an-array"`)
	if _, err := validateAndMergeNotificationChannels(bad, nil); err == nil {
		t.Fatalf("expected error for non-array payload")
	}
}
