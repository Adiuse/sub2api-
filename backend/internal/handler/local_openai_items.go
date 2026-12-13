package handler

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
)

// Internal provenance is never returned by the Conversations API or accepted
// from callers. It prevents replay of provider-owned IDs on another account.
const localUpstreamItemID = "_sub2api_upstream_item_id"
const localUpstreamItemAccount = "_sub2api_upstream_item_account"
const localAdvancedItemsKey = "sub2api.local_openai.advanced_items"
const localAdvancedAccountKey = "sub2api.local_openai.advanced_account"
const localAdvancedReasoningOnlyKey = "sub2api.local_openai.advanced_reasoning_only"

// Field shapes follow the Responses input-item union. Nested provider-specific
// action payloads are preserved, never executed by the local gateway.
var localAdvancedItems = map[string]map[string]string{
	"reasoning":               {"id": "s", "summary": "a"},
	"compaction":              {"encrypted_content": "s"},
	"computer_call":           {"id": "s", "call_id": "s", "pending_safety_checks": "a", "status": "s"},
	"computer_call_output":    {"call_id": "s", "output": "o"},
	"file_search_call":        {"id": "s", "queries": "a", "status": "s"},
	"web_search_call":         {"id": "s", "action": "o", "status": "s"},
	"code_interpreter_call":   {"id": "s", "container_id": "s", "code": "nt", "outputs": "na", "status": "s"},
	"image_generation_call":   {"id": "s", "result": "nt", "status": "s"},
	"local_shell_call":        {"id": "s", "action": "o", "call_id": "s", "status": "s"},
	"local_shell_call_output": {"id": "s", "output": "t"},
	"shell_call":              {"action": "o", "call_id": "s"},
	"shell_call_output":       {"call_id": "s", "output": "a"},
	"apply_patch_call":        {"call_id": "s", "operation": "o", "status": "s"},
	"apply_patch_call_output": {"call_id": "s", "status": "s"},
	"mcp_list_tools":          {"id": "s", "server_label": "s", "tools": "a"},
	"mcp_approval_request":    {"id": "s", "arguments": "t", "name": "s", "server_label": "s"},
	"mcp_approval_response":   {"approval_request_id": "s", "approve": "b"},
	"mcp_call":                {"id": "s", "arguments": "t", "name": "s", "server_label": "s"},
	"tool_search_call":        {"arguments": "o"},
	"tool_search_output":      {"tools": "a"},
	"additional_tools":        {"role": "s", "tools": "a"},
}

func localRawShape(raw json.RawMessage, shape string) bool {
	switch shape {
	case "s":
		return localString(raw)
	case "t":
		return localStringValue(raw)
	case "a":
		var v []json.RawMessage
		return json.Unmarshal(raw, &v) == nil && v != nil
	case "o":
		var v map[string]json.RawMessage
		return json.Unmarshal(raw, &v) == nil && v != nil
	case "b":
		var v *bool
		return json.Unmarshal(raw, &v) == nil && v != nil
	case "nt":
		return string(raw) == "null" || localStringValue(raw)
	case "na":
		return string(raw) == "null" || localRawShape(raw, "a")
	}
	return false
}

func localValidateAdvancedItem(item map[string]json.RawMessage, typ string) error {
	shape, ok := localAdvancedItems[typ]
	if !ok {
		return localopenai.ErrInvalid
	}
	for key, kind := range shape {
		if !localRawShape(item[key], kind) {
			return localopenai.ErrInvalid
		}
	}
	if typ == "additional_tools" && string(item["role"]) != `"developer"` {
		return localopenai.ErrInvalid
	}
	if raw, ok := item["status"]; ok {
		var status string
		if json.Unmarshal(raw, &status) != nil {
			return localopenai.ErrInvalid
		}
		switch status {
		case "in_progress", "completed", "incomplete", "failed", "searching", "interpreting", "generating", "calling":
		default:
			return localopenai.ErrInvalid
		}
	}
	if typ == "computer_call" && !localRawShape(item["action"], "o") && !localRawShape(item["actions"], "a") {
		return localopenai.ErrInvalid
	}
	if typ == "reasoning" {
		var summary []map[string]json.RawMessage
		if json.Unmarshal(item["summary"], &summary) != nil {
			return localopenai.ErrInvalid
		}
		for _, p := range summary {
			if string(p["type"]) != `"summary_text"` || !localStringValue(p["text"]) {
				return localopenai.ErrInvalid
			}
		}
	}
	if typ == "computer_call_output" {
		var output map[string]json.RawMessage
		if json.Unmarshal(item["output"], &output) != nil || string(output["type"]) != `"computer_screenshot"` || (!localString(output["image_url"]) && !localString(output["file_id"])) {
			return localopenai.ErrInvalid
		}
	}
	return nil
}

func localCallerItems(items []json.RawMessage) error {
	for _, raw := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m == nil {
			return localopenai.ErrInvalid
		}
		if len(m[localUpstreamItemID]) != 0 || len(m[localUpstreamItemAccount]) != 0 {
			return localopenai.ErrInvalid
		}
	}
	return nil
}

