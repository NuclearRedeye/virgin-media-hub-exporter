package main

import (
	"testing"
	"time"
)

func TestCheckFlags(t *testing.T) {
	tests := []struct {
		url     string
		timeout time.Duration
		ok      bool
	}{
		{"http://192.168.100.1", 10 * time.Second, true},
		{"https://hub.example/", time.Second, true},
		{"192.168.100.1", 10 * time.Second, false},
		{"ftp://192.168.100.1", 10 * time.Second, false},
		{"http://", 10 * time.Second, false},
		{"http://192.168.100.1/admin", 10 * time.Second, false},
		{"http://192.168.100.1/?x", 10 * time.Second, false},
		{"http://192.168.100.1#a", 10 * time.Second, false},
		{"http://user@192.168.100.1", 10 * time.Second, false},
		{"http://192.168.100.1", 0, false},
		{"http://192.168.100.1", -time.Second, false},
	}
	for _, tt := range tests {
		if err := checkFlags(tt.url, tt.timeout); (err == nil) != tt.ok {
			t.Errorf("checkFlags(%q, %v) = %v", tt.url, tt.timeout, err)
		}
	}
}

func TestEventsConfig(t *testing.T) {
	tests := []struct {
		address, hostname, timezone string
		ok                          bool
	}{
		{"logs:514", "superhub", "Europe/London", true},
		{"192.0.2.1:514", "superhub", "UTC", true},
		{"", "superhub", "Europe/London", true},
		{"logs", "superhub", "Europe/London", false},
		{"logs:", "superhub", "Europe/London", false},
		{":514", "superhub", "Europe/London", false},
		{"logs:0", "superhub", "Europe/London", false},
		{"logs:65536", "superhub", "Europe/London", false},
		{"logs:syslog", "superhub", "Europe/London", false},
		// Checked with forwarding off too, so a typo shows before it's turned on.
		{"", "super hub", "Europe/London", false},
		{"", "superhub", "Europe/Nowhere", false},
		{"logs:514", "super hub", "Europe/London", false},
		{"logs:514", "superhub", "Europe/Nowhere", false},
	}
	for _, tt := range tests {
		if _, _, err := eventsConfig(tt.address, tt.hostname, tt.timezone); (err == nil) != tt.ok {
			t.Errorf("eventsConfig(%q, %q, %q) = %v", tt.address, tt.hostname, tt.timezone, err)
		}
	}
}
