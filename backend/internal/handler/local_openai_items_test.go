//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"github.com/DATA-DOG/go-sqlmock"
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

func TestLocalConversationItemReferenceOwnedSnapshot(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	h := NewLocalOpenAIHandler(localopenai.New(db))
	owner := localopenai.Owner{KeyID: 7, GroupID: 10}
	ref := json.RawMessage(`{"type":"item_reference","id":"msg_local_source"}`)
	snapshot := `{"type":"message","id":"msg_local_source","role":"user","content":"original"}`
	mock.ExpectQuery("SELECT i.item FROM local_openai_objects").WithArgs(int64(7), int64(10), "msg_local_source", int64(0)).WillReturnRows(sqlmock.NewRows([]string{"item"}).AddRow(snapshot))
	expanded, err := h.resolveLocalItemReferences(context.Background(), owner, []json.RawMessage{ref}, nil)
	require.NoError(t, err)
	require.JSONEq(t, snapshot, string(expanded[0]))
	stored, err := prepareLocalItems(expanded)
	require.NoError(t, err)
	require.NotEqual(t, "msg_local_source", itemID(stored[0]))
	_, err = h.resolveLocalItemReferences(context.Background(), owner, []json.RawMessage{ref}, expanded)
	require.ErrorIs(t, err, localopenai.ErrInvalid)
	mock.ExpectQuery("SELECT i.item FROM local_openai_objects").WithArgs(int64(8), int64(10), "msg_local_source", int64(0)).WillReturnRows(sqlmock.NewRows([]string{"item"}))
	_, err = h.resolveLocalItemReferences(context.Background(), localopenai.Owner{KeyID: 8, GroupID: 10}, []json.RawMessage{ref}, nil)
	require.ErrorIs(t, err, localopenai.ErrNotFound)
	advanced := json.RawMessage(`{"type":"item_reference","id":"item_local_advanced"}`)
	mock.ExpectQuery("SELECT i.item FROM local_openai_objects").WithArgs(int64(7), int64(10), "item_local_advanced", int64(0)).WillReturnRows(sqlmock.NewRows([]string{"item"}).AddRow(`{"type":"mcp_call","id":"item_local_advanced","_sub2api_upstream_item_account":99}`))
	_, err = h.resolveLocalItemReferences(context.Background(), owner, []json.RawMessage{advanced}, nil)
	require.ErrorIs(t, err, localopenai.ErrInvalid)
	require.NoError(t, mock.ExpectationsWereMet())
}
