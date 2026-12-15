//go:build unit

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestWebFunctionModerationBody(t *testing.T) {
	for _, tc := range []struct{ protocol, body string }{
		{service.ContentModerationProtocolOpenAIChat, `{"messages":[{"role":"user","content":"old"},{"role":"tool","content":"first"},{"role":"tool","content":"second"}]}`},
		{service.ContentModerationProtocolOpenAIResponses, `{"input":[{"role":"user","content":"old"},{"type":"function_call_output","output":"first"},{"type":"function_call_output","output":"second"}]}`},
	} {
		text := service.ExtractContentModerationText(tc.protocol, webFunctionModerationBody(tc.protocol, []byte(tc.body)))
		require.Contains(t, text, "first")
		require.Contains(t, text, "second")
		require.NotContains(t, text, "old")
	}
}
