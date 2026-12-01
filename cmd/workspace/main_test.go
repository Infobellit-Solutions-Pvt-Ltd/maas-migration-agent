package main

import (
	"bytes"
	"context"
	"testing"
)

func TestRunRejectsNonLoopbackAddress(t *testing.T) {
	tests := []struct {
		addr string
		ok   bool
	}{
		{"127.0.0.1:8080", true}, {"localhost:8080", true}, {"[::1]:8080", true},
		{"0.0.0.0:8080", false}, {":8080", false}, {"10.0.0.5:8080", false}, {"example.com:80", false},
	}
	for _, tc := range tests {
		if got := loopback(tc.addr); got != tc.ok {
			t.Errorf("loopback(%q) = %v, want %v", tc.addr, got, tc.ok)
		}
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"-addr", "0.0.0.0:8080"}, &bytes.Buffer{}, &stderr, func(string) string { return "" }); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
}
