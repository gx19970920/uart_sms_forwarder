package service

import (
	"strings"
)

// maskPhone masks a phone number for logs while keeping the last 4 characters
// so operators can still correlate issues without exposing full numbers.
func maskPhone(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= 4 {
		return strings.Repeat("*", len(runes))
	}
	prefixLen := 0
	if runes[0] == '+' && len(runes) > 6 {
		prefixLen = 3
	} else if len(runes) >= 9 {
		prefixLen = 2
	}
	masked := len(runes) - prefixLen - 4
	if masked < 1 {
		prefixLen = 0
		masked = len(runes) - 4
	}
	return string(runes[:prefixLen]) + strings.Repeat("*", masked) + string(runes[len(runes)-4:])
}

// truncateForLog caps untrusted text (such as upstream error bodies) for logs/errors.
func truncateForLog(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "...(truncated)"
}
