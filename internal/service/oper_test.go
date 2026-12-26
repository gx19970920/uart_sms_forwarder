package service

import "testing"

func TestOperatorNameFromIMSI(t *testing.T) {
	tests := []struct {
		name string
		imsi string
		want string
	}{
		{name: "CTExcel on EE UK", imsi: "234331234567890", want: "CTExcel / EE UK"},
		{name: "Chinese operator", imsi: "460031234567890", want: "中国电信"},
		{name: "unknown PLMN remains visible", imsi: "999991234567890", want: "99999"},
		{name: "short IMSI", imsi: "2343", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := operatorNameFromIMSI(tt.imsi); got != tt.want {
				t.Fatalf("operatorNameFromIMSI(%q) = %q, want %q", tt.imsi, got, tt.want)
			}
		})
	}
}
