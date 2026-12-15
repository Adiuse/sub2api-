package chatgptbrowseragent

import (
	"net/http"
	"strings"
	"testing"
)

func validContractV1Conversation() []byte {
	return []byte(`{
		"action":"next",
		"messages":[{
			"id":"message-1",
			"author":{"role":"user"},
			"content":{"content_type":"text","parts":["hello"]},
			"metadata":{
				"selected_github_repos":[],
				"selected_all_github_repos":false,
				"serialization_metadata":{"custom_symbol_offsets":[]}
			},
			"create_time":1
		}],
		"parent_message_id":"parent-1",
		"model":"gpt-test",
		"client_prepare_state":"none",
		"timezone_offset_min":0,
		"timezone":"UTC",
		"history_and_training_disabled":true,
		"conversation_mode":{"kind":"primary_assistant"},
		"enable_message_followups":true,
		"system_hints":[],
		"supports_buffering":true,
		"supported_encodings":["v1"],
		"client_contextual_info":{"app_name":"chatgpt.com"},
		"paragen_cot_summary_display_override":"allow",
		"force_parallel_switch":"auto"
	}`)
}

func TestEveryContractV1OperationHasExactPositiveBinding(t *testing.T) {
	tests := []struct {
		name      string
		operation OperationID
		body      []byte
		deviceID  string
		method    string
		path      string
	}{
		{"session identity", OperationIdentitySessionRead, nil, "", http.MethodGet, "/api/auth/session"},
		{"profile identity", OperationIdentityProfileRead, nil, "", http.MethodGet, "/backend-api/me"},
		{"models", OperationModelsList, nil, "", http.MethodGet, "/backend-api/models"},
		{"text conversation", OperationConversationCreate, validContractV1Conversation(), "device-1", http.MethodPost, "/backend-api/f/conversation"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request, spec, err := buildOperationRequest(test.operation, test.body, test.deviceID)
			if err != nil {
				t.Fatalf("valid operation rejected: %v", err)
			}
			if request.OperationID != test.operation || request.Method != test.method || request.Path != test.path {
				t.Fatalf("operation binding mismatch: %#v", request)
			}
			if spec.method != test.method || spec.path != test.path {
				t.Fatalf("operation registry mismatch: %#v", spec)
			}
			if _, err := validateOperationRequest(request); err != nil {
				t.Fatalf("bound request did not pass its validator: %v", err)
			}
		})
	}
}

func TestContractV1RejectsOperationMethodPathAndBodyConfusion(t *testing.T) {
	validConversation := validContractV1Conversation()
	tests := []struct {
		name      string
		operation OperationID
		body      []byte
		deviceID  string
		mutate    func(*browserRequest)
	}{
		{"identity body", OperationIdentitySessionRead, []byte(`{}`), "", nil},
		{"profile body", OperationIdentityProfileRead, []byte(`{}`), "", nil},
		{"models body", OperationModelsList, []byte(`{}`), "", nil},
		{"conversation missing device", OperationConversationCreate, validConversation, "", nil},
		{"conversation invalid schema", OperationConversationCreate, []byte(`{"action":"next","messages":[]}`), "device-1", nil},
		{"unknown operation", OperationID("arbitrary.http"), nil, "", nil},
		{"method override", OperationModelsList, nil, "", func(r *browserRequest) { r.Method = http.MethodPost }},
		{"path override", OperationModelsList, nil, "", func(r *browserRequest) { r.Path = "/backend-api/files" }},
		{"caller authorization", OperationModelsList, nil, "", func(r *browserRequest) { r.Headers["authorization"] = "Bearer secret" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request, _, err := buildOperationRequest(test.operation, test.body, test.deviceID)
			if err == nil && test.mutate != nil {
				test.mutate(&request)
				_, err = validateOperationRequest(request)
			}
			if err == nil {
				t.Fatal("invalid operation contract was accepted")
			}
		})
	}
}

func TestConversationPayloadRejectsAmbiguousAndUnsupportedContent(t *testing.T) {
	valid := string(validContractV1Conversation())
	messageStart := strings.Index(valid, `"messages":[`) + len(`"messages":[`)
	messageEnd := strings.Index(valid[messageStart:], "],\n\t\t\"parent_message_id\"") + messageStart
	if messageEnd < messageStart {
		t.Fatal("could not locate message array boundary in valid fixture")
	}
	message := strings.TrimSpace(valid[messageStart:messageEnd])
	duplicateMessage := valid[:messageEnd] + "," + message + valid[messageEnd:]
	cases := []struct {
		name string
		body string
	}{
		{"duplicate top-level key", strings.Replace(valid, `"action":"next",`, `"action":"next","action":"next",`, 1)},
		{"case-folded duplicate key", strings.Replace(valid, `"role":"user"`, `"role":"user","ROLE":"assistant"`, 1)},
		{"unknown field", strings.Replace(valid, `"action":"next",`, `"action":"next","unexpected":true,`, 1)},
		{"tool role", strings.Replace(valid, `"role":"user"`, `"role":"tool"`, 1)},
		{"non-text content", strings.Replace(valid, `"content_type":"text"`, `"content_type":"image"`, 1)},
		{"multiple content parts", strings.Replace(valid, `"parts":["hello"]`, `"parts":["hello","world"]`, 1)},
		{"invalid timezone", strings.Replace(valid, `"timezone":"UTC"`, `"timezone":"Invalid/Zone"`, 1)},
		{"history not disabled", strings.Replace(valid, `"history_and_training_disabled":true`, `"history_and_training_disabled":false`, 1)},
		{"duplicate message id", duplicateMessage},
		{"excessive JSON nesting", strings.Replace(valid, `"action":"next",`, `"action":"next","unknown":`+strings.Repeat("[", 70)+`0`+strings.Repeat("]", 70)+",", 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateConversationPayload([]byte(tc.body)); err == nil {
				t.Fatal("invalid conversation payload was accepted")
			}
		})
	}
}

func TestConversationStreamMediaAndEncoding(t *testing.T) {
	if !validConversationMediaType("Text/Event-Stream; charset=utf-8") {
		t.Fatal("valid event stream rejected")
	}
	for _, value := range []string{"", "text/event-stream-other", "text/event-stream; charset", "application/json"} {
		if validConversationMediaType(value) {
			t.Fatalf("unexpected media type accepted: %q", value)
		}
	}
	body := strings.Replace(string(validContractV1Conversation()), "hello", "\xff", 1)
	if validateConversationPayload([]byte(body)) == nil {
		t.Fatal("invalid UTF-8 accepted")
	}
}
