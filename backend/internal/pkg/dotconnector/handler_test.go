package dotconnector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type testGuard struct {
	allow bool
	write bool
}

func (g *testGuard) Authorize(r *http.Request, op string, _ Target, _, text string) (context.Context, error) {
	if !g.allow || r.Header.Get("Authorization") != "Bearer synthetic-test" || (op == "submit" && !g.write) {
		return nil, ErrScope
	}
	return r.Context(), nil
}
func TestLocalHTTPGuardAndReplay(t *testing.T) {
	b := fixtureBinding()
	tr := &testTransport{send: func(b Binding, id string) (SendReceipt, error) {
		return SendReceipt{Scope: b.Scope, Generation: b.Generation, RequestID: id, MessageID: "m"}, nil
	}}
	c, _ := NewCoordinator(&testResolver{binding: b}, &memoryLedger{r: map[string]Record{}}, tr)
	guard := &testGuard{allow: true, write: true}
	h, err := NewLocalHandler(c, guard)
	if err != nil {
		t.Fatal(err)
	}
	base := `{"account_id":"1","dot_id":"synthetic-owner~synthetic-dot","room_id":"synthetic-room","request_id":"r"`
	submit := base + `,"text":"synthetic message"}`
	status := base + `}`
	call := func(path, body, auth string) (int, localResponse) {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing cache control")
		}
		var out localResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return rec.Code, out
	}
	if status, _ := call("/submit", submit, ""); status != 403 {
		t.Fatal(status)
	}
	guard.write = false
	if status, _ := call("/submit", submit, "Bearer synthetic-test"); status != 403 {
		t.Fatal(status)
	}
	guard.write = true
	for _, bad := range []string{base + `,"account_id":"2","text":"a"}`, base + `,"approved":"true","text":"a"}`, base + `,"text":null}`, strings.Replace(submit, `"account_id":"1"`, `"account_id":1`, 1), submit + `{}`} {
		if status, _ := call("/submit", bad, "Bearer synthetic-test"); status != 400 {
			t.Fatalf("%d for %s", status, bad)
		}
	}
	if tr.sends.Load() != 0 {
		t.Fatal("unauthorized or invalid send")
	}
	for range 2 {
		code, out := call("/submit", submit, "Bearer synthetic-test")
		if code != 200 || out.State != Accepted || out.MessageID != "m" {
			t.Fatalf("%d %+v", code, out)
		}
	}
	if tr.sends.Load() != 1 {
		t.Fatal("duplicate send")
	}
	code, out := call("/status", status, "Bearer synthetic-test")
	if code != 200 || out.State != Accepted {
		t.Fatalf("%d %+v", code, out)
	}
	code, _ = call("/status", strings.Replace(status, "synthetic-room", "other-room", 1), "Bearer synthetic-test")
	if code != 404 {
		t.Fatal(code)
	}
	if _, err := NewLocalHandler(c, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestLocalHTTPUncertainReplay(t *testing.T) {
	b := fixtureBinding()
	tr := &testTransport{send: func(Binding, string) (SendReceipt, error) { return SendReceipt{}, context.DeadlineExceeded }}
	c, _ := NewCoordinator(&testResolver{binding: b}, &memoryLedger{r: map[string]Record{}}, tr)
	h, _ := NewLocalHandler(c, &testGuard{allow: true, write: true})
	for range 2 {
		req := httptest.NewRequest("POST", "/submit", strings.NewReader(`{"account_id":"1","dot_id":"synthetic-owner~synthetic-dot","room_id":"synthetic-room","request_id":"r","text":"synthetic"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer synthetic-test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 202 || !strings.Contains(w.Body.String(), "delivery_uncertain_do_not_resend") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if tr.sends.Load() != 1 {
		t.Fatal("replayed dispatch")
	}
}
