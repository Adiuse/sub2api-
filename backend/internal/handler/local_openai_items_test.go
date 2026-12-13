//go:build unit

package handler

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	"github.com/stretchr/testify/require"
)

func TestLocalAdvancedConversationItems(t *testing.T) {
	input := []json.RawMessage{
		json.RawMessage(`{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"summary"}],"encrypted_content":"opaque"}`),
		json.RawMessage(`{"type":"computer_call","id":"cu_1","call_id":"call_1","pending_safety_checks":[],"status":"completed","action":{"type":"screenshot"}}`),
		json.RawMessage(`{"type":"computer_call_output","call_id":"call_1","output":{"type":"computer_screenshot","image_url":"data:image/png;base64,aA=="}}`),
		json.RawMessage(`{"type":"shell_call","call_id":"sh_1","action":{"commands":["echo hi"]}}`),
		json.RawMessage(`{"type":"shell_call_output","call_id":"sh_1","output":[{"stdout":"hi","stderr":"","outcome":{"type":"exit","exit_code":0}}]}`),
		json.RawMessage(`{"type":"apply_patch_call","call_id":"p_1","operation":{"type":"delete_file","path":"a.txt"},"status":"completed"}`),
		json.RawMessage(`{"type":"apply_patch_call_output","call_id":"p_1","status":"completed","output":"ok"}`),
		json.RawMessage(`{"type":"web_search_call","id":"ws_1","action":{"type":"search","query":"q","sources":[{"type":"url","url":"https://example.com"}]},"status":"completed"}`),
		json.RawMessage(`{"type":"compaction","encrypted_content":"opaque"}`),
	}
	stored, err := prepareLocalItems(input)
	require.NoError(t, err)
	replayed, err := localMessageHistory(stored)
	require.NoError(t, err)
	for i, raw := range input {
		// For input items with optional IDs, local IDs are storage-only.
		var original, replay map[string]any
		require.NoError(t, json.Unmarshal(raw, &original))
		require.NoError(t, json.Unmarshal(replayed[i], &replay))
		if original["id"] == nil {
			delete(replay, "id")
		}
		require.Equal(t, original, replay)
		require.NotContains(t, string(replayed[i]), "_sub2api_")
	}
	pin, advanced, err := localAdvancedHistory(stored)
	require.NoError(t, err)
	require.True(t, advanced)
	require.Zero(t, pin)
	project, err := localProjectItem(stored[0], nil)
	require.NoError(t, err)
	require.NotContains(t, string(project), "encrypted_content")
	require.NotContains(t, string(project), "_sub2api_")
	project, err = localProjectItem(stored[0], map[string]bool{"reasoning.encrypted_content": true})
	require.NoError(t, err)
	require.Contains(t, string(project), "opaque")
	project, err = localProjectItem(stored[7], nil)
	require.NoError(t, err)
	require.NotContains(t, string(project), "sources")
	project, err = localProjectItem(stored[7], map[string]bool{"web_search_call.action.sources": true})
	require.NoError(t, err)
	require.Contains(t, string(project), "https://example.com")
}

func TestLocalAdvancedConversationAccountBoundReplay(t *testing.T) {
	unsupported := json.RawMessage(`{"type":"code_interpreter_call","id":"ci_1","container_id":"cntr_1","code":"pass","outputs":[],"status":"completed"}`)
	stored, err := prepareLocalItems([]json.RawMessage{unsupported})
	require.NoError(t, err)
	_, _, err = localAdvancedHistory(stored)
	require.ErrorIs(t, err, localopenai.ErrInvalid)
	pinned := json.RawMessage(`{"type":"code_interpreter_call","id":"ci_1","container_id":"cntr_1","code":"pass","outputs":[],"status":"completed","_sub2api_upstream_item_account":17}`)
	require.ErrorIs(t, localCallerItems([]json.RawMessage{pinned}), localopenai.ErrInvalid)
	stored, err = prepareLocalItems([]json.RawMessage{pinned})
	require.NoError(t, err)
	account, advanced, err := localAdvancedHistory(stored)
	require.NoError(t, err)
	require.True(t, advanced)
	require.EqualValues(t, 17, account)
	replay, err := localMessageHistory(stored)
	require.NoError(t, err)
	require.JSONEq(t, string(unsupported), string(replay[0]))
	for _, bad := range []string{`{"type":"reasoning","id":"rs_1","summary":"bad"}`, `{"type":"mcp_approval_response","approval_request_id":"mc_1","approve":"true"}`, `{"type":"item_reference","id":"rs_1"}`} {
		_, err := prepareLocalItems([]json.RawMessage{json.RawMessage(bad)})
		require.ErrorIs(t, err, localopenai.ErrInvalid, bad)
	}
}
