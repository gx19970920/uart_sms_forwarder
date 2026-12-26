package service

import (
	"context"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestSendTelegramByConfigNoPanicAndNoSecretLog(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	notifier := NewNotifier(zap.New(core))

	// Missing or wrong-typed fields must return errors instead of panicking.
	if err := notifier.sendTelegramByConfig(context.Background(), map[string]interface{}{}, "hi"); err == nil {
		t.Fatalf("expected error for missing apiToken")
	}
	if err := notifier.sendTelegramByConfig(context.Background(), map[string]interface{}{
		"apiToken":     12345,
		"userid":       "42",
		"proxyEnabled": "yes",
	}, "hi"); err == nil {
		t.Fatalf("expected error for wrong-typed apiToken")
	}

	// Ensure secret token never appears in logs.
	_ = notifier.sendTelegramByConfig(context.Background(), map[string]interface{}{
		"apiToken":     "SUPER_SECRET_BOT_TOKEN_XYZ",
		"userid":       "42",
		"proxyEnabled": true,
		"proxyUrl":     "://invalid-url",
	}, "hi")

	for _, entry := range logs.All() {
		if strings.Contains(entry.Message, "SUPER_SECRET_BOT_TOKEN_XYZ") {
			t.Fatalf("secret token leaked in log message: %s", entry.Message)
		}
		for _, field := range entry.Context {
			if strings.Contains(field.String, "SUPER_SECRET_BOT_TOKEN_XYZ") {
				t.Fatalf("secret token leaked in log field %s", field.Key)
			}
		}
	}
}

func TestSendCustomWebhookNoPanicOnMissingContentType(t *testing.T) {
	notifier := NewNotifier(zap.NewNop())
	err := notifier.sendCustomWebhook(context.Background(), map[string]interface{}{
		"url":  "://bad-url",
		"body": `{"msg":"{{content}}"}`,
		// contentType intentionally omitted
	}, NotificationMessage{Type: "sms", Content: "hello"})
	if err == nil {
		t.Fatalf("expected URL error, got nil")
	}
}
