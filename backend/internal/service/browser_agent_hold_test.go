package service

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// Database drivers may return TIMESTAMPTZ values in the session location.
// The sentinel is serialized by both admin responses and the scheduler cache.
func TestBrowserAgentUnavailableHoldJSONAcrossTimezones(t *testing.T) {
	for hours := -12; hours <= 14; hours++ {
		t.Run(fmt.Sprintf("UTC%+d", hours), func(t *testing.T) {
			local := browserAgentUnavailableUntil.In(time.FixedZone("db-session", hours*3600))
			payload := struct {
				Until *time.Time `json:"temp_unschedulable_until"`
			}{Until: &local}
			encoded, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("unpaired hold is not JSON encodable: %v", err)
			}
			var restored struct {
				Until *time.Time `json:"temp_unschedulable_until"`
			}
			if err := json.Unmarshal(encoded, &restored); err != nil || restored.Until == nil || !restored.Until.Equal(browserAgentUnavailableUntil) {
				t.Fatalf("hold did not round-trip: %s (%v)", encoded, err)
			}
			if !restored.Until.After(time.Now().AddDate(100, 0, 0)) {
				t.Fatal("indefinite hold was weakened")
			}
		})
	}
}
