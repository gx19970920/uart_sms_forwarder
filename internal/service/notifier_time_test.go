package service

import (
	"strings"
	"testing"
)

func TestFormatNotificationTimeUsesShanghaiTZFallback(t *testing.T) {
	t.Setenv("TZ", "Asia/Shanghai")

	got := formatNotificationTime(1783564540)
	if !strings.HasSuffix(got, "10:35:40") {
		t.Fatalf("expected Shanghai time ending with 10:35:40, got %q", got)
	}
}
