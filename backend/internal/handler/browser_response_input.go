package handler

import (
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	"github.com/gin-gonic/gin"
)

const browserResponseInputKey = "sub2api.browser_response_input"

// Stored in the same row as the public response, not in its public JSON.
// Thus quota, ownership, expiry, transaction rollback and DELETE apply to both.
type browserResponseInput struct {
	AccountID int64             `json:"account_id"`
	Items     []json.RawMessage `json:"items"`
	ChildID   string            `json:"child_id,omitempty"`
	ParentID  string            `json:"-"` // Only used while committing this request.
}

// Mutate holds the API key row lock. Re-read the parent under that lock so a
// concurrent append, deletion or expiry cannot publish another stored child.
func advanceBrowserResponse(tx *localopenai.Tx, input browserResponseInput, child string) error {
	parent, err := tx.Get("response", input.ParentID)
	if err != nil {
		return err
	}
	var saved browserResponseInput
	if json.Unmarshal(parent.Content, &saved) != nil || saved.AccountID != input.AccountID {
		return localopenai.ErrNotFound
	}
	if saved.ChildID != "" {
		return errConversationChanged
	}
	saved.ChildID = child
	parent.Content, err = json.Marshal(saved)
	if err != nil {
		return err
	}
	return tx.Put(parent)
}

// A reference already supplies prior assistant turns. Only new user messages
// and client function results may be appended, for either reference form.
func browserContinuationItems(items []json.RawMessage) error {
	for _, raw := range items {
		var item struct {
			Type string `json:"type"`
			Role string `json:"role"`
		}
		if json.Unmarshal(raw, &item) != nil {
			return localopenai.ErrInvalid
		}
		userMessage := item.Role == "user" && (item.Type == "" || item.Type == "message")
		if !userMessage && (item.Type != "function_call_output" || item.Role != "") {
			return localopenai.ErrInvalid
		}
	}
	return nil
}

func (h *LocalOpenAIHandler) prepareBrowserResponseInput(c *gin.Context, req map[string]json.RawMessage, pin int64, store bool) error {
	var prev string
	if raw := req["previous_response_id"]; raw != nil && json.Unmarshal(raw, &prev) != nil {
		return localopenai.ErrInvalid
	}
	if !store && prev == "" {
		return nil
	}
	if len(req["input"]) > localopenai.MaxMetadataBytes {
		return localopenai.ErrLimit
	}
	items, err := localInput(req["input"])
	if err != nil {
		return err
	}
	if prev != "" {
		if !strings.HasPrefix(prev, "resp_") || len(prev) > 128 || len(req["conversation"]) > 0 {
			return localopenai.ErrInvalid
		}
		// With a reference the caller sends only new user input / tool results.
		// Assistant history belongs to the stored response, not both sources.
		if err := browserContinuationItems(items); err != nil {
			return err
		}
		owner, ok := localOwner(c)
		if !ok {
			return localopenai.ErrInvalid
		}
		obj, err := h.store.Get(c.Request.Context(), owner, "response", prev)
		if err != nil {
			return err
		}
		var saved browserResponseInput
		if json.Unmarshal(obj.Content, &saved) != nil || saved.AccountID != pin || len(saved.Items) == 0 {
			return localopenai.ErrNotFound
		}
		if store && saved.ChildID != "" {
			return errConversationChanged
		}
		items = append(saved.Items, items...)
		delete(req, "previous_response_id")
		req["input"], err = json.Marshal(items)
		if err != nil {
			return err
		}
		body, err := json.Marshal(req)
		if err != nil || len(body) > localopenai.MaxMetadataBytes {
			return localopenai.ErrLimit
		}
		replaceLocalBody(c, body)
	}
	if len(items) > 1000 {
		return localopenai.ErrLimit
	}
	if store {
		c.Set(browserResponseInputKey, browserResponseInput{AccountID: pin, Items: items, ParentID: prev})
	}
	return nil
}
