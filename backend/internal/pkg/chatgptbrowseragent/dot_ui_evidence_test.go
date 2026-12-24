package chatgptbrowseragent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDotUIEvidenceExactRedaction(t *testing.T) {
	valid := `{"version":1,"composer_room_markers":1,"composer_room_id_markers":1,"composer_conversation_id_markers":0,"composer_thread_id_markers":0,"visible_room_markers":1,"visible_message_markers":2,"visible_message_role_markers":2,"visible_log_regions":1,"visible_message_link_candidates":0,"visible_send_controls":1,"enabled_send_controls":0,"file_input_candidates":1}`
	var evidence DotUIEvidence
	if err := json.Unmarshal([]byte(valid), &evidence); err != nil || !evidence.Valid() {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(valid, `"version":1`, `"version":2`, 1),
		strings.Replace(valid, `"version":1`, `"version":1,"room_id":"private"`, 1),
		strings.Replace(valid, `"visible_message_markers":2`, `"visible_message_markers":3`, 1),
		strings.Replace(valid, `"visible_message_markers":2`, `"visible_message_markers":null`, 1),
		strings.Replace(valid, `"visible_message_markers":2`, `"visible_message_markers":"2"`, 1),
		strings.Replace(valid, `"visible_message_markers":2`, `"VISIBLE_MESSAGE_MARKERS":2`, 1),
		strings.Replace(valid, `"visible_message_markers":2`, `"visible_message_markers":2,"visible_message_markers":1`, 1),
		strings.Replace(valid, `"visible_message_markers":2,`, "", 1),
		strings.Replace(valid, `"enabled_send_controls":0`, `"enabled_send_controls":2`, 1),
		"null",
	} {
		if err := json.Unmarshal([]byte(invalid), &evidence); err == nil {
			t.Errorf("accepted unexpected diagnostic: %s", invalid)
		}
	}
}
