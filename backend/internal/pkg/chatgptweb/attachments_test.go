package chatgptweb

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

type attachmentTestUpstream func(*http.Request) (*http.Response, error)

func (f attachmentTestUpstream) Do(r *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return f(r)
}

func TestWebAttachmentUploadProtocol(t *testing.T) {
	ctx := context.Background()
	a, err := ParseAttachment(ctx, "data:text/plain;base64,"+base64.StdEncoding.EncodeToString([]byte("hello")), "note.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	pic, err := ParseAttachment(ctx, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(buf.Bytes()), "", true)
	if err != nil {
		t.Fatal(err)
	}
	var requests []string
	up := attachmentTestUpstream(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.Method+" "+r.URL.Hostname()+r.URL.Path)
		body := ""
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			body = string(raw)
		}
		reply := ""
		switch r.URL.Path {
		case "/backend-api/files":
			if r.Header.Get("Authorization") != "Bearer secret" {
				t.Fatal("missing OAuth")
			}
			if !strings.Contains(body, `"use_case":"multimodal"`) {
				t.Fatal(body)
			}
			id := "file-" + string(rune('0'+len(requests)))
			reply = `{"file_id":"` + id + `","upload_url":"https://abc.blob.core.windows.net/attachment?sig=private"}`
		case "/attachment":
			for _, key := range []string{"Authorization", "ChatGPT-Account-ID", "OAI-Device-Id", "Cookie", "Referer"} {
				if r.Header.Get(key) != "" {
					t.Fatalf("leaked %s", key)
				}
			}
			if r.Method != http.MethodPut || r.Header.Get("x-ms-blob-type") != "BlockBlob" || len(body) == 0 {
				t.Fatal("invalid upload")
			}
		case "/backend-api/files/file-1/uploaded", "/backend-api/files/file-4/uploaded":
			reply = `{"status":"success"}`
		case "/backend-api/f/conversation":
			var payload struct {
				Messages []struct {
					Content struct {
						Type  string `json:"content_type"`
						Parts []any  `json:"parts"`
					} `json:"content"`
					Metadata struct {
						Attachments []map[string]any `json:"attachments"`
					} `json:"metadata"`
				} `json:"messages"`
			}
			if err := json.Unmarshal([]byte(body), &payload); err != nil {
				t.Fatal(err)
			}
			m := payload.Messages[0]
			if m.Content.Type != "multimodal_text" || len(m.Content.Parts) != 2 || len(m.Metadata.Attachments) != 2 {
				t.Fatal(body)
			}
			asset, ok := m.Content.Parts[0].(map[string]any)
			if !ok || asset["asset_pointer"] != "file-service://file-4" {
				t.Fatal(body)
			}
			reply = "data: {\"message\":{\"id\":\"msg\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"ok\"]}}}\n\ndata: [DONE]\n\n"
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: make(http.Header)}, nil
	})
	c, err := New(Config{Upstream: up, AccessToken: "secret", ChatGPTAccountID: "account"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Stream(ctx, "model", []Message{{Role: "user", Content: "describe", Attachments: []Attachment{a, pic}}}, func(Event) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 7 {
		t.Fatalf("requests=%v", requests)
	}
}

func TestWebAttachmentRejectsUntrustedUploadDestination(t *testing.T) {
	a, err := ParseAttachment(context.Background(), "data:text/plain;base64,aGk=", "a.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	up := attachmentTestUpstream(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"file_id":"file-a","upload_url":"https://abc.blob.core.windows.net.attacker.example/a?sig=secret"}`))}, nil
	})
	c, _ := New(Config{Upstream: up, AccessToken: "secret"})
	err = c.Stream(context.Background(), "model", []Message{{Role: "user", Attachments: []Attachment{a}}}, func(Event) error { return nil })
	var terminal *AttachmentTurnError
	if !errors.As(err, &terminal) || calls != 1 || strings.Contains(err.Error(), "sig=") {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	if _, err := ParseAttachment(context.Background(), "https://example.org/image.png", "", true); err == nil {
		t.Fatal("accepted remote url")
	}
	if _, err := ParseAttachment(context.Background(), "data:text/plain;base64,AA==", "a.txt", false); err == nil {
		t.Fatal("accepted binary text")
	}
}

func TestWebAttachmentInspectedTextMediaTypes(t *testing.T) {
	for _, media := range []string{"text/plain", "application/json", "application/xml", "application/javascript", "application/yaml", "application/x-yaml", "application/csv", "application/ndjson", "application/x-ndjson", "application/sql"} {
		if _, err := ParseAttachment(context.Background(), "data:"+media+";base64,aGVsbG8=", "document.txt", false); err != nil {
			t.Errorf("%s: %v", media, err)
		}
	}
	for _, media := range []string{"application/pdf", "application/octet-stream", "application/zip"} {
		if _, err := ParseAttachment(context.Background(), "data:"+media+";base64,aGVsbG8=", "document.bin", false); err == nil {
			t.Errorf("accepted unsupported %s", media)
		}
	}
}