// Expand a reference to an owned, fully represented portable item before
// storing/replaying it. Provider-bound items are not copied across histories
// because their upstream state and approval/call chain are not transferable.
func (h *LocalOpenAIHandler) resolveLocalItemReferences(ctx context.Context, owner localopenai.Owner, items []json.RawMessage, existing []json.RawMessage) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, 0, len(items))
	seen := map[string]bool{}
	for _, item := range existing {
		seen[itemID(item)] = true
	}
	size := 0
	refs := 0
	for _, raw := range items {
		var v map[string]json.RawMessage
		if json.Unmarshal(raw, &v) != nil || v == nil {
			return nil, localopenai.ErrInvalid
		}
		if string(v["type"]) == `"item_reference"` {
			var id string
			if len(v) != 2 || json.Unmarshal(v["id"], &id) != nil || (!strings.HasPrefix(id, "msg_local_") && !strings.HasPrefix(id, "item_local_")) || seen[id] {
				return nil, localopenai.ErrInvalid
			}
			refs++
			if refs > 20 {
				return nil, localopenai.ErrLimit
			}
			snapshot, err := h.store.ConversationItem(ctx, owner, id)
			if err != nil {
				return nil, err
			}
			var record struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			}
			if json.Unmarshal(snapshot, &record) != nil || record.ID != id {
				return nil, localopenai.ErrInvalid
			}
			switch record.Type {
			case "message", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output":
			default:
				return nil, localopenai.ErrInvalid
			}
			if localCallerItems([]json.RawMessage{snapshot}) != nil {
				return nil, localopenai.ErrInvalid
			}
			raw = snapshot
			seen[id] = true
		}
		size += len(raw)
		if size > localopenai.MaxMetadataBytes {
			return nil, localopenai.ErrLimit
		}
		out = append(out, raw)
	}
	return out, nil
}

func localAdvancedType(raw json.RawMessage) string {
	var v struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &v)
	if _, ok := localAdvancedItems[v.Type]; ok {
		return v.Type
	}
	return ""
}

func localAccountBoundAdvanced(typ string, m map[string]json.RawMessage) bool {
	switch typ {
	case "reasoning":
		return !localString(m["encrypted_content"])
	case "file_search_call", "code_interpreter_call", "mcp_approval_request", "mcp_approval_response", "mcp_call", "local_shell_call_output", "tool_search_output", "additional_tools":
		return true
	case "computer_call_output":
		var o map[string]json.RawMessage
		_ = json.Unmarshal(m["output"], &o)
		return localString(o["file_id"])
	case "shell_call":
		// A referenced container is upstream state, not a portable shell action.
		var env struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(m["environment"], &env)
		return strings.Contains(env.Type, "reference")
	}
	return false
}

// Preserve source IDs only for fully represented advanced items. An opaque
// caller item_reference is not a portable conversation item.
func localAdvancedHistory(items []json.RawMessage) (int64, bool, error) {
	var pinned int64
	advanced := false
	type origin struct {
		account int64
		typ     string
	}
	owned := map[string]origin{}
	for _, raw := range items {
		typ := localAdvancedType(raw)
		if typ == "" {
			continue
		}
		advanced = true
		var m map[string]json.RawMessage
		_ = json.Unmarshal(raw, &m)
		var account int64
		_ = json.Unmarshal(m[localUpstreamItemAccount], &account)
		if account > 0 {
			// All native items from prior generations stay with their origin.
			if pinned != 0 && pinned != account {
				return 0, false, localopenai.ErrInvalid
			}
			pinned = account
			var id string
			_ = json.Unmarshal(m["id"], &id)
			if id != "" {
				owned[id] = origin{account, typ}
			}
			id = ""
			_ = json.Unmarshal(m[localUpstreamItemID], &id)
			if id != "" {
				owned[id] = origin{account, typ}
			}
		} else if localAccountBoundAdvanced(typ, m) {
			var ref string
			if typ == "mcp_approval_response" {
				_ = json.Unmarshal(m["approval_request_id"], &ref)
			}
			if typ == "local_shell_call_output" {
				if localString(m[localUpstreamItemID]) {
					_ = json.Unmarshal(m[localUpstreamItemID], &ref)
				} else {
					_ = json.Unmarshal(m["id"], &ref)
				}
			}
			owner := owned[ref]
			if ref == "" || owner.account == 0 || (typ == "mcp_approval_response" && owner.typ != "mcp_approval_request") || (typ == "local_shell_call_output" && owner.typ != "local_shell_call") {
				return 0, false, localopenai.ErrInvalid
			}
			if pinned != 0 && pinned != owner.account {
				return 0, false, localopenai.ErrInvalid
			}
			pinned = owner.account
		}
	}
	return pinned, advanced, nil
}

// Codex's existing Responses adapter already preserves full encrypted
// reasoning and strips upstream-only IDs in its stateless protocol. For
// reasoning-only history keep that existing path eligible on its origin
// account; other advanced items require confirmed native Responses.
func localOnlyAdvancedReasoning(items []json.RawMessage) bool {
	found := false
	for _, raw := range items {
		if typ := localAdvancedType(raw); typ != "" {
			if typ != "reasoning" {
				return false
			}
			found = true
		}
	}
	return found
}
