package service

import "testing"

func TestMaskPhone(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"1234", "****"},
		{"+447700900123", "+44******0123"},
		{"13800138000", "13*****8000"},
		{"123456", "**3456"},
	}
	for _, tc := range cases {
		if got := maskPhone(tc.in); got != tc.want {
			t.Errorf("maskPhone(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTruncateForLog(t *testing.T) {
	if got := truncateForLog("short", 10); got != "short" {
		t.Fatalf("got %q", got)
	}
	if got := truncateForLog("abcdefghij", 4); got != "abcd...(truncated)" {
		t.Fatalf("got %q", got)
	}
}
