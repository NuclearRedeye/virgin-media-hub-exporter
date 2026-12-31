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
