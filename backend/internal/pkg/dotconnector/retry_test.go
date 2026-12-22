package dotconnector

import (
	"testing"
	"time"
)

func TestReadRetryDelay(t *testing.T) {
	for _, tt := range []struct {
		f                   ReadFailure
		n                   int
		after, budget, want time.Duration
		ok                  bool
	}{
		{Temporary, 1, 0, time.Minute, 5 * time.Second, true},
		{Temporary, 5, 0, 3 * time.Minute, 80 * time.Second, true},
		{RateLimited, 1, 10 * time.Minute, 20 * time.Minute, 10 * time.Minute, true},
		{RateLimited, 1, 10 * time.Minute, time.Minute, 0, false},
		{RateLimited, 5, 0, 8 * time.Minute, 5 * time.Minute, true},
		{RateLimited, 6, 0, time.Hour, 0, false},
		{Unauthorized, 1, 0, time.Hour, 0, false},
		{InteractionRequired, 1, 0, time.Hour, 0, false},
		{Incompatible, 1, 0, time.Hour, 0, false},
		{Temporary, 0, 0, time.Hour, 0, false},
		{Temporary, 1, -1, time.Hour, 0, false},
		{Temporary, 1, 0, 5 * time.Second, 0, false},
	} {
		d, ok := ReadRetryDelay(tt.f, tt.n, tt.after, tt.budget)
		if d != tt.want || ok != tt.ok {
			t.Fatalf("%+v: %s %v", tt, d, ok)
		}
	}
}
