package service

import "time"

// Leave a full day of headroom below the RFC3339 year boundary: a
// PostgreSQL session or driver may present the instant in a positive
// UTC offset. The hold stays effectively indefinite without breaking JSON
// serialization of admin responses and scheduler snapshots.
var browserAgentUnavailableUntil = time.Date(9999, time.December, 30, 0, 0, 0, 0, time.UTC)
