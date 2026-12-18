package agent

import (
	"testing"
	"time"
)

func TestParseIdle(t *testing.T) {
	for s, want := range map[string]time.Duration{`"HIDIdleTime" = 300000000000`: 5 * time.Minute, `"HIDIdleTime" = 9999999999999999999999999`: 0, `missing`: 0} {
		if got := parseIdle([]byte(s)); got != want {
			t.Errorf("%q got %v, want %v", s, got, want)
		}
	}
}
