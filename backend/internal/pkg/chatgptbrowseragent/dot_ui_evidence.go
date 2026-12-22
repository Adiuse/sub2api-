package chatgptbrowseragent

import (
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
)

// DotUIEvidence is an explicitly requested, redacted diagnostic of selector
// candidates in the visible UI. Counts are buckets: 0, 1, or 2 (two or more).
// These are NOT verified room/message identifiers or proof of ownership,
// receipt, data access, or a working upstream interface. No attribute values,
// message content, HTML, hrefs or identifiers leave the browser.
type DotUIEvidence struct {
	Version                       uint8 `json:"version"`
	ComposerRoomMarkers           uint8 `json:"composer_room_markers"`
	ComposerRoomIDMarkers         uint8 `json:"composer_room_id_markers"`
	ComposerConversationIDMarkers uint8 `json:"composer_conversation_id_markers"`
	ComposerThreadIDMarkers       uint8 `json:"composer_thread_id_markers"`
	VisibleRoomMarkers            uint8 `json:"visible_room_markers"`
	VisibleMessageMarkers         uint8 `json:"visible_message_markers"`
	VisibleMessageRoleMarkers     uint8 `json:"visible_message_role_markers"`
	VisibleLogRegions             uint8 `json:"visible_log_regions"`
	VisibleMessageLinkCandidates  uint8 `json:"visible_message_link_candidates"`
	VisibleSendControls           uint8 `json:"visible_send_controls"`
	EnabledSendControls           uint8 `json:"enabled_send_controls"`
	FileInputCandidates           uint8 `json:"file_input_candidates"`
}

func (e DotUIEvidence) Valid() bool {
	return e.Version == 1 && e.ComposerRoomMarkers <= e.VisibleRoomMarkers && e.VisibleRoomMarkers <= 2 &&
		e.ComposerRoomIDMarkers <= e.ComposerRoomMarkers && e.ComposerConversationIDMarkers <= e.ComposerRoomMarkers && e.ComposerThreadIDMarkers <= e.ComposerRoomMarkers &&
		e.ComposerRoomIDMarkers+e.ComposerConversationIDMarkers+e.ComposerThreadIDMarkers >= e.ComposerRoomMarkers &&
		e.VisibleMessageMarkers <= 2 && e.VisibleMessageRoleMarkers <= 2 &&
		e.VisibleLogRegions <= 2 && e.VisibleMessageLinkCandidates <= 2 &&
		e.VisibleSendControls <= 2 && e.EnabledSendControls <= e.VisibleSendControls &&
		e.FileInputCandidates <= 2
}

// Decode the exact evidence schema, including the zero-valued counters.
// Reject extras, duplicates, case aliases, null and omitted fields instead
// of treating unavailable evidence as present or returning page data.
func (e *DotUIEvidence) UnmarshalJSON(body []byte) error {
	if !strictjson.Object(body) {
		return errors.New("invalid UI evidence")
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(body, &raw) != nil || len(raw) != 13 {
		return errors.New("invalid UI evidence")
	}
	for _, key := range []string{"version", "composer_room_markers", "composer_room_id_markers", "composer_conversation_id_markers", "composer_thread_id_markers", "visible_room_markers", "visible_message_markers", "visible_message_role_markers", "visible_log_regions", "visible_message_link_candidates", "visible_send_controls", "enabled_send_controls", "file_input_candidates"} {
		v := string(raw[key])
		if v != "0" && v != "1" && v != "2" {
			return errors.New("invalid UI evidence")
		}
	}
	type wire DotUIEvidence
	var in wire
	if json.Unmarshal(body, &in) != nil || !DotUIEvidence(in).Valid() {
		return errors.New("invalid UI evidence")
	}
	*e = DotUIEvidence(in)
	return nil
}

// Fixed candidate selectors; no identifier or message values are retrieved. The Tincan source
// establishes the visible Send control, not the room/message markers. The
// latter are deliberately described as candidates to be tested by the owner
// on their local, already-paired profile. No automatic UI action is taken.
const dotUIEvidenceExpression = `
if (state.ready && state.available && !state.blocked) {
  const count = (selector, predicate) => {
    let n=0;
    for (const element of document.querySelectorAll(selector)) {
      if (predicate(element) && ++n >= 2) return 2;
    }
    return n;
  };
  const roomIdMarker = '[data-room-id]:not([data-room-id=""])';
  const conversationIdMarker = '[data-conversation-id]:not([data-conversation-id=""])';
  const threadIdMarker = '[data-thread-id]:not([data-thread-id=""])';
  const roomMarkers = [roomIdMarker,conversationIdMarker,threadIdMarker].join(",");
  const ancestorCount = selector => {
    let n=0;
    for(let parent=candidates[0];parent;parent=parent.parentElement) {
      if(visible(parent)&&parent.matches(selector)&&++n>=2)return 2;
    }
    return n;
  };
  const send = 'button[aria-label="Send"]';
  state.ui_evidence = {
    version:1,
    composer_room_markers:ancestorCount(roomMarkers),
    composer_room_id_markers:ancestorCount(roomIdMarker),
    composer_conversation_id_markers:ancestorCount(conversationIdMarker),
    composer_thread_id_markers:ancestorCount(threadIdMarker),
    visible_room_markers:count(roomMarkers,visible),
    visible_message_markers:count('[data-message-id]:not([data-message-id=""])',visible),
    visible_message_role_markers:count('[data-message-author-role]:not([data-message-author-role=""])',visible),
    visible_log_regions:count('[role="log"]',visible),
    visible_message_link_candidates:count('a[href*="message_id="],a[href*="message-id="]',visible),
    visible_send_controls:count(send,visible),
    enabled_send_controls:count(send,e=>visible(e)&&!e.disabled&&e.getAttribute("aria-disabled")!=="true"),
    file_input_candidates:count('input[type="file"]',e=>e.isConnected)
  };
}
`
