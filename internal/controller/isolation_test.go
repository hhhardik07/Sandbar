package controller

import "testing"

func TestParseIsolationLogs(t *testing.T) {
	tests := []struct {
		name string
		logs string
		want bool
	}{
		{"both controls pass", "NEGATIVE_OK\nPOSITIVE_OK\n", true},
		{"app reachable", "NEGATIVE_FAILED\nPOSITIVE_OK\n", false},
		{"probe network broken", "NEGATIVE_OK\nPOSITIVE_FAILED\n", false},
		{"nothing", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseIsolationLogs(tt.logs); got != tt.want {
				t.Fatalf("parseIsolationLogs(%q) = %v, want %v", tt.logs, got, tt.want)
			}
		})
	}
}
