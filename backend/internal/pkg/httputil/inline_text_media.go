package httputil

import "strings"

// IsInlineTextMediaType is the shared allowlist for UTF-8 attachment text
// that the gateway can inspect with its existing moderation extractor.
func IsInlineTextMediaType(mediaType string) bool {
	if strings.HasPrefix(mediaType, "text/") {
		return true
	}
	switch mediaType {
	case "application/json", "application/xml", "application/javascript",
		"application/yaml", "application/x-yaml", "application/csv",
		"application/ndjson", "application/x-ndjson", "application/sql":
		return true
	default:
		return false
	}
}
