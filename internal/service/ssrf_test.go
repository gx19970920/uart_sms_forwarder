package service

import "testing"

func TestValidateExternalURLBlocksSSRFTargets(t *testing.T) {
	blocked := []string{
		"http://127.0.0.1:8080/hook",
		"http://localhost/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal",
		"http://192.168.1.1/router",
		"file:///etc/passwd",
		"gopher://127.0.0.1:6379/",
		"http://[::1]/test",
	}
	for _, raw := range blocked {
		if _, err := validateExternalURL(raw); err == nil {
			t.Errorf("validateExternalURL(%q) expected error, got nil", raw)
		}
	}

	if _, err := validateExternalURL("https://8.8.8.8/hook"); err != nil {
		t.Errorf("expected public IP URL allowed, got error: %v", err)
	}
}
